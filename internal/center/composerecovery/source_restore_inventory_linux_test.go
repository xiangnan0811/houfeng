//go:build linux

package composerecovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSourceRestoreInventoryRequiresExactAttachmentPair(t *testing.T) {
	root := t.TempDir()
	deployment := filepath.Join(root, "deployment")
	dir := filepath.Join(deployment, "data", "attachments", "sha256")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	body := []byte("attachment preserved at publication cut")
	obligation := "rwo_" + strings.Repeat("a", 32)
	temporary := filepath.Join(dir, ".blob-tmp-"+obligation)
	if err := os.WriteFile(temporary, body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(temporary, "user.houfeng.blob-materialization", []byte("local-v2-"+obligation), 0); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(body)
	canonical := filepath.Join(dir, hex.EncodeToString(digest[:]))
	if err := os.Link(temporary, canonical); err != nil {
		t.Fatal(err)
	}
	if err := restoreInventory(t.Context(), root, deployment, io.Discard, restoreInventoryOptions{sourceAttachments: true}); err != nil {
		t.Fatalf("source publication refused its recovered attachment pair: %v", err)
	}
	if err := restoreInventory(t.Context(), root, deployment, io.Discard, restoreInventoryOptions{}); err == nil {
		t.Fatal("ordinary publication accepted a source attachment pair")
	}
	if err := os.Rename(canonical, filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := restoreInventory(t.Context(), root, deployment, io.Discard, restoreInventoryOptions{sourceAttachments: true}); err == nil {
		t.Fatal("source publication accepted a hardlink outside its attachment tree")
	}
}

func TestSourceRestoreReplayInventoryKeepsProtectedFilesPinned(t *testing.T) {
	root := t.TempDir()
	deployment := filepath.Join(root, "deployment")
	write := func(relative, contents string) {
		t.Helper()
		path := filepath.Join(deployment, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("data/postgres/control", "stopped database")
	write("data/attachments/sha256/original", "original attachment")
	write("maintenance/source/guard/lock", "original guard")
	write(".env", "original configuration")
	var inventory bytes.Buffer
	if err := restoreInventory(t.Context(), root, deployment, &inventory, restoreInventoryOptions{sourceAttachments: true}); err != nil {
		t.Fatal(err)
	}
	matches := func(writers bool) bool {
		t.Helper()
		baseline, observed := sha256.New(), sha256.New()
		if _, err := io.Copy(&sourceRestoreInventoryFilter{hash: baseline, writers: writers}, bytes.NewReader(inventory.Bytes())); err != nil {
			t.Fatal(err)
		}
		filter := &sourceRestoreInventoryFilter{hash: observed, writers: writers}
		options := restoreInventoryOptions{sourceAttachments: true, skip: func(path string) bool {
			return sourceRestoreSkipInventory(path, writers)
		}}
		if err := restoreInventory(t.Context(), root, deployment, filter, options); err != nil {
			t.Fatal(err)
		}
		return bytes.Equal(baseline.Sum(nil), observed.Sum(nil))
	}
	write("data/attachments/sha256/committed", "attachment committed before interruption")
	write("data/clamav/signatures", "scanner cache")
	if matches(false) || !matches(true) {
		t.Fatal("changes from exposed writers should be accepted only after exposure")
	}
	write("maintenance/source/guard/lock", "replacement guard")
	if matches(true) {
		t.Fatal("exposed replay accepted changed protected guard bytes")
	}
}
