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
		if err := Link(root, pair.name, identity, clamavTag); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, pair.name), []byte("backup"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Check(root, first, clamavTag); err != nil {
		t.Fatal(err)
	}
	if err := CheckReference(root, "houfeng-20261219T010101Z-daily-0000000000000001.age", &recordbackup.ComposeBundleSummary{Identity: second, ScannerRef: clamavTag}); err == nil {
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
	if err := Check(root, second, clamavTag); err != nil {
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
	if err := Check(root, second, clamavTag); err == nil {
		t.Fatal("accepted invalid tar with matching checksum")
	}
}

func SaveFixture(root string, d *fakeDocker, id recordbackup.ComposeBundleIdentity) error {
	return withInventory(root, func(dir string) error {
		return save(context.Background(), d, dir, id, clamavTag, d.images[clamavTag].ID)
	})
}

func TestSameBuildRetainedAndCurrentScanner(t *testing.T) {
	root := t.TempDir()
	d, id := fixture(t)
	legacy, data := imageFixture(t, "previous scanner", nil)
	d.assets[legacy] = data
	d.images[legacyClamavTag] = imageInfo{ID: legacy, OS: "linux", Architecture: "amd64"}
	current := d.images[clamavTag].ID
	names := map[string]string{
		legacyClamavTag: "houfeng-20261219T010101Z-daily-0000000000000001.age",
		clamavTag:       "houfeng-20261220T010101Z-daily-0000000000000002.age",
	}
	for _, tag := range []string{legacyClamavTag, clamavTag} {
		if err := withInventory(root, func(dir string) error {
			return save(t.Context(), d, dir, id, tag, d.images[tag].ID)
		}); err != nil {
			t.Fatal(err)
		}
		if err := Link(root, names[tag], id, tag); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, names[tag]), []byte("archive"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Prune(root); err != nil {
		t.Fatal(err)
	}
	for tag, want := range map[string]string{legacyClamavTag: legacy, clamavTag: current} {
		name := names[tag]
		summary := recordbackup.ComposeBundleSummary{Identity: id, ScannerRef: tag}
		if err := CheckReference(root, name, &summary); err != nil {
			t.Fatal(err)
		}
		d.images = map[string]imageInfo{}
		if err := ensure(t.Context(), d, filepath.Join(root, "recovery-images"), id, tag); err != nil || d.images[tag].ID != want {
			t.Fatalf("restoring %s: %v, images %v", tag, err, d.images)
		}
	}
	if err := CheckReference(root, names[legacyClamavTag], &recordbackup.ComposeBundleSummary{Identity: id, ScannerRef: clamavTag}); err == nil {
		t.Fatal("accepted another scanner's inventory for the same application build")
	}
	for _, suffix := range []string{"", ".images"} {
		if err := os.Remove(filepath.Join(root, names[legacyClamavTag]+suffix)); err != nil {
			t.Fatal(err)
		}
	}
	if err := Prune(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(imagePath(filepath.Join(root, "recovery-images"), legacy)); !os.IsNotExist(err) {
		t.Fatalf("retired scanner still retained: %v", err)
	}
	if err := Check(root, id, clamavTag); err != nil {
		t.Fatalf("current scanner or shared images removed: %v", err)
	}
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
	if err := Link(root, name, id, clamavTag); err != nil {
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
	if err := Check(root, id, clamavTag); err != nil {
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
	if err := Check(root, id, clamavTag); err != nil {
		t.Fatalf("special archive did not defer cleanup: %v", err)
	}
}
