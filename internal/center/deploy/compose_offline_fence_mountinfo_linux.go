//go:build linux

package deploy

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

type fenceMountInfo struct {
	id           uint64
	major, minor uint32
	root, target string
}

type fenceBackingPath struct {
	major, minor uint32
	path         string
}

type fenceMountResolver struct {
	byID    map[uint64]fenceMountInfo
	mounts  []fenceMountInfo
	mountID func(string) (uint64, error)
	cache   map[string][]fenceBackingPath
	current map[string]fenceMountInfo
}

// mountinfo escapes whitespace and backslashes as three-digit octal sequences.
func fenceMountField(s string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			out.WriteByte(s[i])
			continue
		}
		if i+3 >= len(s) {
			return "", errComposeOfflineFence
		}
		switch s[i+1 : i+4] {
		case "040":
			out.WriteByte(' ')
		case "011":
			out.WriteByte('\t')
		case "012":
			out.WriteByte('\n')
		case "134":
			out.WriteByte('\\')
		default:
			return "", errComposeOfflineFence
		}
		i += 3
	}
	return out.String(), nil
}

func fenceParseMountResolver(data []byte, mountID func(string) (uint64, error)) (*fenceMountResolver, error) {
	r := &fenceMountResolver{byID: make(map[uint64]fenceMountInfo), mountID: mountID, cache: make(map[string][]fenceBackingPath), current: make(map[string]fenceMountInfo)}
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		parts := strings.SplitN(line, " - ", 2)
		if len(parts) != 2 {
			return nil, errComposeOfflineFence
		}
		fields := strings.Fields(parts[0])
		if len(fields) < 6 || len(strings.Fields(parts[1])) < 3 {
			return nil, errComposeOfflineFence
		}
		id, err := strconv.ParseUint(fields[0], 10, 64)
		device := strings.Split(fields[2], ":")
		if err != nil || len(device) != 2 {
			return nil, errComposeOfflineFence
		}
		major, e1 := strconv.ParseUint(device[0], 10, 32)
		minor, e2 := strconv.ParseUint(device[1], 10, 32)
		root, e3 := fenceMountField(fields[3])
		target, e4 := fenceMountField(fields[4])
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || (filepath.IsAbs(root) && filepath.Clean(root) != root) || !filepath.IsAbs(target) || filepath.Clean(target) != target {
			return nil, errComposeOfflineFence
		}
		m := fenceMountInfo{id: id, major: uint32(major), minor: uint32(minor), root: root, target: target}
		if _, exists := r.byID[id]; exists {
			return nil, errComposeOfflineFence
		}
		r.byID[id] = m
		r.mounts = append(r.mounts, m)
	}
	return r, nil
}

func fenceReadMountResolver() (*fenceMountResolver, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, errComposeOfflineFence
	}
	return fenceParseMountResolver(data, func(path string) (uint64, error) {
		var st unix.Statx_t
		if unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_MNT_ID, &st) != nil || st.Mask&unix.STATX_MNT_ID == 0 {
			return 0, errComposeOfflineFence
		}
		return st.Mnt_id, nil
	})
}

func fencePathWithin(parent, child string) bool {
	return parent == child || parent == "/" || strings.HasPrefix(child, parent+"/")
}

func (r *fenceMountResolver) mountAt(path string) (fenceMountInfo, error) {
	if m, ok := r.current[path]; ok {
		return m, nil
	}
	id, err := r.mountID(path)
	m, ok := r.byID[id]
	// The mount table identifies the backing filesystem. An inode on a Btrfs
	// subvolume can report a different device from the containing mount.
	// Non-path roots such as nsfs entries cannot describe backing file paths.
	if err != nil || !ok || !filepath.IsAbs(m.root) || !fencePathWithin(m.target, path) {
		return fenceMountInfo{}, errComposeOfflineFence
	}
	r.current[path] = m
	return m, nil
}

// Include visible nested mounts: a bind of a parent also exposes any mounts
// beneath it, even when those mounts have different backing devices.
func (r *fenceMountResolver) backing(path string) ([]fenceBackingPath, error) {
	if paths, ok := r.cache[path]; ok {
		return paths, nil
	}
	m, err := r.mountAt(path)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(m.target, path)
	if err != nil {
		return nil, errComposeOfflineFence
	}
	paths := []fenceBackingPath{{major: m.major, minor: m.minor, path: filepath.Join(m.root, rel)}}
	for _, child := range r.mounts {
		if child.target == path || !fencePathWithin(path, child.target) {
			continue
		}
		visible, err := r.mountAt(child.target)
		if err != nil {
			return nil, err
		}
		if visible.id == child.id {
			paths = append(paths, fenceBackingPath{major: child.major, minor: child.minor, path: child.root})
		}
	}
	r.cache[path] = paths
	return paths, nil
}

func (r *fenceMountResolver) overlap(a, b string) (bool, error) {
	aa, err := r.backing(a)
	if err != nil {
		return false, err
	}
	bb, err := r.backing(b)
	if err != nil {
		return false, err
	}
	for _, x := range aa {
		for _, y := range bb {
			if x.major == y.major && x.minor == y.minor && fenceOverlap(x.path, y.path) {
				return true, nil
			}
		}
	}
	return false, nil
}
