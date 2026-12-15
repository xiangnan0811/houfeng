//go:build linux

package attachments

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceRestoreObservesMissingBoundGCFinal(t *testing.T) {
	ctx := context.Background()
	source := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("final removed before recovery cutpoint")
	version, err := source.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "copy")
	if out, err := exec.Command("cp", "-a", source.root, root).CombinedOutput(); err != nil {
		t.Fatalf("copy: %v: %s", err, out)
	}
	if err := os.Remove(filepath.Join(root, version.Key)); err != nil {
		t.Fatal(err)
	}
	previous := source.Namespace()
	previous.RootPath = root
	anchor := source.repository.anchors[version.Key]
	pending := []LocalPendingObject{{ObligationID: strings.TrimPrefix(version.VersionID, "local-v2-"), Object: version}}
	if _, err := InspectCopiedLocalNamespaceWithPending(ctx, previous, []LocalAnchor{anchor}, []ObjectVersion{version}, pending); err == nil {
		t.Fatal("ordinary inventory accepted a missing required final")
	}
	incarnation, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	request, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	current, inventory, err := RebindCopiedLocalNamespaceWithPending(ctx, previous, incarnation, request, []LocalAnchor{anchor}, nil, []ObjectVersion{version}, pending)
	if err != nil || len(inventory.Final) != 0 || len(inventory.Pending) != 0 {
		t.Fatalf("missing final was not preserved as unobserved: %#v, %v", inventory, err)
	}
	replayed, again, err := RebindCopiedLocalNamespaceWithPending(ctx, previous, incarnation, request, []LocalAnchor{anchor}, nil, []ObjectVersion{version}, pending)
	if err != nil || current != replayed || len(again.Final) != 0 || len(again.Pending) != 0 {
		t.Fatalf("missing final replay failed: %#v, %v", again, err)
	}
}

func TestSourceRestoreObservesHardlinkedFinalAndTemporary(t *testing.T) {
	ctx := context.Background()
	source := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("hardlinked pending publication")
	version, err := source.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "copy")
	if out, err := exec.Command("cp", "-a", source.root, root).CombinedOutput(); err != nil {
		t.Fatalf("copy: %v: %s", err, out)
	}
	id := strings.TrimPrefix(version.VersionID, "local-v2-")
	if err := os.Link(filepath.Join(root, version.Key), filepath.Join(root, "sha256", ".blob-tmp-"+id)); err != nil {
		t.Fatal(err)
	}
	previous := source.Namespace()
	previous.RootPath = root
	anchor := source.repository.anchors[version.Key]
	pending := []LocalPendingObject{{ObligationID: id, Object: version}}
	incarnation, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	request, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	_, inventory, err := RebindCopiedLocalNamespaceWithPending(ctx, previous, incarnation, request, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, pending)
	if err != nil || len(inventory.Pending) != 2 || len(inventory.Final) != 1 {
		t.Fatalf("missing paired observations: %#v, %v", inventory, err)
	}
	temporary, final := inventory.Pending[0], inventory.Pending[1]
	if !temporary.Temporary || final.Temporary || !temporary.Hardlinked || !final.Hardlinked || temporary.Device != final.Device || temporary.Inode != final.Inode || final.Inode != inventory.Final[0].Inode {
		t.Fatalf("incorrect paired identity: %#v", inventory)
	}
}
