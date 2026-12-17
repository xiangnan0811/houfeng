//go:build linux

package attachments

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalBlobCheckIdentity(t *testing.T) {
	ctx := context.Background()
	t.Run("physical directory replaced", func(t *testing.T) {
		store := newTestLocalBlobStore(t, "", localBlobHooks{})
		if err := store.CheckIdentity(ctx); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(store.root, "sha256")
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckIdentity(ctx); err == nil {
			t.Fatal("replacement directory accepted")
		}
	})
	t.Run("managed receipt rechecked", func(t *testing.T) {
		store := newTestLocalBlobStore(t, "", localBlobHooks{})
		revoked := false
		store.checkManagedBoot = func() error {
			if revoked {
				return ErrLocalIdentityChanged
			}
			return nil
		}
		if err := store.CheckIdentity(ctx); err != nil {
			t.Fatal(err)
		}
		revoked = true
		if err := store.CheckIdentity(ctx); !errors.Is(err, ErrLocalIdentityChanged) {
			t.Fatalf("revoked receipt: %v", err)
		}
	})
	t.Run("closed store", func(t *testing.T) {
		store := newTestLocalBlobStore(t, "", localBlobHooks{})
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckIdentity(ctx); !errors.Is(err, ErrLocalNamespaceClosed) {
			t.Fatalf("closed store: %v", err)
		}
	})
}
