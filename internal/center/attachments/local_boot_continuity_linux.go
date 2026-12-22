//go:build linux

package attachments

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// LiveLocalBootID returns the current kernel boot identifier.
func LiveLocalBootID() (string, error) { return localBootID() }

// ReadManagedLocalBootAdmission reads a canonical root-protected receipt.
func ReadManagedLocalBootAdmission(path string) (ManagedLocalBootAdmission, error) {
	data, err := readManagedLocalBootReceipt(path)
	if err != nil {
		return ManagedLocalBootAdmission{}, err
	}
	return decodeManagedLocalBootAdmission(data)
}

func decodeManagedLocalBootAdmission(data []byte) (ManagedLocalBootAdmission, error) {
	var admission ManagedLocalBootAdmission
	if json.Unmarshal(data, &admission) != nil || !admission.Valid() {
		return ManagedLocalBootAdmission{}, ErrLocalIdentityChanged
	}
	canonical, err := json.Marshal(admission)
	if err != nil || !bytes.Equal(append(canonical, '\n'), data) {
		return ManagedLocalBootAdmission{}, ErrLocalIdentityChanged
	}
	return admission, nil
}

// ReadManagedLocalBootReady reads the canonical root-protected ready receipt.
func ReadManagedLocalBootReady(path string) (ManagedLocalBootReady, error) {
	data, directory, err := readManagedLocalBootReceiptWithDirectory(path)
	if err != nil {
		return ManagedLocalBootReady{}, err
	}
	ready, err := decodeManagedLocalBootReady(data)
	if err != nil || !managedLocalBootReadyDirectoryMatches(ready, directory) {
		return ManagedLocalBootReady{}, errors.Join(ErrLocalIdentityChanged, err)
	}
	return ready, nil
}

func decodeManagedLocalBootReady(data []byte) (ManagedLocalBootReady, error) {
	var ready ManagedLocalBootReady
	if json.Unmarshal(data, &ready) != nil || !ready.Valid() {
		return ManagedLocalBootReady{}, ErrLocalIdentityChanged
	}
	canonical, err := json.Marshal(ready)
	if err != nil || !bytes.Equal(append(canonical, '\n'), data) {
		return ManagedLocalBootReady{}, ErrLocalIdentityChanged
	}
	return ready, nil
}

func managedLocalBootReadyDirectoryMatches(ready ManagedLocalBootReady, directory unix.Stat_t) bool {
	return ready.DirectoryDevice == uint64(directory.Dev) && ready.DirectoryInode == directory.Ino
}

func readManagedLocalBootRuntimeProtected(admissionPath, readyPath, operation, deployment string) (ManagedLocalBootAdmission, error) {
	return readManagedLocalBootRuntimeWithMountPolicy(admissionPath, readyPath, operation, deployment, true)
}

