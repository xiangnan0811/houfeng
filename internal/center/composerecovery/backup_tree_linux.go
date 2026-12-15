//go:build linux

package composerecovery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// backupTreeVersion identifies the exact source object and detects writes,
// replacement, permission, owner, and xattr changes between the two walks.
// ctime changes on metadata and xattr updates, even if mtime is restored.
type backupTreeVersion struct {
	dev, ino       uint64
	size           int64
	mode, uid, gid uint32
	mtime, ctime   unix.Timespec
}

func backupTreeStat(st unix.Stat_t) backupTreeVersion {
	return backupTreeVersion{uint64(st.Dev), st.Ino, st.Size, st.Mode, st.Uid, st.Gid, st.Mtim, st.Ctim}
}

var errBackupTreeChanged = errors.New("backup source changed while copying")

// backupTreeCopy makes the initial copy while writers are running. A file that
// changes during this pass is discarded and recopied after the write fence.
func backupTreeCopy(ctx context.Context, source, target string) (map[string]backupTreeVersion, error) {
	versions := make(map[string]backupTreeVersion)
	if err := backupTreeWalk(ctx, source, target, versions, false, false); err != nil {
		return nil, err
	}
	return versions, nil
}

// backupTreeReconcile repeats the source inventory with writers fenced. Files
// retained from the first pass must have exactly the same inode and metadata;
// newly created and changed files are recopied, and removed paths are deleted.
func backupTreeReconcile(ctx context.Context, source, target string, versions map[string]backupTreeVersion) error {
	return backupTreeWalk(ctx, source, target, versions, true, false)
}

func backupTreeWalk(ctx context.Context, source, target string, versions map[string]backupTreeVersion, fenced, sourceLinks bool) error {
	seen := make(map[string]bool)
	var links map[sourceLinkIdentity][]sourceLinkEntry
	if sourceLinks {
		links = make(map[sourceLinkIdentity][]sourceLinkEntry)
	}
	var dirs []string
	err := filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if !fenced && errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(target, rel)
		var st unix.Stat_t
		if err := unix.Lstat(path, &st); err != nil {
			if !fenced && errors.Is(err, unix.ENOENT) {
				return nil
			}
			return err
		}
		kind := st.Mode & unix.S_IFMT
		if kind != unix.S_IFREG && kind != unix.S_IFDIR {
			return fmt.Errorf("unsupported backup object %q", rel)
		}
		if kind == unix.S_IFREG && st.Nlink != 1 {
			if !fenced {
				delete(versions, rel)
				return nil
			}
			if sourceLinks && st.Nlink == 2 {
				id := sourceLinkIdentity{device: uint64(st.Dev), inode: st.Ino}
				links[id] = append(links[id], sourceLinkEntry{path: rel, stat: st})
				seen[rel] = true
				return nil
			}
			return fmt.Errorf("hard-linked backup object %q", rel)
		}
		seen[rel] = true
		if kind == unix.S_IFDIR {
			if err := os.MkdirAll(dest, 0700); err != nil {
				return err
			}
			dirs = append(dirs, rel)
			return nil
		}
		if fenced && versions[rel] == backupTreeStat(st) {
			if _, err := os.Lstat(dest); err == nil {
				return nil
			}
		}
		if err := backupCopyFile(ctx, path, dest, st); err != nil {
			if !fenced && (errors.Is(err, errBackupTreeChanged) || errors.Is(err, os.ErrNotExist)) {
				delete(versions, rel)
				return nil
			}
			return err
		}
		versions[rel] = backupTreeStat(st)
		return nil
	})
	if err != nil {
		return err
	}
	if sourceLinks {
		if err := sourceCaptureCopyLinks(ctx, source, target, links); err != nil {
			return err
		}
	}
	if fenced {
		// Remove bottom-up so a deleted subtree cannot survive in the bundle.
		var stale []string
		err = filepath.WalkDir(target, func(path string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(target, path)
			if err != nil {
				return err
			}
			if !seen[rel] {
				stale = append(stale, path)
			}
			return nil
		})
		if err != nil {
			return err
		}
		for i := len(stale) - 1; i >= 0; i-- {
			if err := os.Remove(stale[i]); err != nil {
				return err
			}
		}
	}
	// Set directory metadata after children have been created or removed.
	for i := len(dirs) - 1; i >= 0; i-- {
		rel := dirs[i]
		if err := backupCopyDirectoryMetadata(filepath.Join(source, rel), filepath.Join(target, rel)); err != nil {
			if !fenced && (errors.Is(err, errBackupTreeChanged) || errors.Is(err, os.ErrNotExist)) {
				continue
			}
			return err
		}
	}
	return nil
}

