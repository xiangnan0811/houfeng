//go:build linux

package attachments

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/unix"
)

// InspectCopiedLocalNamespace verifies the physical inventory of a copied,
// offline namespace against the independently restored database inventory.
// It never changes the copy or admits it for normal use. The coordinator must
// keep the source and target writers stopped while consuming the result.
func InspectCopiedLocalNamespace(ctx context.Context, recorded LocalNamespace, anchors []LocalAnchor, objects []ObjectVersion) ([]LocalAnchor, error) {
	return inspectRestoreLocalNamespace(ctx, recorded, anchors, objects, true)
}

// InspectRestoredLocalNamespace checks the complete inventory against the
// admitted target identity without modifying or creating filesystem state.
func InspectRestoredLocalNamespace(ctx context.Context, recorded LocalNamespace, anchors []LocalAnchor, objects []ObjectVersion) error {
	_, err := inspectRestoreLocalNamespace(ctx, recorded, anchors, objects, false)
	return err
}

func inspectRestoreLocalNamespace(ctx context.Context, recorded LocalNamespace, anchors []LocalAnchor, objects []ObjectVersion, sourceCopy bool) ([]LocalAnchor, error) {
	if ctx == nil || recorded.SourceRecoveryID != nil || recorded.AdmissionState != "active" || recorded.RootPath == "" {
		return nil, ErrLocalIdentityChanged
	}
	files := emptyLocalDescriptors()
	defer files.close()
	var err error
	files.root, err = openLocalRoot(recorded.RootPath, false, recorded.OwnerUID, recorded.OwnerGID)
	if err != nil {
		return nil, err
	}
	files.provision, err = openLocalProvisionLock(ctx, files.root, sourceCopy, false, recorded.OwnerUID, recorded.OwnerGID)
	if err != nil {
		return nil, err
	}
	for _, entry := range []struct {
		name string
		fd   *int
	}{{"sha256", &files.digest}, {".locks", &files.locks}} {
		*entry.fd, err = openLocalAt(files.root, entry.name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return nil, err
		}
	}
	if err := localValidateUnboundEntries(files.root, true, true); err != nil {
		return nil, err
	}
	root, err := localStat(files.root, unix.S_IFDIR, recorded.OwnerUID, recorded.OwnerGID, 0700)
	if err != nil {
		return nil, err
	}
	if sourceCopy && root.Dev == recorded.Device && root.Ino == recorded.RootInode {
		return nil, fmt.Errorf("%w: copied namespace root retains source identity", ErrLocalIdentityChanged)
	}
	for _, fd := range []int{files.digest, files.locks} {
		st, err := localStat(fd, unix.S_IFDIR, recorded.OwnerUID, recorded.OwnerGID, 0700)
		if err != nil || st.Dev != root.Dev {
			return nil, ErrLocalIdentityChanged
		}
	}
	marker, markerStat, body, err := readLocalMarker(files.root, recorded.OwnerUID, recorded.OwnerGID)
	if err != nil {
		return nil, err
	}
	markerDigest := sha256.Sum256(body)
	lockStat, err := localStat(files.provision, unix.S_IFREG, recorded.OwnerUID, recorded.OwnerGID, 0600)
	if err != nil || lockStat.Dev != root.Dev || lockStat.Nlink != 1 || markerStat.Dev != root.Dev ||
		marker.NamespaceID != recorded.NamespaceID || marker.IncarnationID != recorded.IncarnationID ||
		marker.RequestID != recorded.RequestID || marker.Nonce != recorded.MarkerNonce || hexDigest(markerDigest) != recorded.MarkerDigest {
		return nil, ErrLocalIdentityChanged
	}
	lockNonce, err := localReadFile(files.provision, 36)
	if err != nil || !validLocalUUID(string(lockNonce)) || string(lockNonce) != marker.ProvisionLockNonce {
		return nil, ErrLocalIdentityChanged
	}
	if !sourceCopy {
		physical, err := inspectLocalNamespace(recorded.RootPath, files, recorded.OwnerUID, recorded.OwnerGID)
		if err != nil || !sameLocalNamespaceIdentity(recorded, physical) {
			return nil, ErrLocalIdentityChanged
		}
	}

	byName := make(map[string]LocalAnchor, len(anchors))
	for _, anchor := range anchors {
		if anchor.NamespaceID != recorded.NamespaceID || anchor.IncarnationID != recorded.IncarnationID || !validLocalKey(anchor.Key) || !validLocalUUID(anchor.Nonce) {
			return nil, ErrLocalIdentityChanged
		}
		name := strings.TrimPrefix(anchor.Key, "sha256/") + ".lock"
		if _, exists := byName[name]; exists {
			return nil, ErrLocalIdentityChanged
		}
		byName[name] = anchor
	}
	names, err := localDirectoryNames(files.locks)
	if err != nil || len(names) != len(byName) {
		return nil, fmt.Errorf("%w: copied lock inventory differs", ErrLocalIdentityChanged)
	}
	copied := make([]LocalAnchor, 0, len(names))
	for _, name := range names {
		anchor, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("%w: unknown copied lock", ErrLocalIdentityChanged)
		}
		fd, err := openLocalAt(files.locks, name, unix.O_RDONLY, 0)
		if err != nil {
			return nil, err
		}
		st, statErr := localStat(fd, unix.S_IFREG, recorded.OwnerUID, recorded.OwnerGID, 0600)
		nonce, readErr := localReadFile(fd, 36)
		closeErr := unix.Close(fd)
		if statErr != nil || readErr != nil || closeErr != nil || st.Dev != root.Dev || st.Nlink != 1 || string(nonce) != anchor.Nonce {
			return nil, ErrLocalIdentityChanged
		}
		if !sourceCopy && (anchor.Device != st.Dev || anchor.Inode != st.Ino) {
			return nil, ErrLocalIdentityChanged
		}
		anchor.Device, anchor.Inode = st.Dev, st.Ino
		copied = append(copied, anchor)
	}

	versions := make(map[string]ObjectVersion, len(objects))
	for _, object := range objects {
		if err := validateLocalBlobVersion(object); err != nil || object.Key != "sha256/"+hexDigest(object.SHA256) {
			return nil, ErrLocalIdentityChanged
		}
		if _, exists := versions[object.Key[7:]]; exists {
			return nil, ErrLocalIdentityChanged
		}
		if _, exists := byName[object.Key[7:]+".lock"]; !exists {
			return nil, ErrLocalIdentityChanged
		}
		versions[object.Key[7:]] = object
	}
	names, err = localDirectoryNames(files.digest)
	if err != nil || len(names) != len(versions) {
		return nil, fmt.Errorf("%w: copied object inventory differs or contains temporary files", ErrLocalIdentityChanged)
	}
	inspector := LocalBlobStore{namespace: LocalNamespace{OwnerUID: recorded.OwnerUID, OwnerGID: recorded.OwnerGID, Device: root.Dev}, files: files}
	for _, name := range names {
		object, ok := versions[name]
		if !ok {
			return nil, fmt.Errorf("%w: unknown copied object or temporary file", ErrLocalIdentityChanged)
		}
		file, _, err := inspector.openVerified(ctx, object, true)
		if err != nil {
			return nil, errors.Join(ErrLocalIdentityChanged, err)
		}
		var st unix.Stat_t
		statErr := unix.Fstat(int(file.Fd()), &st)
		closeErr := file.Close()
		if statErr != nil || closeErr != nil || st.Nlink != 1 {
			return nil, ErrLocalIdentityChanged
		}
	}
	return copied, nil
}
