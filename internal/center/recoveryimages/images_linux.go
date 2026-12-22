//go:build linux

// Package recoveryimages stores the local images needed for ordinary Compose
// recovery alongside, but independently of, encrypted backup archives. The
// inventory is trusted operator-controlled input; its checksums detect damage,
// not malicious replacement of both an image and its checksum.
package recoveryimages

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/recordbackup"
)

const postgresTag = "postgres:16.12"
const legacyClamavTag = "clamav/clamav:1.4.3"
const clamavTag = "clamav/clamav:1.4.7"

var imageID = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

type inventory struct {
	Version   int    `json:"version"`
	Build     string `json:"build"`
	Database  string `json:"database"`
	Platform  string `json:"platform"`
	ClamAV    string `json:"clamav"`
	ClamAVTag string `json:"clamav_tag,omitempty"`
}

func scannerTag(tag string) (string, bool) {
	switch tag {
	case "", legacyClamavTag:
		return legacyClamavTag, true
	case clamavTag:
		return clamavTag, true
	default:
		return "", false
	}
}

type imageInfo struct {
	ID           string
	OS           string `json:"Os"`
	Architecture string
}

type dockerClient interface {
	inspect(context.Context, string) (imageInfo, bool, error)
	save(context.Context, string, io.Writer) error
	load(context.Context, io.Reader) error
	tag(context.Context, string, string) error
}

type localDocker struct{}

func dockerCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", append([]string{"--host", "unix:///var/run/docker.sock"}, args...)...)
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	return cmd
}

func (localDocker) inspect(ctx context.Context, ref string) (imageInfo, bool, error) {
	cmd := dockerCommand(ctx, "image", "inspect", ref)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return imageInfo{}, false, ctx.Err()
		}
		if strings.Contains(stderr.String(), "No such image:") {
			return imageInfo{}, false, nil
		}
		return imageInfo{}, false, fmt.Errorf("inspect local Docker image: %w", err)
	}
	var infos []imageInfo
	if err := json.Unmarshal(out.Bytes(), &infos); err != nil || len(infos) != 1 || !imageID.MatchString(infos[0].ID) {
		return imageInfo{}, false, errors.New("invalid local Docker image inspection")
	}
	return infos[0], true, nil
}

func (localDocker) save(ctx context.Context, id string, out io.Writer) error {
	cmd := dockerCommand(ctx, "image", "save", id)
	cmd.Stdout, cmd.Stderr = out, io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("save local Docker image: %w", err)
	}
	return nil
}
func (localDocker) load(ctx context.Context, in io.Reader) error {
	cmd := dockerCommand(ctx, "image", "load")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, io.Discard, io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("load local Docker image: %w", err)
	}
	return nil
}
func (localDocker) tag(ctx context.Context, id, tag string) error {
	cmd := dockerCommand(ctx, "image", "tag", id, tag)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("tag local Docker image: %w", err)
	}
	return nil
}

func validIdentity(id recordbackup.ComposeBundleIdentity) bool {
	return imageID.MatchString(id.Build) && imageID.MatchString(id.DatabaseImage) && (id.Platform == "linux/amd64" || id.Platform == "linux/arm64")
}

func key(id recordbackup.ComposeBundleIdentity, scanner string) string {
	// Preserve the exact key of pre-upgrade inventories and their .images links.
	input := id.Build + "\n" + id.DatabaseImage + "\n" + id.Platform
	if scanner != "" && scanner != legacyClamavTag {
		input += "\n" + scanner
	}
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:])
}

// Save records exact local Houfeng, PostgreSQL and ClamAV images. The archive
// directory must be an existing operator-controlled directory. Images are
// shared by ID between recovery points; the caller must copy recovery-images
// together with the encrypted backups to the independent recovery location.
// Since the bundle identity does not include ClamAV's image ID, the first
// saved ClamAV image remains associated with that identity on later saves.
func Save(ctx context.Context, archiveDirectory string, id recordbackup.ComposeBundleIdentity, scannerRef, scannerID string) error {
	return withInventory(archiveDirectory, func(dir string) error { return save(ctx, localDocker{}, dir, id, scannerRef, scannerID) })
}

// Ensure checks the exact images for the backup and loads missing ones only
// from the operator-controlled recovery-images directory. Conflicting pinned
// service tags are never replaced.
func Ensure(ctx context.Context, archiveDirectory string, summary recordbackup.ComposeBundleSummary) error {
	return withInventory(archiveDirectory, func(dir string) error {
		return ensure(ctx, localDocker{}, dir, summary.Identity, summary.ScannerRef)
	})
}

func trustedDir(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm()&0022 != 0 || int(sys.Uid) != os.Geteuid() {
		return fmt.Errorf("recovery image directory must be owned by the operator and not writable by others: %s", path)
	}
	return nil
}

