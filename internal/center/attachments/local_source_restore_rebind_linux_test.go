//go:build linux

package attachments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"houfeng/internal/center/recoveryfs"

	"golang.org/x/sys/unix"
)

func TestSourcePreparedSeparationUsesRegisteredIdentity(t *testing.T) {
	previous := LocalNamespace{Device: 17, RootInode: 42}
	live := unix.Stat_t{Dev: 17, Ino: 42}
	prepared := LocalSourcePreparedRoot{Device: 18, RootInode: 42}
	if !sourceCopiedRootSeparated(previous, live, prepared, nil) {
		t.Fatal("prepared target rejected because its live device collides with predecessor")
	}
	if sourceCopiedRootSeparated(previous, live, LocalSourcePreparedRoot{}, nil) {
		t.Fatal("legacy target accepted the predecessor's live device and inode")
	}
	successor := LocalNamespace{Device: 17, RootInode: 42}
	if !sourceCopiedRootSeparated(previous, live, prepared, &successor) {
		t.Fatal("committed target rejected despite its distinct prepared identity")
	}
	if sourceCopiedRootSeparated(previous, live, LocalSourcePreparedRoot{}, &successor) {
		t.Fatal("legacy committed target accepted the predecessor's identity")
	}
}

func TestSourcePreparedDeviceCollisionAfterBoot(t *testing.T) {
	ctx := context.Background()
	source := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("recovered device collision")
	version, err := source.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "copy")
	if out, err := exec.Command("cp", "-a", source.root, root).CombinedOutput(); err != nil {
		t.Fatalf("copy: %v: %s", err, out)
	}
	fd, err := openLocalRoot(root, false, uint32(os.Geteuid()), uint32(os.Getegid()))
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	binding, err := recoveryfs.Capture(fd)
	if err != nil {
		t.Fatal(err)
	}
	if binding == (recoveryfs.Binding{}) {
		t.Skip("requires a Btrfs test filesystem to exercise changed devices")
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		t.Fatal(err)
	}
	prepared := LocalSourcePreparedRoot{Device: stat.Dev + 1, RootInode: stat.Ino, Btrfs: binding}
	prepared.Btrfs.BootID[0] ^= 1
	previous := source.Namespace()
	previous.RootPath = root
	// The current target happens to use the predecessor's old device/inode.
	previous.Device, previous.RootInode = stat.Dev, stat.Ino
	anchor := source.repository.anchors[version.Key]
	if _, err := InspectSourceCopiedLocalNamespaceWithPending(ctx, previous, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, nil); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("legacy comparison accepted a device/inode collision: %v", err)
	}
	if _, err := InspectSourcePreparedLocalNamespaceWithPending(ctx, previous, prepared, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, nil); err != nil {
		t.Fatalf("prepared inspection rejected an authenticated device collision: %v", err)
	}
	incarnation, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	request, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	successor, inventory, err := RebindSourcePreparedLocalNamespaceWithPending(ctx, previous, prepared, incarnation, request, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, nil)
	if err != nil {
		t.Fatalf("prepared rebind rejected an authenticated device collision: %v", err)
	}
	rid := "recovery-rid"
	successor.SourceRecoveryID, successor.AdmissionState, successor.Btrfs = &rid, "closed", binding
	anchor.IncarnationID = incarnation
	replay, err := InspectSourceRecoveryLocalNamespaceWithPending(ctx, previous, successor, prepared, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, nil)
	if err != nil || !reflect.DeepEqual(inventory, replay) {
		t.Fatalf("prepared replay rejected an authenticated device collision: %#v, %v", replay, err)
	}
	if _, err := InspectSourceRecoveryLocalNamespaceWithPending(ctx, previous, successor, LocalSourcePreparedRoot{}, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, nil); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("legacy replay accepted a device/inode collision: %v", err)
	}
}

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
	tempPath := filepath.Join(root, localMarkerTempPrefix+request)
	if err := os.WriteFile(tempPath, body[:len(body)/2], 0600); err != nil {
		t.Fatal(err)
	}
	var rootStat unix.Stat_t
	if err := unix.Stat(root, &rootStat); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(root), "different-root")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	var otherStat unix.Stat_t
	if err := unix.Stat(other, &otherStat); err != nil || otherStat.Dev != rootStat.Dev || otherStat.Ino == rootStat.Ino {
		t.Fatalf("prepare a different inode on the same filesystem: %v", err)
	}
	wrongRoot := LocalSourcePreparedRoot{Device: otherStat.Dev, RootInode: otherStat.Ino}
	originalMarker, err := os.ReadFile(filepath.Join(root, localMarkerName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InspectSourcePreparedLocalNamespaceWithPending(ctx, previous, wrongRoot, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, pending); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("pre-W2 inspection accepted a different root inode: %v", err)
	}
	if _, _, err := RebindSourcePreparedLocalNamespaceWithPending(ctx, previous, wrongRoot, incarnation, request, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, pending); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("rebind accepted a different root inode: %v", err)
	}
	if prefix, err := os.ReadFile(tempPath); err != nil || !bytes.Equal(prefix, body[:len(body)/2]) {
		t.Fatalf("rebind changed the marker temporary before checking the root: %v", err)
	}
	if marker, err := os.ReadFile(filepath.Join(root, localMarkerName)); err != nil || !bytes.Equal(marker, originalMarker) {
		t.Fatalf("rebind changed the marker before checking the root: %v", err)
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
	rid := "recovery-rid"
	committed := current
	committed.SourceRecoveryID = &rid
	committed.AdmissionState = "closed"
	mapped := anchor
	mapped.IncarnationID = current.IncarnationID
	observed, err := InspectSourceRecoveryLocalNamespaceWithPending(ctx, previous, committed, LocalSourcePreparedRoot{}, []LocalAnchor{mapped}, []ObjectVersion{version}, nil, pending)
	if err != nil || !reflect.DeepEqual(inventory, observed) {
		t.Fatalf("committed inventory replay differs: %#v, %v", observed, err)
	}
	wrong := committed
	wrong.RootInode++
	if _, err := InspectSourceRecoveryLocalNamespaceWithPending(ctx, previous, wrong, LocalSourcePreparedRoot{}, []LocalAnchor{mapped}, []ObjectVersion{version}, nil, pending); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("committed replay accepted changed root: %v", err)
	}
	wrong = committed
	wrong.Device++
	if _, err := InspectSourceRecoveryLocalNamespaceWithPending(ctx, previous, wrong, LocalSourcePreparedRoot{}, []LocalAnchor{mapped}, []ObjectVersion{version}, nil, pending); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("committed replay accepted same-boot device drift: %v", err)
	}
	if _, err := InspectSourceRecoveryLocalNamespaceWithPending(ctx, current, committed, LocalSourcePreparedRoot{}, []LocalAnchor{mapped}, []ObjectVersion{version}, nil, pending); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("committed replay accepted source root: %v", err)
	}
	var attr [128]byte
	n, err := unix.Getxattr(temporary, localMaterializationAttribute, attr[:])
	if err != nil || string(attr[:n]) != version.VersionID {
		t.Fatalf("pending xattr changed: %v", err)
	}
	other, err = newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := RebindCopiedLocalNamespaceWithPending(ctx, previous, other, request, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, pending); err == nil {
		t.Fatal("accepted different successor after marker publication")
	}
}