func backupOpenSource(path string, flags int) (*os.File, unix.Stat_t, error) {
	var st unix.Stat_t
	fd, err := unix.Open(path, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, st, err
	}
	file := os.NewFile(uintptr(fd), path)
	if err := unix.Fstat(fd, &st); err != nil {
		file.Close()
		return nil, st, err
	}
	return file, st, nil
}

func backupCopyFile(ctx context.Context, source, target string, expected unix.Stat_t) error {
	in, before, err := backupOpenSource(source, unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer in.Close()
	if backupTreeStat(before) != backupTreeStat(expected) || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 {
		return errBackupTreeChanged
	}
	out, err := os.CreateTemp(filepath.Dir(target), ".backup-copy-")
	if err != nil {
		return err
	}
	tmp := out.Name()
	defer os.Remove(tmp)
	defer out.Close()
	if _, err = io.Copy(out, backupContextReader{ctx: ctx, reader: in}); err != nil {
		return err
	}
	if err = backupCopyMetadata(int(in.Fd()), int(out.Fd()), before); err != nil {
		return err
	}
	var after, named unix.Stat_t
	if err = unix.Fstat(int(in.Fd()), &after); err != nil {
		return err
	}
	if err = unix.Lstat(source, &named); err != nil {
		return err
	}
	if backupTreeStat(before) != backupTreeStat(after) || backupTreeStat(after) != backupTreeStat(named) || after.Nlink != 1 || named.Nlink != 1 {
		return errBackupTreeChanged
	}
	if err = out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

type backupContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r backupContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func backupCopyDirectoryMetadata(source, target string) error {
	in, before, err := backupOpenSource(source, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer in.Close()
	out, _, err := backupOpenSource(target, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer out.Close()
	if err := backupCopyMetadata(int(in.Fd()), int(out.Fd()), before); err != nil {
		return err
	}
	var after unix.Stat_t
	if err := unix.Fstat(int(in.Fd()), &after); err != nil {
		return err
	}
	if backupTreeStat(before) != backupTreeStat(after) {
		return errBackupTreeChanged
	}
	return nil
}

func backupCopyMetadata(src, dst int, st unix.Stat_t) error {
	if err := unix.Fchown(dst, int(st.Uid), int(st.Gid)); err != nil {
		return err
	}
	if err := unix.Fchmod(dst, st.Mode&07777); err != nil {
		return err
	}
	oldSize, err := unix.Flistxattr(dst, nil)
	if err != nil {
		return err
	}
	if oldSize > 0 {
		old := make([]byte, oldSize)
		oldSize, err = unix.Flistxattr(dst, old)
		if err != nil {
			return err
		}
		for _, name := range strings.Split(string(old[:oldSize]), "\x00") {
			if name != "" {
				if err := unix.Fremovexattr(dst, name); err != nil {
					return err
				}
			}
		}
	}
	n, err := unix.Flistxattr(src, nil)
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	list := make([]byte, n)
	n, err = unix.Flistxattr(src, list)
	if err != nil {
		return err
	}
	for _, name := range strings.Split(string(list[:n]), "\x00") {
		if name == "" {
			continue
		}
		size, err := unix.Fgetxattr(src, name, nil)
		if err != nil {
			return err
		}
		value := make([]byte, size)
		size, err = unix.Fgetxattr(src, name, value)
		if err != nil {
			return err
		}
		if err := unix.Fsetxattr(dst, name, value[:size], 0); err != nil {
			return err
		}
	}
	return nil
}
