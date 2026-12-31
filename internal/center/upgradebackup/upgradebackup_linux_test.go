//go:build linux

package upgradebackup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/recordbackup"
)

func writeTestFile(t *testing.T, path string, body []byte) {
	t.Helper()
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (string, catalog) {
	t.Helper()
	work := filepath.Join(t.TempDir(), "project")
	root := work + ".backups"
	export := filepath.Join(root, "export")
	images := filepath.Join(export, "recovery-images")
	if err := os.MkdirAll(images, 0700); err != nil {
		t.Fatal(err)
	}
	config := []byte(`{"image":"test"}`)
	configHash := sha256.Sum256(config)
	digest := hex.EncodeToString(configHash[:])
	imageID := "sha256:" + digest
	manifest, _ := json.Marshal([]struct {
		Config   string
		RepoTags []string
		Layers   []string
	}{{digest + ".json", nil, []string{}}})
	var image bytes.Buffer
	tw := tar.NewWriter(&image)
	for _, part := range []struct {
		name string
		body []byte
	}{{digest + ".json", config}, {"manifest.json", manifest}} {
		if err := tw.WriteHeader(&tar.Header{Name: part.name, Mode: 0600, Size: int64(len(part.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(part.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	imageHash := sha256.Sum256(image.Bytes())
	imagePath := filepath.Join(images, digest+".tar")
	writeTestFile(t, imagePath, image.Bytes())
	writeTestFile(t, imagePath+".sha256", []byte(hex.EncodeToString(imageHash[:])+"\n"))
	identity := recordbackup.ComposeBundleIdentity{Build: imageID, DatabaseImage: imageID, Platform: "linux/amd64", DeploymentID: "dp-test"}
	scanner := "clamav/clamav:1.4.7"
	keyHash := sha256.Sum256([]byte(identity.Build + "\n" + identity.DatabaseImage + "\n" + identity.Platform + "\n" + scanner))
	key := hex.EncodeToString(keyHash[:])
	inventory, _ := json.Marshal(map[string]any{"version": 1, "build": imageID, "database": imageID, "platform": identity.Platform, "clamav": imageID, "clamav_tag": scanner})
	writeTestFile(t, filepath.Join(images, key+".json"), inventory)
	name := "houfeng-20261219T010101Z-daily-0000000000000001.age"
	body := []byte("ciphertext")
	sum := sha256.Sum256(body)
	a := archive{ID: name, Kind: "daily", Created: time.Now().UTC(), Bytes: int64(len(body)), SHA: hex.EncodeToString(sum[:])}
	writeTestFile(t, filepath.Join(export, name), body)
	writeTestFile(t, filepath.Join(export, name+".sha256"), []byte(a.SHA+"  "+name+"\n"))
	writeTestFile(t, filepath.Join(export, name+".images"), []byte(key+"\n"))
	c := catalog{Archives: []archive{a}, UpgradeEvidence: map[string]Evidence{name: {Identity: identity, ScannerRef: scanner}}}
	writeCatalog(t, root, c)
	return work, c
}
func writeCatalog(t *testing.T, root string, c catalog) {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "schedule.json"), b)
}

func TestPinSurvivesCatalogRotationAndRelease(t *testing.T) {
	work, c := fixture(t)
	id, err := Pin(context.Background(), work, "operation-1", "dp-test")
	if err != nil || id != c.Archives[0].ID {
		t.Fatalf("pin: %q %v", id, err)
	}
	writeCatalog(t, work+".backups", catalog{Archives: []archive{}})
	id, err = Pin(context.Background(), work, "operation-1", "dp-test")
	if err != nil || id != c.Archives[0].ID {
		t.Fatalf("retry: %q %v", id, err)
	}
	if err := WithLock(work+".backups", func() error {
		pinned, err := IsPinned(work+".backups", id)
		if err != nil || !pinned {
			t.Fatalf("not protected: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Pin(context.Background(), work, "operation-1", "other"); err == nil {
		t.Fatal("accepted another deployment for existing operation")
	}
	if err := Release(work, "operation-1"); err != nil {
		t.Fatal(err)
	}
	if err := Release(work, "operation-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(work+".backups", "export", id)); err != nil {
		t.Fatal("release removed official archive", err)
	}
	if err := Release(filepath.Join(t.TempDir(), "missing"), "operation-1"); err != nil {
		t.Fatal(err)
	}
}

func TestDamagedRetryRetainsExistingPin(t *testing.T) {
	work, c := fixture(t)
	if _, err := Pin(context.Background(), work, "op", "dp-test"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(work+".backups", "export", c.Archives[0].ID), []byte("damaged"))
	if _, err := Pin(context.Background(), work, "op", "dp-test"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("retry: %v", err)
	}
	if _, err := os.Stat(pinPath(work+".backups", "op")); err != nil {
		t.Fatalf("lost existing protection: %v", err)
	}
	if err := Release(work, "op"); err != nil {
		t.Fatal(err)
	}
}

func TestPinRejectsUnprovableOrDamagedBackup(t *testing.T) {
	for _, test := range []struct {
		name   string
		damage func(*testing.T, string, catalog)
	}{
		{"legacy catalog", func(t *testing.T, work string, c catalog) {
			c.UpgradeEvidence = nil
			writeCatalog(t, work+".backups", c)
		}},
		{"wrong deployment", func(t *testing.T, work string, c catalog) {
			e := c.UpgradeEvidence[c.Archives[0].ID]
			e.Identity.DeploymentID = "other"
			c.UpgradeEvidence[c.Archives[0].ID] = e
			writeCatalog(t, work+".backups", c)
		}},
		{"damaged archive", func(t *testing.T, work string, c catalog) {
			writeTestFile(t, filepath.Join(work+".backups", "export", c.Archives[0].ID), []byte("bad"))
		}},
		{"wrong image reference", func(t *testing.T, work string, c catalog) {
			writeTestFile(t, filepath.Join(work+".backups", "export", c.Archives[0].ID+".images"), []byte(strings.Repeat("0", 64)+"\n"))
		}},
		{"damaged image bytes", func(t *testing.T, work string, c catalog) {
			id := c.UpgradeEvidence[c.Archives[0].ID].Identity.Build
			writeTestFile(t, filepath.Join(work+".backups", "export", "recovery-images", strings.TrimPrefix(id, "sha256:")+".tar"), []byte("bad"))
		}},
		{"missing archive", func(t *testing.T, work string, c catalog) {
			if err := os.Remove(filepath.Join(work+".backups", "export", c.Archives[0].ID)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			work, c := fixture(t)
			test.damage(t, work, c)
			if _, err := Pin(context.Background(), work, "op", "dp-test"); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("expected cold fallback, got %v", err)
			}
			if _, err := os.Stat(pinPath(work+".backups", "op")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed fresh pin remains: %v", err)
			}
			if err := Release(work, "op"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReleaseRejectsLinkedPinDirectory(t *testing.T) {
	work := filepath.Join(t.TempDir(), "project")
	root := work + ".backups"
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	target := filepath.Join(other, "op.json")
	writeTestFile(t, target, []byte("unrelated"))
	if err := os.Symlink(other, filepath.Join(root, "upgrade-pins")); err != nil {
		t.Fatal(err)
	}
	if err := Release(work, "op"); err == nil {
		t.Fatal("accepted symlinked pin directory")
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("unrelated file removed:", err)
	}
}

func TestPinCancellationAndInvalidPaths(t *testing.T) {
	work, _ := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Pin(ctx, work, "op", "dp-test"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if err := Release(work, "../other"); err == nil {
		t.Fatal("accepted unsafe operation ID")
	}
	if err := Release("relative", "op"); err == nil {
		t.Fatal("accepted unsafe work path")
	}
}
