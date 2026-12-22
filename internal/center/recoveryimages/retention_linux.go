//go:build linux

package recoveryimages

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/recordbackup"
)

var managedDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var managedArchive = regexp.MustCompile(`^houfeng-[0-9]{8}T[0-9]{6}Z-(daily|identity|manual)-[0-9a-f]{16}\.age$`)

// readRegular rejects links and special files, including FIFOs.
func openRegular(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("not a regular file")
	}
	return f, nil
}

func readRegular(path string, limit int64) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errors.New("file too large")
	}
	return body, nil
}

func archiveName(name string) bool {
	return name != "" && filepath.Base(name) == name && strings.HasSuffix(name, ".age") && name != ".age"
}

func inventoryForKey(dir, ref string) (inventory, error) {
	var inv inventory
	if !managedDigest.MatchString(ref) {
		return inv, errors.New("invalid recovery image reference")
	}
	body, err := readRegular(filepath.Join(dir, ref+".json"), 4096)
	if err != nil {
		return inv, fmt.Errorf("read recovery image inventory: %w", err)
	}
	if err := json.Unmarshal(body, &inv); err != nil {
		return inv, err
	}
	id := recordbackup.ComposeBundleIdentity{Build: inv.Build, DatabaseImage: inv.Database, Platform: inv.Platform}
	_, validTag := scannerTag(inv.ClamAVTag)
	if inv.Version != 1 || !validIdentity(id) || !imageID.MatchString(inv.ClamAV) || !validTag || key(id, inv.ClamAVTag) != ref {
		return inv, errors.New("invalid recovery image inventory")
	}
	return inv, nil
}

func reference(root, name string) (string, error) {
	if !archiveName(name) {
		return "", errors.New("invalid recovery archive name")
	}
	body, err := readRegular(filepath.Join(root, name+".images"), 65)
	if err != nil {
		return "", fmt.Errorf("read recovery image reference: %w", err)
	}
	ref := strings.TrimSuffix(string(body), "\n")
	if string(body) != ref+"\n" || !managedDigest.MatchString(ref) {
		return "", errors.New("invalid recovery image reference")
	}
	return ref, nil
}

func checkInventory(dir, ref string) error {
	inv, err := inventoryForKey(dir, ref)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, image := range []string{inv.Build, inv.Database, inv.ClamAV} {
		if seen[image] {
			continue
		}
		seen[image] = true
		f, err := openImage(dir, image)
		if err != nil {
			return fmt.Errorf("check recovery image %s: %w", image, err)
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	return nil
}

// An independently replicated inventory may be mounted read-only and owned by
// a different account. Verification never creates a directory or a lock file.
// Every asset is opened read-only without following links and checked by digest.
func readInventory(root string, fn func(string) error) error {
	if !filepath.IsAbs(root) {
		return errors.New("archive directory must be absolute")
	}
	images := filepath.Join(root, "recovery-images")
	for _, dir := range []string{root, images} {
		st, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return errors.New("expected a recovery directory")
		}
	}
	return fn(images)
}

// CheckPruneAccess preserves the ownership and exclusive writer checks before
// the first archive deletion, even when the preceding scan needed no writes.
func CheckPruneAccess(root string) error {
	return withInventory(root, func(string) error { return nil })
}

// Check validates the inventory and all image archives for the authenticated identity.
func Check(dir string, id recordbackup.ComposeBundleIdentity, scanner string) error {
	if !validIdentity(id) {
		return errors.New("unsupported recovery image identities or platform")
	}
	return readInventory(dir, func(images string) error { return checkInventory(images, key(id, scanner)) })
}

// Link publishes the minimal image inventory reference before its archive.
func Link(dir, name string, id recordbackup.ComposeBundleIdentity, scanner string) error {
	if !archiveName(name) || !validIdentity(id) {
		return errors.New("invalid recovery archive name or identity")
	}
	return withInventory(dir, func(images string) error {
		ref := key(id, scanner)
		if _, err := inventoryForKey(images, ref); err != nil {
			return err
		}
		path := filepath.Join(dir, name+".images")
		if old, err := reference(dir, name); err == nil {
			if old != ref {
				return errors.New("recovery image reference already belongs to another inventory")
			}
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := writeAtomic(path, []byte(ref+"\n")); err != nil {
			return err
		}
		root, err := os.Open(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		return root.Sync()
	})
}

// CheckReference verifies the sidecar and all images; when identity is non-nil,
// the reference must also match the authenticated bundle identity.
func CheckReference(dir, name string, summary *recordbackup.ComposeBundleSummary) error {
	return readInventory(dir, func(images string) error {
		ref, err := reference(dir, name)
		if err != nil {
			return err
		}
		if summary != nil && (!validIdentity(summary.Identity) || ref != key(summary.Identity, summary.ScannerRef)) {
			return errors.New("recovery image reference does not match authenticated bundle")
		}
		return checkInventory(images, ref)
	})
}

// Prune removes only unreferenced, regularly named managed inventories and
// image assets. Orphan references protect in-progress archive publications.
func Prune(dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("archive directory must be absolute")
	}
	if err := trustedDir(dir); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, "recovery-images")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return withInventory(dir, func(images string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		present := make(map[string]bool, len(entries))
		for _, e := range entries {
			present[e.Name()] = true
			if strings.HasSuffix(e.Name(), ".age") && !managedArchive.MatchString(e.Name()) {
				return nil
			}
		}
		refs := map[string]bool{}
		for _, e := range entries {
			name := e.Name()
			if strings.HasSuffix(name, ".age") {
				if !present[name+".images"] {
					return fmt.Errorf("recovery archive %s has no image reference", name)
				}
				f, err := openRegular(filepath.Join(dir, name))
				if err != nil {
					return fmt.Errorf("invalid recovery archive %s: %w", name, err)
				}
				f.Close()
			}
			if strings.HasSuffix(name, ".age.images") {
				base := strings.TrimSuffix(name, ".images")
				ref, err := reference(dir, base)
				if err != nil {
					return err
				}
				refs[ref] = true
			}
		}
		keep := map[string]bool{}
		for ref := range refs {
			inv, err := inventoryForKey(images, ref)
			if err != nil {
				return err
			}
			keep[ref+".json"] = true
			for _, id := range []string{inv.Build, inv.Database, inv.ClamAV} {
				asset := strings.TrimPrefix(id, "sha256:") + ".tar"
				keep[asset], keep[asset+".sha256"] = true, true
				for _, path := range []string{asset, asset + ".sha256"} {
					st, err := os.Lstat(filepath.Join(images, path))
					if err != nil || !st.Mode().IsRegular() {
						return fmt.Errorf("missing or unsafe recovery image asset %s", path)
					}
				}
			}
		}
		assets, err := os.ReadDir(images)
		if err != nil {
			return err
		}
		var remove []string
		for _, e := range assets {
			name := e.Name()
			base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(name, ".sha256"), ".tar"), ".json")
			managed := managedDigest.MatchString(base) && (name == base+".json" || name == base+".tar" || name == base+".tar.sha256")
			if managed && !keep[name] {
				st, err := os.Lstat(filepath.Join(images, name))
				if err != nil {
					return err
				}
				if !st.Mode().IsRegular() {
					return fmt.Errorf("unsafe managed recovery image asset %s", name)
				}
				remove = append(remove, name)
			}
		}
		for _, name := range remove {
			if err := os.Remove(filepath.Join(images, name)); err != nil {
				return err
			}
		}
		f, err := os.Open(images)
		if err != nil {
			return err
		}
		defer f.Close()
		return f.Sync()
	})
}
