//go:build linux

package deploy

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ValidateSourceBackupPathSeparation rejects bind-mount aliases between the
// protected source inputs and captured state, and between an output archive
// and captured or protected state. Missing optional capture roots are ignored.
func ValidateSourceBackupPathSeparation(protected, captured, archiveExcluded []string, archive string) error {
	resolver, err := fenceReadMountResolver()
	if err != nil {
		return errComposeOfflineFence
	}
	resolve := func(path string, optional bool) (string, error) {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
			return "", errComposeOfflineFence
		}
		resolved, err := filepath.EvalSymlinks(path)
		if optional && errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", errComposeOfflineFence
		}
		return resolved, nil
	}
	var controls, roots []string
	for _, path := range protected {
		resolved, err := resolve(path, false)
		if err != nil {
			return err
		}
		var st unix.Stat_t
		if unix.Stat(resolved, &st) != nil || st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink != 1 {
			return errComposeOfflineFence
		}
		controls = append(controls, resolved)
	}
	for _, path := range captured {
		if path == "" {
			continue
		}
		resolved, err := resolve(path, true)
		if err != nil {
			return err
		}
		if resolved != "" {
			roots = append(roots, resolved)
		}
	}
	for _, control := range controls {
		for _, root := range roots {
			overlaps, err := resolver.overlap(control, root)
			if err != nil || overlaps {
				return errComposeOfflineFence
			}
		}
	}
	if archive == "" {
		return nil
	}
	for _, path := range archiveExcluded {
		resolved, err := resolve(path, true)
		if err != nil {
			return err
		}
		if resolved != "" {
			roots = append(roots, resolved)
		}
	}
	if !filepath.IsAbs(archive) || filepath.Clean(archive) != archive || archive == "/" {
		return errComposeOfflineFence
	}
	parent, err := resolve(filepath.Dir(archive), false)
	if err != nil || parent != filepath.Dir(archive) {
		return errComposeOfflineFence
	}
	// Resolve the prospective filename against the actual parent mount, so a
	// sibling outside a captured directory is not mistaken for an overlap.
	output := filepath.Join(parent, filepath.Base(archive))
	var outputPaths []fenceBackingPath
	if _, err := os.Lstat(output); err == nil {
		outputPaths, err = resolver.backing(output)
		if err != nil {
			return errComposeOfflineFence
		}
	} else if errors.Is(err, os.ErrNotExist) {
		mount, err := resolver.mountAt(parent)
		if err != nil {
			return errComposeOfflineFence
		}
		rel, err := filepath.Rel(mount.target, output)
		if err != nil {
			return errComposeOfflineFence
		}
		outputPaths = []fenceBackingPath{{major: mount.major, minor: mount.minor, path: filepath.Join(mount.root, rel)}}
	} else {
		return errComposeOfflineFence
	}
	for _, path := range append(controls, roots...) {
		backing, err := resolver.backing(path)
		if err != nil {
			return errComposeOfflineFence
		}
		for _, a := range outputPaths {
			for _, b := range backing {
				if a.major == b.major && a.minor == b.minor && fenceOverlap(a.path, b.path) {
					return errComposeOfflineFence
				}
			}
		}
	}
	return nil
}
