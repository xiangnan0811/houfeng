package backupfence

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/recoveryfs"
)

// recoveryAnchor is an immutable registration in the original device domain.
type recoveryAnchor struct {
	Version         int                `json:"version"`
	Name            string             `json:"name"`
	DirectoryDevice uint64             `json:"directory_device"`
	DirectoryInode  uint64             `json:"directory_inode"`
	Device          uint64             `json:"device"`
	Inode           uint64             `json:"inode"`
	Binding         recoveryfs.Binding `json:"binding"`
}

func encodeRecoveryAnchor(a recoveryAnchor) ([]byte, error) {
	body, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

func decodeRecoveryAnchor(body []byte) (recoveryAnchor, error) {
	var a recoveryAnchor
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&a) != nil || decoder.Decode(new(any)) != io.EOF || a.Version != 1 || !a.Binding.Valid() || a.Name == "" || a.DirectoryDevice == 0 || a.DirectoryDevice != a.Device || a.DirectoryInode == 0 || a.Inode == 0 {
		return a, errors.New("invalid recovery backup anchor")
	}
	canonical, err := encodeRecoveryAnchor(a)
	if err != nil || !bytes.Equal(body, canonical) {
		return a, errors.New("invalid recovery backup anchor")
	}
	return a, nil
}

func readAnchorBody(f *os.File) ([]byte, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(body) == 0 || len(body) > 4096 {
		return nil, errors.New("invalid backup anchor contents")
	}
	return body, nil
}

func openRecoveryDirectory(path string, binding recoveryfs.Binding, device uint64) (*os.File, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS})
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !info.IsDir() || binding.Check(fd, device) != nil {
		f.Close()
		return nil, errors.New("recovery backup directory identity mismatch")
	}
	return f, nil
}

// PrepareRecovery creates a Btrfs-bound fence for a newly prepared recovery.
// An established fence is accepted only if every immutable record matches.
func PrepareRecovery(dir string, binding recoveryfs.Binding, device uint64) error {
	if !binding.Valid() || device == 0 || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return errors.New("invalid recovery backup binding")
	}
	parent, err := openRecoveryDirectory(filepath.Dir(dir), binding, device)
	if err != nil {
		return err
	}
	defer parent.Close()
	before, err := parent.Stat()
	if err != nil || before.Sys().(*syscall.Stat_t).Uid != 0 || before.Sys().(*syscall.Stat_t).Gid != 0 || before.Mode().Perm()&0022 != 0 {
		return errors.New("unsafe recovery backup parent")
	}
	if err := prepare(dir, &recoveryAnchor{Binding: binding, Device: device, DirectoryDevice: device}); err != nil {
		return err
	}
	after, err := os.Lstat(filepath.Dir(dir))
	if err != nil || !os.SameFile(before, after) {
		return errors.New("recovery backup parent replaced")
	}
	return validateRecoveryDirectory(dir, binding, device)
}

func validateRecoveryDirectory(dir string, binding recoveryfs.Binding, device uint64) error {
	if err := validateDirectory(dir); err != nil {
		return err
	}
	f, err := openAnchor(dir, "intent")
	if err != nil {
		return err
	}
	defer f.Close()
	body, err := readAnchorBody(f)
	if err != nil {
		return err
	}
	a, err := decodeRecoveryAnchor(body)
	if err != nil || a.Binding != binding || a.Device != device || a.DirectoryDevice != device {
		return errors.New("recovery backup registration mismatch")
	}
	return nil
}

func writeRecoveryAnchor(f *os.File, name string, directory os.FileInfo, binding recoveryfs.Binding, device uint64) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	d := directory.Sys().(*syscall.Stat_t)
	s := info.Sys().(*syscall.Stat_t)
	// Preparation may predate this boot. The pinned directory has already
	// passed the volume check. Its new file must share its live device, while
	// the registration below stays in the original prepared device domain.
	if d.Dev != s.Dev {
		return errors.New("recovery backup device mismatch")
	}
	a := recoveryAnchor{Version: 1, Name: name, DirectoryDevice: device, DirectoryInode: d.Ino, Device: device, Inode: s.Ino, Binding: binding}
	body, err := encodeRecoveryAnchor(a)
	if err != nil {
		return err
	}
	_, err = f.Write(body)
	return err
}

func validateRecoveryAnchor(dir string, dirInfo, info os.FileInfo, name string, body []byte) (recoveryAnchor, error) {
	a, err := decodeRecoveryAnchor(body)
	if err != nil {
		return a, err
	}
	d := dirInfo.Sys().(*syscall.Stat_t)
	s := info.Sys().(*syscall.Stat_t)
	if a.Name != name || d.Uid != 0 || d.Gid != 0 || s.Uid != 0 || s.Gid != 0 || a.DirectoryInode != d.Ino || a.Inode != s.Ino || d.Dev != s.Dev {
		return a, fmt.Errorf("backup fence identity mismatch %s", name)
	}
	opened, err := openRecoveryDirectory(dir, a.Binding, a.DirectoryDevice)
	if err != nil {
		return a, err
	}
	defer opened.Close()
	actual, err := opened.Stat()
	if err != nil || !os.SameFile(dirInfo, actual) {
		return a, errors.New("recovery backup directory replaced")
	}
	var named unix.Stat_t
	if unix.Fstatat(int(opened.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || named.Dev != uint64(s.Dev) || named.Ino != s.Ino || named.Mode&unix.S_IFMT != unix.S_IFREG {
		return a, errors.New("recovery backup anchor replaced")
	}
	return a, nil
}
