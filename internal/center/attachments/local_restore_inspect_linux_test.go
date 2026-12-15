//go:build linux

package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestInspectCopiedLocalNamespace(t *testing.T) {
	ctx := context.Background()
	store := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("restored local object")
	version, err := store.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	original := store.Namespace()
	anchor := store.repository.anchors[version.Key]
	for _, tc := range []struct {
		name      string
		mutate    func(string) error
		wantError bool
	}{
		{name: "matching copy"},
		{name: "unknown temporary", mutate: func(root string) error {
			return os.WriteFile(filepath.Join(root, "sha256", ".blob-tmp-foreign"), []byte("x"), 0600)
		}, wantError: true},
		{name: "changed content", mutate: func(root string) error {
			return os.WriteFile(filepath.Join(root, version.Key), bytes.Repeat([]byte("x"), len(content)), 0600)
		}, wantError: true},
		{name: "changed materialization", mutate: func(root string) error {
			return unix.Setxattr(filepath.Join(root, version.Key), localMaterializationAttribute, []byte("foreign"), 0)
		}, wantError: true},
		{name: "unknown lock", mutate: func(root string) error {
			return os.WriteFile(filepath.Join(root, ".locks", "foreign.lock"), []byte("x"), 0600)
		}, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "copy")
			if output, err := exec.Command("cp", "-a", store.root, root).CombinedOutput(); err != nil {
				t.Fatalf("copy: %v: %s", err, output)
			}
			if tc.mutate != nil {
				if err := tc.mutate(root); err != nil {
					t.Fatal(err)
				}
			}
			recorded := original
			recorded.RootPath = root
			copied, err := InspectCopiedLocalNamespace(ctx, recorded, []LocalAnchor{anchor}, []ObjectVersion{version})
			if tc.wantError {
				if !errors.Is(err, ErrLocalIdentityChanged) {
					t.Fatalf("accepted incompatible copy: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(copied) != 1 || copied[0].Nonce != anchor.Nonce || copied[0].Inode == anchor.Inode || copied[0].Key != anchor.Key {
				t.Fatalf("unexpected copied anchor: %#v", copied)
			}
		})
	}
}

func TestInspectCopiedLocalNamespacePending(t *testing.T) {
	ctx := context.Background()
	store := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("copied pending write")
	version, err := store.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "copy")
	if out, err := exec.Command("cp", "-a", store.root, root).CombinedOutput(); err != nil {
		t.Fatalf("copy: %v: %s", err, out)
	}
	recorded := store.Namespace()
	recorded.RootPath = root
	anchor := store.repository.anchors[version.Key]
	id := strings.TrimPrefix(version.VersionID, "local-v2-")
	temp := filepath.Join(root, "sha256", ".blob-tmp-"+id)
	if err := os.WriteFile(temp, content[:3], 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(temp, localMaterializationAttribute, []byte(version.VersionID), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectCopiedLocalNamespace(ctx, recorded, []LocalAnchor{anchor}, []ObjectVersion{version}); err == nil {
		t.Fatal("ordinary inspection accepted a pending temporary")
	}
	pending := []LocalPendingObject{{ObligationID: id, Object: version}}
	got, err := InspectCopiedLocalNamespaceWithPending(ctx, recorded, []LocalAnchor{anchor}, []ObjectVersion{version}, pending)
	if err != nil || len(got.Pending) != 1 || !got.Pending[0].Temporary || got.Pending[0].SizeBytes != 3 || got.Pending[0].SHA256 != sha256.Sum256(content[:3]) {
		t.Fatalf("pending observation: %#v %v", got, err)
	}
	if err := os.Remove(temp); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, version.Key), temp); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectCopiedLocalNamespaceWithPending(ctx, recorded, []LocalAnchor{anchor}, []ObjectVersion{version}, pending); err != nil {
		t.Fatalf("matched publication hardlink: %v", err)
	}
	if err := unix.Setxattr(temp, localMaterializationAttribute, []byte("local-v2-foreign"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectCopiedLocalNamespaceWithPending(ctx, recorded, []LocalAnchor{anchor}, []ObjectVersion{version}, pending); err == nil {
		t.Fatal("accepted mismatched materialization")
	}
}
