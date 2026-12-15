//go:build linux

package attachments

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSourceRestoreMarkerResumesAndReplays(t *testing.T) {
	ctx := context.Background()
	source := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("source recovery marker replay")
	version, err := source.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "copy")
	if out, err := exec.Command("cp", "-a", source.root, root).CombinedOutput(); err != nil {
		t.Fatalf("copy: %v: %s", err, out)
	}
	previous := source.Namespace()
	previous.RootPath = root
	anchor := source.repository.anchors[version.Key]
	id := strings.TrimPrefix(version.VersionID, "local-v2-")
	temporary := filepath.Join(root, "sha256", ".blob-tmp-"+id)
	if err := os.WriteFile(temporary, content[:3], 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(temporary, localMaterializationAttribute, []byte(version.VersionID), 0); err != nil {
		t.Fatal(err)
	}
	pending := []LocalPendingObject{{ObligationID: id, Object: version}}
	incarnation, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	request, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}

	// A crash while writing the request-bound marker temporary leaves an exact
	// prefix. Retrying may remove only that prefix and publish the same target.
	fd, err := unix.Open(filepath.Join(root, localProvisionLockName), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	stat, err := localStat(fd, unix.S_IFREG, previous.OwnerUID, previous.OwnerGID, 0600)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := localReadFile(fd, 36)
	unix.Close(fd)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(localMarkerForRequest(LocalProvisionRequest{NamespaceID: previous.NamespaceID, IncarnationID: incarnation, RequestID: request}, stat, nonce))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, localMarkerTempPrefix+request), body[:len(body)/2], 0600); err != nil {
		t.Fatal(err)
	}
	current, inventory, err := RebindCopiedLocalNamespaceWithPending(ctx, previous, incarnation, request, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, pending)
	if err != nil {
		t.Fatal(err)
	}
	// This is the durable-marker/DB-not-yet-committed cutpoint. A retry must
	// observe precisely the same marker inode and physical inventory.
	again, replay, err := RebindCopiedLocalNamespaceWithPending(ctx, previous, incarnation, request, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, pending)
	if err != nil || current != again || !reflect.DeepEqual(inventory, replay) {
		t.Fatalf("marker replay differs: %v; %#v / %#v", err, current, again)
	}
	if len(replay.Pending) != 2 || !replay.Pending[0].Temporary || replay.Pending[0].SizeBytes != 3 || replay.Pending[1].Temporary || len(replay.Final) != 1 || replay.Final[0].Version != version.VersionID {
		t.Fatalf("pending and final observations were not retained: %#v", replay)
	}
	var attr [128]byte
	n, err := unix.Getxattr(temporary, localMaterializationAttribute, attr[:])
	if err != nil || string(attr[:n]) != version.VersionID {
		t.Fatalf("pending xattr changed: %v", err)
	}
	other, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := RebindCopiedLocalNamespaceWithPending(ctx, previous, other, request, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, pending); err == nil {
		t.Fatal("accepted different successor after marker publication")
	}
}