// The policy parameter permits non-mount replay in internal tests; runtime requires read-only.
func readManagedLocalBootRuntimeWithMountPolicy(admissionPath, readyPath, operation, deployment string, requireReadOnly bool) (ManagedLocalBootAdmission, error) {
	if !filepath.IsAbs(readyPath) || filepath.Clean(readyPath) != readyPath || filepath.Base(readyPath) != "ready.json" || filepath.Dir(admissionPath) != filepath.Dir(readyPath) || filepath.Base(admissionPath) != "admission.json" {
		return ManagedLocalBootAdmission{}, ErrLocalIdentityChanged
	}
	parentPath := filepath.Dir(readyPath)
	parent, err := unix.Openat2(unix.AT_FDCWD, parentPath, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return ManagedLocalBootAdmission{}, errors.Join(ErrLocalIdentityChanged, err)
	}
	defer unix.Close(parent)
	var directory, after, named unix.Stat_t
	if unix.Fstat(parent, &directory) != nil || directory.Mode&unix.S_IFMT != unix.S_IFDIR || directory.Mode&0o7777 != 0o755 || directory.Uid != 0 || directory.Gid != 0 {
		return ManagedLocalBootAdmission{}, ErrLocalIdentityChanged
	}
	if requireReadOnly {
		var filesystem unix.Statfs_t
		if unix.Fstatfs(parent, &filesystem) != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
			return ManagedLocalBootAdmission{}, ErrLocalIdentityChanged
		}
	}
	admissionData, admissionErr := readManagedLocalBootReceiptAt(parent, "admission.json")
	var admission ManagedLocalBootAdmission
	if admissionErr == nil {
		admission, admissionErr = decodeManagedLocalBootAdmission(admissionData)
	}
	readyData, readyErr := readManagedLocalBootReceiptAt(parent, "ready.json")
	var ready ManagedLocalBootReady
	if readyErr == nil {
		ready, readyErr = decodeManagedLocalBootReady(readyData)
	}
	boot, bootErr := LiveLocalBootID()
	missingReady := errors.Is(readyErr, unix.ENOENT)
	if admissionErr != nil || bootErr != nil || !validManagedBootBinding(operation, deployment) ||
		!missingReady && (readyErr != nil || ready.OperationID != operation || ready.DeploymentID != deployment || !managedLocalBootReadyDirectoryMatches(ready, directory)) {
		return ManagedLocalBootAdmission{}, errors.Join(ErrLocalIdentityChanged, admissionErr, readyErr, bootErr)
	}
	// A handoff revokes the predecessor even if its ready file survived a crash.
	var handoff unix.Stat_t
	if err := unix.Fstatat(parent, "handoff-"+operation+".json", &handoff, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return ManagedLocalBootAdmission{}, errors.Join(ErrLocalIdentityChanged, err)
	}
	if unix.Fstat(parent, &after) != nil || unix.Fstatat(unix.AT_FDCWD, parentPath, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || directory.Dev != after.Dev || directory.Ino != after.Ino || directory.Mode != after.Mode || directory.Uid != after.Uid || directory.Gid != after.Gid || directory.Dev != named.Dev || directory.Ino != named.Ino || directory.Mode != named.Mode || directory.Uid != named.Uid || directory.Gid != named.Gid {
		return ManagedLocalBootAdmission{}, ErrLocalIdentityChanged
	}
	// A new boot replaces admission before the initializer can refresh ready.
	// Even in this window no receipt is usable until both agree exactly.
	if missingReady || admission.CurrentBootID != boot {
		return ManagedLocalBootAdmission{}, errors.Join(ErrLocalIdentityChanged, errManagedBootPending, readyErr)
	}
	if !ready.Matches(admission, operation, deployment) {
		if admission.OriginalBootID != boot {
			return ManagedLocalBootAdmission{}, errors.Join(ErrLocalIdentityChanged, errManagedBootPending)
		}
		return ManagedLocalBootAdmission{}, ErrLocalIdentityChanged
	}
	return admission, nil
}

func readManagedLocalBootReceipt(path string) ([]byte, error) {
	data, _, err := readManagedLocalBootReceiptWithDirectory(path)
	return data, err
}

func readManagedLocalBootReceiptWithDirectory(path string) ([]byte, unix.Stat_t, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return nil, unix.Stat_t{}, ErrInvalidBlobStoreConfig
	}
	parentPath := filepath.Dir(path)
	parent, err := unix.Openat2(unix.AT_FDCWD, parentPath, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, unix.Stat_t{}, err
	}
	defer unix.Close(parent)
	var directory, directoryAfter, namedDirectory unix.Stat_t
	if unix.Fstat(parent, &directory) != nil || directory.Mode&unix.S_IFMT != unix.S_IFDIR || directory.Mode&0o7777 != 0o755 || directory.Uid != 0 || directory.Gid != 0 {
		return nil, unix.Stat_t{}, ErrLocalIdentityChanged
	}
	data, err := readManagedLocalBootReceiptAt(parent, filepath.Base(path))
	if err != nil || unix.Fstat(parent, &directoryAfter) != nil || unix.Fstatat(unix.AT_FDCWD, parentPath, &namedDirectory, unix.AT_SYMLINK_NOFOLLOW) != nil || directory.Dev != directoryAfter.Dev || directory.Ino != directoryAfter.Ino || directory.Mode != directoryAfter.Mode || directory.Uid != directoryAfter.Uid || directory.Gid != directoryAfter.Gid || directory.Dev != namedDirectory.Dev || directory.Ino != namedDirectory.Ino || directory.Mode != namedDirectory.Mode || directory.Uid != namedDirectory.Uid || directory.Gid != namedDirectory.Gid {
		return nil, unix.Stat_t{}, errors.Join(ErrLocalIdentityChanged, err)
	}
	return data, directory, nil
}

func readManagedLocalBootReceiptAt(parent int, name string) ([]byte, error) {
	fd, err := unix.Openat2(parent, name, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&0o7777 != 0o444 || before.Uid != 0 || before.Gid != 0 || before.Nlink != 1 || before.Size <= 0 || before.Size > 2048 {
		return nil, ErrLocalIdentityChanged
	}
	data, err := localReadFile(fd, 2048)
	if err != nil || int64(len(data)) != before.Size || unix.Fstat(fd, &after) != nil || unix.Fstatat(parent, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameContinuityFile(before, after) || !sameContinuityFile(before, named) {
		return nil, errors.Join(ErrLocalIdentityChanged, err)
	}
	return data, nil
}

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
