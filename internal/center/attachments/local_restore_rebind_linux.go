//go:build linux

package attachments

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"golang.org/x/sys/unix"
)

// RebindCopiedLocalNamespace replaces the marker of an already verified,
// isolated copy. A failed caller must discard the target; this operation does
// not provide a retry or an admission capability.
func RebindCopiedLocalNamespace(ctx context.Context, recorded LocalNamespace, incarnation, request string) (LocalNamespace, error) {
	return rebindCopiedLocalNamespace(ctx, recorded, LocalSourcePreparedRoot{}, incarnation, request)
}

func rebindCopiedLocalNamespace(ctx context.Context, recorded LocalNamespace, prepared LocalSourcePreparedRoot, incarnation, request string) (LocalNamespace, error) {
	var result LocalNamespace
	if ctx == nil || !validLocalUUID(incarnation) || !validLocalUUID(request) || incarnation == recorded.IncarnationID || incarnation == recorded.NamespaceID || request == incarnation || request == recorded.NamespaceID || request == recorded.RequestID {
		return result, ErrLocalIdentityChanged
	}
	files := emptyLocalDescriptors()
	defer files.close()
	var err error
	files.root, err = openLocalRoot(recorded.RootPath, false, recorded.OwnerUID, recorded.OwnerGID)
	if err != nil {
		return result, err
	}
	if err := checkLocalSourcePreparedRoot(files.root, prepared); err != nil {
		return result, err
	}
	if prepared != (LocalSourcePreparedRoot{}) {
		var root unix.Stat_t
		if unix.Fstat(files.root, &root) != nil || !sourceCopiedRootSeparated(recorded, root, prepared, nil) {
			return result, ErrLocalIdentityChanged
		}
	}
	files.provision, err = openLocalProvisionLock(ctx, files.root, true, false, recorded.OwnerUID, recorded.OwnerGID)
	if err != nil {
		return result, err
	}
	old, _, data, err := readLocalMarker(files.root, recorded.OwnerUID, recorded.OwnerGID)
	if err != nil || old.NamespaceID != recorded.NamespaceID || old.IncarnationID != recorded.IncarnationID || old.RequestID != recorded.RequestID || old.Nonce != recorded.MarkerNonce {
		return result, ErrLocalIdentityChanged
	}
	if hash := sha256.Sum256(data); hexDigest(hash) != recorded.MarkerDigest {
		return result, ErrLocalIdentityChanged
	}
	lock, err := localStat(files.provision, unix.S_IFREG, recorded.OwnerUID, recorded.OwnerGID, 0600)
	if err != nil {
		return result, err
	}
	nonce, err := localReadFile(files.provision, 36)
	if err != nil || string(nonce) != old.ProvisionLockNonce {
		return result, ErrLocalIdentityChanged
	}
	marker := localMarkerForRequest(LocalProvisionRequest{NamespaceID: recorded.NamespaceID, IncarnationID: incarnation, RequestID: request}, lock, nonce)
	body, err := json.Marshal(marker)
	if err != nil {
		return result, err
	}
	name := localMarkerTempPrefix + request
	fd, err := openLocalAt(files.root, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0600)
	if err != nil {
		return result, err
	}
	if err = unix.Fchown(fd, int(recorded.OwnerUID), int(recorded.OwnerGID)); err == nil {
		err = localWriteFile(fd, body)
	}
	closeErr := unix.Close(fd)
	if err = errors.Join(err, closeErr); err != nil {
		return result, err
	}
	if err = unix.Renameat(files.root, name, files.root, localMarkerName); err != nil {
		return result, err
	}
	if err = unix.Fsync(files.root); err != nil {
		return result, err
	}
	files.digest, err = openLocalAt(files.root, "sha256", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return result, err
	}
	files.locks, err = openLocalAt(files.root, ".locks", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return result, err
	}
	return inspectLocalNamespace(recorded.RootPath, files, recorded.OwnerUID, recorded.OwnerGID)
}
