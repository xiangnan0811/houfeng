//go:build linux

package recoveryimages

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"houfeng/internal/center/recordbackup"
)

func TestCheckAndRetention(t *testing.T) {
	root := t.TempDir()
	d, first := fixture(t)
	if err := SaveFixture(root, d, first); err != nil {
		t.Fatal(err)
	}
	second := first
	id, asset := imageFixture(t, "second app", nil)
	d.assets[id] = asset
	d.images[id] = imageInfo{ID: id, OS: "linux", Architecture: "amd64"}
	second.Build = id
	if err := SaveFixture(root, d, second); err != nil {
		t.Fatal(err)
	}
	for _, pair := range []struct {
		name string
		id   int
	}{{"houfeng-20261219T010101Z-daily-0000000000000001.age", 0}, {"houfeng-20261219T010101Z-daily-0000000000000002.age", 1}} {
		identity := first
		if pair.id == 1 {
			identity = second
		}
		if err := Link(root, pair.name, identity); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, pair.name), []byte("backup"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Check(root, first); err != nil {
		t.Fatal(err)
	}
	if err := CheckReference(root, "houfeng-20261219T010101Z-daily-0000000000000001.age", &second); err == nil {
		t.Fatal("reference did not bind authenticated identity")
	}
	if err := os.Remove(filepath.Join(root, "houfeng-20261219T010101Z-daily-0000000000000001.age")); err != nil {
		t.Fatal(err)
	}
	if err := Prune(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(imagePath(filepath.Join(root, "recovery-images"), first.Build)); err != nil {
		t.Fatal("orphan reference did not protect image:", err)
	}
	if err := os.Remove(filepath.Join(root, "houfeng-20261219T010101Z-daily-0000000000000001.age.images")); err != nil {
		t.Fatal(err)
	}
	if err := Prune(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(imagePath(filepath.Join(root, "recovery-images"), first.Build)); !os.IsNotExist(err) {
		t.Fatalf("unreferenced image remains: %v", err)
	}
	if err := Check(root, second); err != nil {
		t.Fatal("shared images removed:", err)
	}

	// Even a checksum rewritten to match damaged bytes cannot validate a tar.
	path := imagePath(filepath.Join(root, "recovery-images"), second.Build)
	bad := []byte("not a tar")
	sum := sha256.Sum256(bad)
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".sha256", []byte(fmt.Sprintf("%x\n", sum)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Check(root, second); err == nil {
		t.Fatal("accepted invalid tar with matching checksum")
	}
}

func SaveFixture(root string, d *fakeDocker, id recordbackup.ComposeBundleIdentity) error {
	return withInventory(root, func(dir string) error { return save(context.Background(), d, dir, id) })
}

func TestPruneRefusesIncompleteAndSpecial(t *testing.T) {
	root := t.TempDir()
	d, id := fixture(t)
	if err := SaveFixture(root, d, id); err != nil {
		t.Fatal(err)
	}
	name := "houfeng-20261219T010101Z-daily-0000000000000001.age"
	if err := os.WriteFile(filepath.Join(root, name), []byte("archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Prune(root); err == nil {
		t.Fatal("accepted archive with no reference")
	}
	if err := Link(root, name, id); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other.age.images"), []byte("bad\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Prune(root); err == nil {
		t.Fatal("accepted corrupt orphan reference")
	}
	if err := os.Remove(filepath.Join(root, "other.age.images")); err != nil {
		t.Fatal(err)
	}
	unsafe := filepath.Join(root, "recovery-images", strings.Repeat("f", 64)+".tar")
	if err := os.Symlink("/dev/null", unsafe); err != nil {
		t.Fatal(err)
	}
	if err := Prune(root); err == nil {
		t.Fatal("accepted special managed asset")
	}
	if err := Check(root, id); err != nil {
		t.Fatal("refusal removed referenced assets:", err)
	}
}

func TestPruneLegacyAndUnknownArchives(t *testing.T) {
	root := t.TempDir()
	if err := Prune(root); err != nil {
		t.Fatalf("empty legacy directory: %v", err)
	}
	d, id := fixture(t)
	if err := SaveFixture(root, d, id); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "special.age"), []byte("unmanaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Prune(root); err != nil {
		t.Fatalf("special archive: %v", err)
	}
	if err := Check(root, id); err != nil {
		t.Fatalf("special archive did not defer cleanup: %v", err)
	}
}
