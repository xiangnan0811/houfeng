//go:build linux

package recoveryimages

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"houfeng/internal/center/recordbackup"
)

type fakeDocker struct {
	images map[string]imageInfo
	assets map[string][]byte
	saves  map[string]int
	loads  int
	tags   int
}

func (d *fakeDocker) inspect(_ context.Context, ref string) (imageInfo, bool, error) {
	v, ok := d.images[ref]
	return v, ok, nil
}
func (d *fakeDocker) save(_ context.Context, id string, out io.Writer) error {
	b, ok := d.assets[id]
	if !ok {
		return errors.New("image unavailable")
	}
	d.saves[id]++
	_, err := out.Write(b)
	return err
}
func (d *fakeDocker) load(_ context.Context, in io.Reader) error {
	b, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	for id, asset := range d.assets {
		if bytes.Equal(asset, b) {
			d.images[id] = imageInfo{ID: id, OS: "linux", Architecture: "amd64"}
			d.loads++
			return nil
		}
	}
	return errors.New("unknown image")
}
func (d *fakeDocker) tag(_ context.Context, id, tag string) error {
	d.images[tag] = d.images[id]
	d.tags++
	return nil
}

func imageFixture(t *testing.T, name string, tags []string) (string, []byte) {
	t.Helper()
	config := []byte(`{"image":"` + name + `"}`)
	h := sha256.Sum256(config)
	digest := hex.EncodeToString(h[:])
	id := "sha256:" + digest
	manifest, err := json.Marshal([]struct {
		Config   string
		RepoTags []string
		Layers   []string
	}{{digest + ".json", tags, []string{}}})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, entry := range []struct {
		name string
		data []byte
	}{{digest + ".json", config}, {"manifest.json", manifest}} {
		if err := tw.WriteHeader(&tar.Header{Name: entry.name, Mode: 0600, Size: int64(len(entry.data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return id, buf.Bytes()
}

func fixture(t *testing.T) (*fakeDocker, recordbackup.ComposeBundleIdentity) {
	t.Helper()
	app, appTar := imageFixture(t, "app", nil)
	pg, pgTar := imageFixture(t, "postgres", nil)
	clam, clamTar := imageFixture(t, "clamav", nil)
	info := func(id string) imageInfo { return imageInfo{ID: id, OS: "linux", Architecture: "amd64"} }
	return &fakeDocker{images: map[string]imageInfo{app: info(app), pg: info(pg), clam: info(clam), postgresTag: info(pg), clamavTag: info(clam)}, assets: map[string][]byte{app: appTar, pg: pgTar, clam: clamTar}, saves: map[string]int{}}, recordbackup.ComposeBundleIdentity{Build: app, DatabaseImage: pg, Platform: "linux/amd64", DeploymentID: "deployment"}
}

func TestSaveEnsureAndDeduplicate(t *testing.T) {
	ctx := context.Background()
	d, id := fixture(t)
	dir := t.TempDir()
	if err := save(ctx, d, dir, id, clamavTag, d.images[clamavTag].ID); err != nil {
		t.Fatal(err)
	}
	if err := save(ctx, d, dir, id, clamavTag, d.images[clamavTag].ID); err != nil {
		t.Fatal(err)
	}
	for image, count := range d.saves {
		if count != 1 {
			t.Fatalf("saved %s %d times", image, count)
		}
	}
	d.images = map[string]imageInfo{}
	if err := ensure(ctx, d, dir, id, clamavTag); err != nil {
		t.Fatal(err)
	}
	if d.loads != 3 || d.images[postgresTag].ID != id.DatabaseImage || d.images[clamavTag].ID == "" {
		t.Fatalf("unexpected restored images: %#v, loads %d", d.images, d.loads)
	}
	if err := ensure(ctx, d, dir, id, clamavTag); err != nil {
		t.Fatal(err)
	}
	if d.loads != 3 || d.tags != 2 {
		t.Fatalf("unnecessary reload or retag: loads %d tags %d", d.loads, d.tags)
	}
}

func TestPreserveEarlierClamAVForSameIdentity(t *testing.T) {
	ctx := context.Background()
	d, id := fixture(t)
	dir := t.TempDir()
	if err := save(ctx, d, dir, id, clamavTag, d.images[clamavTag].ID); err != nil {
		t.Fatal(err)
	}
	original := d.images[clamavTag].ID
	newID, newTar := imageFixture(t, "updated clamav", nil)
	d.assets[newID] = newTar
	d.images[clamavTag] = imageInfo{ID: newID, OS: "linux", Architecture: "amd64"}
	delete(d.images, original)
	if err := save(ctx, d, dir, id, clamavTag, d.images[clamavTag].ID); err != nil {
		t.Fatal(err)
	}
	d.images = map[string]imageInfo{}
	if err := ensure(ctx, d, dir, id, clamavTag); err != nil {
		t.Fatal(err)
	}
	if d.images[clamavTag].ID != original {
		t.Fatal("earlier recovery inventory was replaced")
	}
}

func TestLegacyScannerInventoryRemainsReadable(t *testing.T) {
	ctx := context.Background()
	d, id := fixture(t)
	dir := t.TempDir()
	d.images[legacyClamavTag] = d.images[clamavTag]
	delete(d.images, clamavTag)
	if err := save(ctx, d, dir, id, legacyClamavTag, d.images[legacyClamavTag].ID); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, key(id, legacyClamavTag)+".json")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var inv inventory
	if err := json.Unmarshal(body, &inv); err != nil {
		t.Fatal(err)
	}
	inv.ClamAVTag = ""
	legacy, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	if err := save(ctx, d, dir, id, legacyClamavTag, d.images[legacyClamavTag].ID); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, legacy) {
		t.Fatalf("legacy inventory changed: %v", err)
	}
	d.images = map[string]imageInfo{}
	if err := ensure(ctx, d, dir, id, legacyClamavTag); err != nil {
		t.Fatal(err)
	}
	if d.images[legacyClamavTag].ID != inv.ClamAV || d.images[clamavTag].ID != "" {
		t.Fatalf("legacy scanner restored with wrong tag: %#v", d.images)
	}
}

func TestScannerInventoryRejectsMismatchedTagAndID(t *testing.T) {
	ctx := context.Background()
	d, id := fixture(t)
	dir := t.TempDir()
	scanner := d.images[clamavTag].ID
	if err := save(ctx, d, dir, id, clamavTag, id.Build); err == nil {
		t.Fatal("accepted scanner image ID mismatch")
	}
	if err := save(ctx, d, dir, id, clamavTag, scanner); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, key(id, clamavTag)+".json")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var inv inventory
	if err := json.Unmarshal(body, &inv); err != nil {
		t.Fatal(err)
	}
	inv.ClamAVTag = "clamav/clamav:unknown"
	body, err = json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	d.images = map[string]imageInfo{}
	if err := ensure(ctx, d, dir, id, clamavTag); err == nil || d.loads != 0 || d.tags != 0 {
		t.Fatal("unknown scanner tag accepted or modified Docker")
	}
}

func TestEnsureRejectsConflictingTagsBeforeLoading(t *testing.T) {
	for _, tag := range []string{postgresTag, clamavTag} {
		t.Run(tag, func(t *testing.T) {
			ctx := context.Background()
			d, id := fixture(t)
			dir := t.TempDir()
			if err := save(ctx, d, dir, id, clamavTag, d.images[clamavTag].ID); err != nil {
				t.Fatal(err)
			}
			d.images = map[string]imageInfo{tag: {ID: "sha256:" + strings.Repeat("f", 64), OS: "linux", Architecture: "amd64"}}
			if err := ensure(ctx, d, dir, id, clamavTag); err == nil {
				t.Fatal("expected tag conflict")
			}
			if d.loads != 0 || d.tags != 0 {
				t.Fatal("mutated images despite conflict")
			}
		})
	}
}

func TestEnsureRejectsCorruptAndTaggedAssets(t *testing.T) {
	ctx := context.Background()
	d, id := fixture(t)
	dir := t.TempDir()
	if err := save(ctx, d, dir, id, clamavTag, d.images[clamavTag].ID); err != nil {
		t.Fatal(err)
	}
	path := imagePath(dir, id.Build)
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	d.images = map[string]imageInfo{}
	if err := ensure(ctx, d, dir, id, clamavTag); err == nil || d.loads != 0 {
		t.Fatal("corrupt image was accepted")
	}
	badID, bad := imageFixture(t, "tagged", []string{"postgres:16.12"})
	f, err := os.CreateTemp(dir, "tagged")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(bad); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := validateImage(f, badID); err == nil {
		t.Fatal("tagged image archive was accepted")
	}
}

type captureDocker struct {
	*fakeDocker
	loaded []byte
}

func (d *captureDocker) load(_ context.Context, in io.Reader) error {
	var err error
	d.loaded, err = io.ReadAll(in)
	return err
}

func TestLoadImageOmitsOCIReferences(t *testing.T) {
	config := []byte(`{"architecture":"amd64"}`)
	sum := sha256.Sum256(config)
	digest := hex.EncodeToString(sum[:])
	id := "sha256:" + digest
	manifest, err := json.Marshal([]struct {
		Config   string
		RepoTags []string
	}{{"blobs/sha256/" + digest, nil}})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(t.TempDir(), "image")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tw := tar.NewWriter(f)
	for _, entry := range []struct {
		name string
		body []byte
	}{
		{"blobs/sha256/" + digest, config},
		{"manifest.json", manifest},
		{"index.json", []byte(`{"manifests":[{"annotations":{"org.opencontainers.image.ref.name":"postgres:16.12"}}]}`)},
		{"oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`)},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: entry.name, Mode: 0600, Size: int64(len(entry.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := validateImage(f, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	d := &captureDocker{}
	if err := loadImage(context.Background(), d, f); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(d.loaded))
	seen := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		seen[hdr.Name] = true
	}
	if seen["index.json"] || seen["oci-layout"] || !seen["manifest.json"] || !seen["blobs/sha256/"+digest] {
		t.Fatalf("unexpected loaded files: %v", seen)
	}
}

func TestInventoryRequiresOperatorOwnedDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if err := withInventory(dir, func(string) error { return nil }); err == nil {
		t.Fatal("accepted writable directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := withInventory(link, func(string) error { return nil }); err == nil {
		t.Fatal("accepted symlink directory")
	}
}
