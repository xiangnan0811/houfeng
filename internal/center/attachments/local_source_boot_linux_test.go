//go:build linux

package attachments

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"houfeng/internal/center/recoveryfs"
)

func TestSourceRecoveryRuntimeBootConsent(t *testing.T) {
	ctx := context.Background()
	source := newTestLocalBlobStore(t, "", localBlobHooks{})
	data := []byte("recovered across a changed boot")
	version, err := source.Put(ctx, blobPutRequest(data), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "copy")
	if output, err := exec.Command("cp", "-a", source.root, root).CombinedOutput(); err != nil {
		t.Fatalf("copy namespace: %v: %s", err, output)
	}
	previous := source.Namespace()
	previous.RootPath = root
	incarnation, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	request, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	anchor := source.repository.anchors[version.Key]
	recovered, inventory, err := RebindCopiedLocalNamespaceWithPending(ctx, previous, incarnation, request, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, nil)
	if err != nil || len(inventory.Anchors) != 1 {
		t.Fatalf("physical recovery: %v", err)
	}
	liveBoot := recovered.BootID
	oldBoot, err := newLocalUUID()
	if err != nil || oldBoot == liveBoot {
		t.Fatalf("generate previous boot: %v", err)
	}
	rid := "source-recovery-rid"
	recovered.BootID = oldBoot
	// This exercises the legacy strict-device path even on a Btrfs test host.
	recovered.Btrfs = recoveryfs.Binding{}
	recovered.SourceRecoveryID = &rid
	recovered.AdmissionState = "active"
	measuredBoot, err := ObserveSourceRecoveryLocalNamespace(ctx, recovered)
	if err != nil || measuredBoot != liveBoot {
		t.Fatalf("observe unchanged namespace after boot: %q, %v", measuredBoot, err)
	}
	closed := recovered
	closed.AdmissionState = "closed"
	if boot, err := ObserveSourceRecoveryLocalNamespace(ctx, closed); err != nil || boot != liveBoot {
		t.Fatalf("observe closed recovered namespace: %q, %v", boot, err)
	}
	closed.SourceRecoveryID = nil
	if _, err := ObserveSourceRecoveryLocalNamespace(ctx, closed); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("source observation accepted absent recovery ID: %v", err)
	}
	wrongPhysical := recovered
	wrongPhysical.MarkerInode++
	if _, err := ObserveSourceRecoveryLocalNamespace(ctx, wrongPhysical); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("physical marker drift accepted: %v", err)
	}
	wrongDevice := recovered
	wrongDevice.Device++
	if _, err := ObserveSourceRecoveryLocalNamespace(ctx, wrongDevice); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("legacy device drift accepted: %v", err)
	}
	partialProof := recovered
	partialProof.Btrfs = recoveryfs.Binding{Version: 1}
	if _, err := ObserveSourceRecoveryLocalNamespace(ctx, partialProof); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("partial binding accepted: %v", err)
	}
	base := &localBlobTestRepository{namespace: recovered, anchors: map[string]LocalAnchor{version.Key: inventory.Anchors[0]}}
	if _, err := NewLocalBlobStore(ctx, root, base); !errors.Is(err, ErrLocalNamespaceClosed) {
		t.Fatalf("source boot accepted without consent capability: %v", err)
	}
	repository := &sourceBootTestRepository{localBlobTestRepository: base, allowedRID: rid, allowedBoot: liveBoot}
	opened, err := NewLocalBlobStore(ctx, root, repository)
	if err != nil {
		t.Fatalf("open with current source boot consent: %v", err)
	}
	defer opened.Close()
	reader, err := opened.Open(ctx, version, FullByteRange())
	if err != nil {
		t.Fatalf("read with current source boot consent: %v", err)
	}
	reader.Close()
	repository.allowedBoot = oldBoot
	if _, err := opened.Open(ctx, version, FullByteRange()); !errors.Is(err, ErrLocalNamespaceClosed) {
		t.Fatalf("stale source boot consent accepted: %v", err)
	}
	repository.allowedBoot = liveBoot
	repository.allowedRID = "different-recovery"
	if _, err := opened.Open(ctx, version, FullByteRange()); !errors.Is(err, ErrLocalNamespaceClosed) {
		t.Fatalf("different source recovery consent accepted: %v", err)
	}
	repository.allowedRID = rid
	repository.bootErr = errors.New("consent unavailable")
	if _, err := opened.Open(ctx, version, FullByteRange()); !errors.Is(err, ErrLocalNamespaceClosed) {
		t.Fatalf("unavailable source boot consent accepted: %v", err)
	}
	repository.bootErr = nil
	if err := os.Rename(filepath.Join(root, "sha256"), filepath.Join(root, "old-sha256")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "sha256"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.Open(ctx, version, FullByteRange()); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("physical directory drift accepted: %v", err)
	}
	if _, err := ObserveSourceRecoveryLocalNamespace(ctx, recovered); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("boot observer accepted changed directory: %v", err)
	}
}
