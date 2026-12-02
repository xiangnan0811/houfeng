//go:build linux

package attachments

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ReadComposeLocalBootContinuity reads the controller-published proof, if present.
func ReadComposeLocalBootContinuity() (LocalBootContinuity, error) {
	return readLocalBootContinuity(ComposeLocalBootContinuityPath)
}

func readLocalBootContinuity(path string) (LocalBootContinuity, error) {
	var proof LocalBootContinuity
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return proof, ErrInvalidBlobStoreConfig
	}
	parent, err := unix.Openat2(unix.AT_FDCWD, filepath.Dir(path), &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return proof, err
	}
	defer unix.Close(parent)
	fd, err := unix.Openat2(parent, filepath.Base(path), &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	})
	if errors.Is(err, unix.ENOENT) {
		return proof, nil
	}
	if err != nil {
		return proof, err
	}
	defer unix.Close(fd)
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&0o7777 != 0o444 || before.Uid != 0 || before.Gid != 0 || before.Nlink != 1 || before.Size <= 0 || before.Size > 256 {
		return proof, ErrLocalIdentityChanged
	}
	data, err := localReadFile(fd, 256)
	if err != nil || int64(len(data)) != before.Size || unix.Fstat(fd, &after) != nil || unix.Fstatat(parent, filepath.Base(path), &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameContinuityFile(before, after) || !sameContinuityFile(before, named) {
		return proof, errors.Join(ErrLocalIdentityChanged, err)
	}
	if json.Unmarshal(data, &proof) != nil || !proof.Valid() {
		return LocalBootContinuity{}, ErrLocalIdentityChanged
	}
	canonical, err := json.Marshal(proof)
	if err != nil || !bytes.Equal(append(canonical, '\n'), data) {
		return LocalBootContinuity{}, ErrLocalIdentityChanged
	}
	return proof, nil
}

func sameContinuityFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid && a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func sameLocalNamespaceWithBootContinuity(recorded, physical LocalNamespace, proof LocalBootContinuity) bool {
	if !proof.Valid() || recorded.AdmissionState != "active" || recorded.SourceRecoveryID != nil || physical.SourceRecoveryID != nil ||
		recorded.BootID != proof.PreviousBootID || physical.BootID != proof.CurrentBootID ||
		recorded.MarkerDigest != proof.MarkerSHA256 || physical.MarkerDigest != proof.MarkerSHA256 {
		return false
	}
	physical.BootID = recorded.BootID
	return sameLocalNamespaceIdentity(recorded, physical)
}
