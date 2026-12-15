//go:build linux

package recordbackup

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ResumeComposeSourceCiphertext publishes the pending archive recorded in a
// capture receipt. An already published archive must match the same digest.
func ResumeComposeSourceCiphertext(ctx context.Context, pendingPath, archivePath, ciphertextSHA256 string) error {
	if filepath.Dir(pendingPath) != filepath.Dir(archivePath) || pendingPath == archivePath ||
		!filepath.IsAbs(pendingPath) || filepath.Clean(pendingPath) != pendingPath ||
		!strings.HasPrefix(filepath.Base(pendingPath), ".houfeng-bundle-") {
		return errComposeBundle
	}
	dir, err := openComposeSourceArchiveDir(archivePath)
	if err != nil {
		return err
	}
	defer dir.Close()
	return resumeComposeSourceCiphertext(ctx, dir, filepath.Base(pendingPath), filepath.Base(archivePath), ciphertextSHA256)
}

// VerifyComposeSourceCiphertext checks the durable file against a trusted
// capture receipt. Verification of the encrypted manifest uses the age key.
func VerifyComposeSourceCiphertext(ctx context.Context, archivePath, ciphertextSHA256 string) error {
	dir, err := openComposeSourceArchiveDir(archivePath)
	if err != nil {
		return err
	}
	defer dir.Close()
	if _, err := readComposeSourceCiphertext(ctx, int(dir.Fd()), filepath.Base(archivePath), ciphertextSHA256); err != nil {
		return errComposeBundle
	}
	if err := dir.Sync(); err != nil {
		return errComposeBundle
	}
	return nil
}

func openComposeSourceArchiveDir(archivePath string) (*os.File, error) {
	if !filepath.IsAbs(archivePath) || filepath.Clean(archivePath) != archivePath || archivePath == "/" {
		return nil, errComposeBundle
	}
	fd, err := unix.Open(filepath.Dir(archivePath), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errComposeBundle
	}
	return os.NewFile(uintptr(fd), "archive directory"), nil
}

func resumeComposeSourceCiphertext(ctx context.Context, dir *os.File, pending, archive, digest string) error {
	fd := int(dir.Fd())
	archived, err := readComposeSourceCiphertext(ctx, fd, archive, digest)
	if errors.Is(err, os.ErrNotExist) {
		archived, err = readComposeSourceCiphertext(ctx, fd, pending, digest)
		if err != nil || unix.Linkat(fd, pending, fd, archive, 0) != nil || !composeSourceCiphertextAt(fd, archive, archived) {
			return errComposeBundle
		}
	} else if err != nil {
		return errComposeBundle
	}
	if err := dir.Sync(); err != nil {
		return errComposeBundle
	}
	if composeSourceCiphertextAt(fd, pending, archived) {
		if unix.Unlinkat(fd, pending, 0) != nil || dir.Sync() != nil {
			return errComposeBundle
		}
	}
	return nil
}

func readComposeSourceCiphertext(ctx context.Context, dir int, name, digest string) (unix.Stat_t, error) {
	var before, after unix.Stat_t
	if ctx == nil || !composeSourceHash.MatchString(digest) {
		return before, errComposeBundle
	}
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return before, err
	}
	file := os.NewFile(uintptr(fd), "ciphertext")
	defer file.Close()
	if unix.Fstat(fd, &before) != nil || before.Mode != unix.S_IFREG|0600 || before.Uid != uint32(os.Geteuid()) || before.Size == 0 {
		return before, errComposeBundle
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, composeContextReader{ctx, file}); err != nil || composeHex(hash.Sum(nil)) != digest ||
		unix.Fstat(fd, &after) != nil || !sameComposeSourceCiphertext(before, after) || before.Ctim != after.Ctim ||
		!composeSourceCiphertextAt(dir, name, after) {
		return before, errComposeBundle
	}
	return after, nil
}

func composeSourceCiphertextAt(dir int, name string, expected unix.Stat_t) bool {
	var observed unix.Stat_t
	return unix.Fstatat(dir, name, &observed, unix.AT_SYMLINK_NOFOLLOW) == nil && sameComposeSourceCiphertext(observed, expected)
}

func sameComposeSourceCiphertext(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Uid == b.Uid && a.Size == b.Size && a.Mtim == b.Mtim
}
