//go:build linux

package attachments

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"houfeng/internal/center/recoveryfs"

	"golang.org/x/sys/unix"
)

type sourceBootTestRepository struct {
	*localBlobTestRepository
	allowedRID  string
	allowedBoot string
	bootErr     error
}

func (r *sourceBootTestRepository) SourceRecoveryBootMatches(_ context.Context, rid, boot string) (bool, error) {
	return rid == r.allowedRID && boot == r.allowedBoot, r.bootErr
}

func TestRecoveredNamespaceRuntimeIdentity(t *testing.T) {
	ctx := context.Background()
	source := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("recovered runtime content")
	version, err := source.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "copy")
	if output, err := exec.Command("cp", "-a", source.root, root).CombinedOutput(); err != nil {
		t.Fatalf("copy namespace: %v: %s", err, output)
	}
	previous := source.Namespace()
	previous.RootPath = root
	anchor := source.repository.anchors[version.Key]
	incarnation, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	request, err := newLocalUUID()
	if err != nil {
		t.Fatal(err)
	}
	recovered, physical, err := RebindCopiedLocalNamespaceWithPending(ctx, previous, incarnation, request, []LocalAnchor{anchor}, []ObjectVersion{version}, nil, nil)
	if err != nil || len(physical.Anchors) != 1 {
		t.Fatalf("physical recovery: %v", err)
	}
	rootFD, err := openLocalRoot(root, false, recovered.OwnerUID, recovered.OwnerGID)
	if err != nil {
		t.Fatal(err)
	}
	recovered.Btrfs, err = recoveryfs.Capture(rootFD)
	unix.Close(rootFD)
	if err != nil {
		t.Fatal(err)
	}
	rid := "recovery-rid"
	recovered.SourceRecoveryID = &rid
	recovered.AdmissionState = "active"
	repository := &sourceBootTestRepository{localBlobTestRepository: &localBlobTestRepository{namespace: recovered, anchors: map[string]LocalAnchor{version.Key: physical.Anchors[0]}}, allowedRID: rid, allowedBoot: recovered.BootID}
	partial := recovered
	partial.Btrfs = recoveryfs.Binding{Version: 1}
	if _, err := ObserveSourceRecoveryLocalNamespace(ctx, partial); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("observer accepted incomplete binding: %v", err)
	}
	if recovered.Btrfs.Valid() {
		altered := recovered
		altered.Btrfs.FSUUID[0] ^= 1
		if _, err := ObserveSourceRecoveryLocalNamespace(ctx, altered); !errors.Is(err, ErrLocalIdentityChanged) {
			t.Fatalf("observer accepted altered filesystem UUID: %v", err)
		}
		altered = recovered
		altered.Btrfs.BootID[0] ^= 1
		if _, err := ObserveSourceRecoveryLocalNamespace(ctx, altered); !errors.Is(err, ErrLocalIdentityChanged) {
			t.Fatalf("observer accepted binding from another boot: %v", err)
		}
	}

	// The private verifier opens NewLocalBlobStore. The two Compose runtime
	// processes use the same continuity constructor when no boot proof is needed.
	constructors := []struct {
		name string
		open func() (*LocalBlobStore, error)
	}{
		{"verifier", func() (*LocalBlobStore, error) { return NewLocalBlobStore(ctx, root, repository) }},
		{"compose_runtime", func() (*LocalBlobStore, error) {
			return newLocalBlobStoreWithContinuity(ctx, root, repository, localBlobHooks{}, LocalBootContinuity{}, func() (LocalBootContinuity, error) { return LocalBootContinuity{}, nil })
		}},
	}
	for _, constructor := range constructors {
		t.Run(constructor.name, func(t *testing.T) {
			opened, err := constructor.open()
			if err != nil {
				t.Fatal(err)
			}
			defer opened.Close()
			reader, err := opened.Open(ctx, version, FullByteRange())
			if err != nil {
				t.Fatal(err)
			}
			got, readErr := io.ReadAll(reader)
			closeErr := reader.Close()
			if readErr != nil || closeErr != nil || !bytes.Equal(got, content) {
				t.Fatalf("read recovered object: %q, %v, %v", got, readErr, closeErr)
			}
			otherRID := "different-recovery"
			repository.mu.Lock()
			repository.namespace.SourceRecoveryID = &otherRID
			repository.mu.Unlock()
			if _, err := opened.Open(ctx, version, FullByteRange()); !errors.Is(err, ErrLocalNamespaceClosed) {
				t.Fatalf("changed database recovery ID accepted: %v", err)
			}
			repository.mu.Lock()
			repository.namespace.SourceRecoveryID = &rid
			repository.mu.Unlock()
		})
	}

	opened, err := NewLocalBlobStore(ctx, root, repository)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	if err := os.Rename(filepath.Join(root, "sha256"), filepath.Join(root, "old-sha256")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "sha256"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.Open(ctx, version, FullByteRange()); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("changed physical digest directory accepted: %v", err)
	}
}
