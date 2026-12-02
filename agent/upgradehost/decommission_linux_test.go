//go:build linux

package upgradehost

import (
	"os"
	"path/filepath"
	"testing"
)

func TestArchivePathCanResumeAfterRename(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "state")
	archive := source + ".archived-0123456789abcdef"
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "private"), []byte("identity"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := archivePath(source, "0123456789abcdef", true); err != nil {
		t.Fatal(err)
	}
	if err := archivePath(source, "0123456789abcdef", true); err != nil {
		t.Fatalf("resume: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(archive, "private"))
	if err != nil || string(b) != "identity" {
		t.Fatalf("archived identity: %q %v", b, err)
	}
}

func TestArchivePathRefusesAmbiguousSources(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "state")
	dest := source + ".archived-0123456789abcdef"
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	if err := archivePath(source, "0123456789abcdef", true); err == nil {
		t.Fatal("ambiguous archive was overwritten")
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatal(err)
	}
}
