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