func withInventory(root string, fn func(string) error) error {
	if !filepath.IsAbs(root) {
		return errors.New("archive directory must be absolute")
	}
	if err := trustedDir(root); err != nil {
		return err
	}
	dir := filepath.Join(root, "recovery-images")
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := trustedDir(dir); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	defer unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return fn(dir)
}

func inspectRequired(ctx context.Context, d dockerClient, ref, expected, platform string) (string, error) {
	info, found, err := d.inspect(ctx, ref)
	if err != nil {
		return "", err
	}
	if !found || expected != "" && info.ID != expected {
		return "", fmt.Errorf("required local image %s is missing or does not match", ref)
	}
	if info.OS+"/"+info.Architecture != platform {
		return "", fmt.Errorf("image %s platform does not match %s", ref, platform)
	}
	return info.ID, nil
}

func save(ctx context.Context, d dockerClient, dir string, id recordbackup.ComposeBundleIdentity, scannerRef, scannerID string) error {
	if !validIdentity(id) {
		return errors.New("unsupported recovery image identities or platform")
	}
	if _, ok := scannerTag(scannerRef); !ok || scannerRef == "" || !imageID.MatchString(scannerID) {
		return errors.New("unsupported recovery scanner identity")
	}
	if _, err := inspectRequired(ctx, d, id.Build, id.Build, id.Platform); err != nil {
		return err
	}
	if _, err := inspectRequired(ctx, d, postgresTag, id.DatabaseImage, id.Platform); err != nil {
		return err
	}
	clam, err := inspectRequired(ctx, d, scannerRef, scannerID, id.Platform)
	if err != nil {
		return err
	}
	inv := inventory{Version: 1, Build: id.Build, Database: id.DatabaseImage, Platform: id.Platform, ClamAV: clam, ClamAVTag: scannerRef}
	manifest := filepath.Join(dir, key(id, scannerRef)+".json")
	if body, err := os.ReadFile(manifest); err == nil {
		var old inventory
		if json.Unmarshal(body, &old) != nil || old.Version != 1 || old.Build != id.Build || old.Database != id.DatabaseImage || old.Platform != id.Platform || !imageID.MatchString(old.ClamAV) {
			return errors.New("invalid recovery image inventory")
		}
		oldTag, ok := scannerTag(old.ClamAVTag)
		if !ok || oldTag != scannerRef {
			return errors.New("recovery scanner tag differs from existing inventory")
		}
		inv = old
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	seen := map[string]bool{}
	for _, image := range []string{id.Build, id.DatabaseImage, inv.ClamAV} {
		if !seen[image] {
			if err := saveImage(ctx, d, dir, image); err != nil {
				return err
			}
			seen[image] = true
		}
	}
	body, err := json.Marshal(inv)
	if err != nil {
		return err
	}
	if err := writeAtomic(manifest, body); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func ensure(ctx context.Context, d dockerClient, dir string, id recordbackup.ComposeBundleIdentity, scanner string) error {
	if !validIdentity(id) {
		return errors.New("unsupported recovery image identities or platform")
	}
	inv, err := inventoryForKey(dir, key(id, scanner))
	if err != nil {
		return err
	}
	tag, ok := scannerTag(inv.ClamAVTag)
	if !ok {
		return errors.New("invalid recovery scanner tag")
	}
	// Check all service tags before any load or tag operation.
	for _, pair := range [][2]string{{postgresTag, id.DatabaseImage}, {tag, inv.ClamAV}} {
		info, found, err := d.inspect(ctx, pair[0])
		if err != nil {
			return err
		}
		if found && (info.ID != pair[1] || info.OS+"/"+info.Architecture != id.Platform) {
			return fmt.Errorf("local image tag %s conflicts with recovery inventory", pair[0])
		}
	}
	seen := map[string]bool{}
	for _, image := range []string{id.Build, id.DatabaseImage, inv.ClamAV} {
		if seen[image] {
			continue
		}
		seen[image] = true
		info, found, err := d.inspect(ctx, image)
		if err != nil {
			return err
		}
		if !found {
			f, err := openImage(dir, image)
			if err != nil {
				return err
			}
			err = loadImage(ctx, d, f)
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			info, found, err = d.inspect(ctx, image)
			if err != nil {
				return err
			}
		}
		if !found || info.ID != image || info.OS+"/"+info.Architecture != id.Platform {
			return fmt.Errorf("loaded image %s does not match recovery identity or platform", image)
		}
	}
	for _, pair := range [][2]string{{postgresTag, id.DatabaseImage}, {tag, inv.ClamAV}} {
		info, found, err := d.inspect(ctx, pair[0])
		if err != nil {
			return err
		}
		if found {
			if info.ID != pair[1] {
				return fmt.Errorf("local image tag %s changed during recovery", pair[0])
			}
			continue
		}
		if err := d.tag(ctx, pair[1], pair[0]); err != nil {
			return err
		}
	}
	return nil
}

func imagePath(dir, id string) string {
	return filepath.Join(dir, strings.TrimPrefix(id, "sha256:")+".tar")
}

func saveImage(ctx context.Context, d dockerClient, dir, id string) error {
	path := imagePath(dir, id)
	if _, err := os.Stat(path); err == nil {
		f, err := openImage(dir, id)
		if err == nil {
			return f.Close()
		}
		if _, statErr := os.Stat(path + ".sha256"); !errors.Is(statErr, os.ErrNotExist) {
			return err
		}
		// A crash between publishing the tar and its checksum leaves an orphan.
		if err := os.Remove(path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(dir, ".image-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = d.save(ctx, id, f); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	f, err = os.Open(f.Name())
	if err != nil {
		return err
	}
	sum, err := validateImage(f, id)
	f.Close()
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	return writeAtomic(path+".sha256", []byte(sum+"\n"))
}

func openImage(dir, id string) (*os.File, error) {
	path := imagePath(dir, id)
	body, err := readRegular(path+".sha256", 65)
	if err != nil {
		return nil, err
	}
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	sum, err := validateImage(f, id)
	if err != nil || string(body) != sum+"\n" {
		f.Close()
		return nil, errors.New("recovery image asset failed integrity validation")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Validate the untagged Docker save manifest before handing it to Docker: a
// load must never import arbitrary tags or a different image configuration.
func validateImage(f *os.File, id string) (string, error) {
	h := sha256.New()
	tr := tar.NewReader(io.TeeReader(f, h))
	digest := strings.TrimPrefix(id, "sha256:")
	legacyConfig, blobConfig := digest+".json", "blobs/sha256/"+digest
	var manifest, config bool
	var manifestConfig, foundConfig string
	var layers []string
	files := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			if files[hdr.Name] {
				return "", errors.New("duplicate recovery image file")
			}
			files[hdr.Name] = true
		}
		switch hdr.Name {
		case "repositories":
			return "", errors.New("tagged recovery image asset")
		case "manifest.json":
			if manifest || hdr.Size > 1<<20 {
				return "", errors.New("invalid image manifest")
			}
			manifest = true
			var entries []struct {
				Config   string
				RepoTags []string
				Layers   []string
			}
			if err := json.NewDecoder(tr).Decode(&entries); err != nil || len(entries) != 1 || (entries[0].Config != legacyConfig && entries[0].Config != blobConfig) || len(entries[0].RepoTags) != 0 {
				return "", errors.New("invalid or tagged image manifest")
			}
			manifestConfig = entries[0].Config
			layers = entries[0].Layers
		case legacyConfig, blobConfig:
			if config || hdr.Size > 16<<20 {
				return "", errors.New("invalid image configuration")
			}
			config = true
			foundConfig = hdr.Name
			ch := sha256.New()
			if _, err := io.Copy(ch, tr); err != nil {
				return "", err
			}
			if "sha256:"+hex.EncodeToString(ch.Sum(nil)) != id {
				return "", errors.New("image configuration digest mismatch")
			}
		}
	}
	if !manifest || !config || manifestConfig != foundConfig || !files["manifest.json"] || !files[manifestConfig] {
		return "", errors.New("incomplete recovery image asset")
	}
	for _, layer := range layers {
		if !files[layer] {
			return "", errors.New("missing recovery image layer")
		}
	}
	// tar.Reader stops at end-of-archive markers; include all trailing bytes.
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Newer Docker saves may also contain an OCI index with named references.
// Feed Docker only the already validated Docker manifest, not that index, so
// loading by immutable ID cannot import or replace any service tags.
func loadImage(ctx context.Context, d dockerClient, f *os.File) error {
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		tr := tar.NewReader(f)
		tw := tar.NewWriter(writer)
		var result error
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				result = err
				break
			}
			if hdr.Name == "index.json" || hdr.Name == "oci-layout" {
				continue
			}
			if err := tw.WriteHeader(hdr); err != nil {
				result = err
				break
			}
			if _, err := io.Copy(tw, tr); err != nil {
				result = err
				break
			}
		}
		if err := tw.Close(); result == nil {
			result = err
		}
		writer.CloseWithError(result)
		done <- result
	}()
	err := d.load(ctx, reader)
	reader.CloseWithError(err)
	copyErr := <-done
	if err != nil {
		return err
	}
	return copyErr
}

func writeAtomic(path string, body []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".metadata-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(body); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
