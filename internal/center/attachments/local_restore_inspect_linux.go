//go:build linux

package attachments

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"houfeng/internal/center/recoveryfs"

	"golang.org/x/sys/unix"
)

// LocalPendingObject identifies an incomplete, dispatched write. It is not a
// claim that either name exists in the copied namespace.
type LocalPendingObject struct {
	ObligationID string
	Object       ObjectVersion
}

// LocalCopiedPending is an actual physical observation of a pending name.
type LocalCopiedPending struct {
	ObligationID string
	Temporary    bool
	Hardlinked   bool
	SizeBytes    int64
	SHA256       [32]byte
	Device       uint64
	Inode        uint64
}

// LocalCopiedFinal records a verified final name, never an absence or cleanup
// receipt. Device and inode are local to the inspected filesystem.
type LocalCopiedFinal struct {
	Key       string
	Version   string
	SizeBytes int64
	SHA256    [32]byte
	Device    uint64
	Inode     uint64
}

type LocalCopiedInventory struct {
	Anchors []LocalAnchor
	Pending []LocalCopiedPending
	Final   []LocalCopiedFinal
}

// LocalSourcePreparedRoot identifies the protected target before W2 advances.
// The zero value preserves the strict legacy device comparison.
type LocalSourcePreparedRoot struct {
	Device    uint64
	RootInode uint64
	Btrfs     recoveryfs.Binding
}

func checkLocalSourcePreparedRoot(fd int, prepared LocalSourcePreparedRoot) error {
	if prepared == (LocalSourcePreparedRoot{}) {
		return nil
	}
	var stat unix.Stat_t
	if prepared.Device == 0 || prepared.RootInode == 0 || unix.Fstat(fd, &stat) != nil || stat.Ino != prepared.RootInode {
		return ErrLocalIdentityChanged
	}
	if err := prepared.Btrfs.Check(fd, prepared.Device); err != nil {
		return errors.Join(ErrLocalIdentityChanged, err)
	}
	return nil
}

// The live device is meaningful in the legacy domain only. Once the prepared
// root has been authenticated, its recorded identity is the comparison domain.
func sourceCopiedRootSeparated(previous LocalNamespace, live unix.Stat_t, prepared LocalSourcePreparedRoot, successor *LocalNamespace) bool {
	device, inode := live.Dev, live.Ino
	if prepared != (LocalSourcePreparedRoot{}) {
		device, inode = prepared.Device, prepared.RootInode
	} else if successor != nil {
		device, inode = successor.Device, successor.RootInode
	}
	return device != previous.Device || inode != previous.RootInode
}

// InspectCopiedLocalNamespaceWithPending observes only names backed by an
// incomplete dispatched write. Missing names remain unobserved, not absent
// receipts; temporary bytes can be incomplete.
func InspectCopiedLocalNamespaceWithPending(ctx context.Context, recorded LocalNamespace, anchors []LocalAnchor, objects []ObjectVersion, pending []LocalPendingObject) (LocalCopiedInventory, error) {
	var result LocalCopiedInventory
	anchors, err := inspectCopiedLocalNamespace(ctx, recorded, anchors, objects, nil, pending, true, false, &result, nil, LocalSourcePreparedRoot{})
	result.Anchors = anchors
	return result, err
}

// InspectSourceCopiedLocalNamespaceWithPending additionally permits an exact
// final whose nonterminal, already-bound GC may have unlinked it before the
// fence. An omitted optional final is only an observation of the copied tree.
func InspectSourceCopiedLocalNamespaceWithPending(ctx context.Context, recorded LocalNamespace, anchors []LocalAnchor, objects, optional []ObjectVersion, pending []LocalPendingObject) (LocalCopiedInventory, error) {
	var result LocalCopiedInventory
	anchors, err := inspectCopiedLocalNamespace(ctx, recorded, anchors, objects, optional, pending, true, true, &result, nil, LocalSourcePreparedRoot{})
	result.Anchors = anchors
	return result, err
}

// InspectSourcePreparedLocalNamespaceWithPending checks the prepared target
// descriptor before inspecting a protected copied namespace.
func InspectSourcePreparedLocalNamespaceWithPending(ctx context.Context, previous LocalNamespace, prepared LocalSourcePreparedRoot, anchors []LocalAnchor, objects, optional []ObjectVersion, pending []LocalPendingObject) (LocalCopiedInventory, error) {
	var result LocalCopiedInventory
	var err error
	result.Anchors, err = inspectCopiedLocalNamespace(ctx, previous, anchors, objects, optional, pending, true, true, &result, nil, prepared)
	return result, err
}

// InspectSourceRecoveryLocalNamespaceWithPending remeasures a committed target
// under the recovery fence and returns its immutable registered device domain.
func InspectSourceRecoveryLocalNamespaceWithPending(ctx context.Context, previous, successor LocalNamespace, prepared LocalSourcePreparedRoot, anchors []LocalAnchor, objects, optional []ObjectVersion, pending []LocalPendingObject) (LocalCopiedInventory, error) {
	var result LocalCopiedInventory
	if successor.SourceRecoveryID == nil || *successor.SourceRecoveryID == "" || (successor.AdmissionState != "closed" && successor.AdmissionState != "active") {
		return result, ErrLocalIdentityChanged
	}
	check := successor
	check.SourceRecoveryID = nil
	check.AdmissionState = "active"
	check.Device, check.RootInode = previous.Device, previous.RootInode
	var err error
	result.Anchors, err = inspectCopiedLocalNamespace(ctx, check, anchors, objects, optional, pending, true, true, &result, &successor, prepared)
	if err != nil {
		return LocalCopiedInventory{}, err
	}
	for i := range result.Anchors {
		result.Anchors[i].Device = successor.Device
	}
	for i := range result.Pending {
		result.Pending[i].Device = successor.Device
	}
	for i := range result.Final {
		result.Final[i].Device = successor.Device
	}
	sortSourceRestoreInventory(&result)
	return result, nil
}

// InspectCopiedLocalNamespace verifies the physical inventory of a copied,
// offline namespace against the independently restored database inventory.
// It never changes the copy or admits it for normal use. The coordinator must
// keep the source and target writers stopped while consuming the result.
func InspectCopiedLocalNamespace(ctx context.Context, recorded LocalNamespace, anchors []LocalAnchor, objects []ObjectVersion) ([]LocalAnchor, error) {
	return inspectCopiedLocalNamespace(ctx, recorded, anchors, objects, nil, nil, true, false, nil, nil, LocalSourcePreparedRoot{})
}

// InspectRestoredLocalNamespace checks the complete inventory against the
// admitted target identity without modifying or creating filesystem state.
func InspectRestoredLocalNamespace(ctx context.Context, recorded LocalNamespace, anchors []LocalAnchor, objects []ObjectVersion) error {
	_, err := inspectCopiedLocalNamespace(ctx, recorded, anchors, objects, nil, nil, false, false, nil, nil, LocalSourcePreparedRoot{})
	return err
}

func inspectCopiedLocalNamespace(ctx context.Context, recorded LocalNamespace, anchors []LocalAnchor, objects, optional []ObjectVersion, pending []LocalPendingObject, sourceCopy, sourceInventory bool, observed *LocalCopiedInventory, successor *LocalNamespace, prepared LocalSourcePreparedRoot) ([]LocalAnchor, error) {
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
	if err := checkLocalSourcePreparedRoot(files.root, prepared); err != nil {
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
	if sourceCopy && !sourceCopiedRootSeparated(recorded, root, prepared, successor) {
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
	if !sourceCopy || successor != nil {
		physical, err := inspectLocalNamespace(recorded.RootPath, files, recorded.OwnerUID, recorded.OwnerGID)
		if err != nil {
			return nil, ErrLocalIdentityChanged
		}
		if successor != nil {
			if !sameSourceRecoveryLocalPhysical(*successor, physical, files.root) {
				return nil, ErrLocalIdentityChanged
			}
		} else if !sameLocalNamespaceIdentity(recorded, physical) {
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

	versions := make(map[string]ObjectVersion, len(objects)+len(optional))
	required := make(map[string]bool, len(objects))
	for _, group := range []struct {
		objects  []ObjectVersion
		required bool
	}{{objects, true}, {optional, false}} {
		for _, object := range group.objects {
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
			if group.required {
				required[object.Key[7:]] = true
			}
		}
	}
	pendingByID := make(map[string]LocalPendingObject, len(pending))
	for _, p := range pending {
		if p.Object.VersionID != "local-v2-"+p.ObligationID || validateLocalBlobVersion(p.Object) != nil || p.Object.Key != "sha256/"+hexDigest(p.Object.SHA256) {
			return nil, ErrLocalIdentityChanged
		}
		if _, exists := pendingByID[p.ObligationID]; exists {
			return nil, ErrLocalIdentityChanged
		}
		if _, exists := byName[p.Object.Key[7:]+".lock"]; !exists {
			return nil, ErrLocalIdentityChanged
		}
		pendingByID[p.ObligationID] = p
	}
	names, err = localDirectoryNames(files.digest)
	if err != nil {
		return nil, err
	}
	type linkedName struct{ name, id string }
	links := make(map[uint64][]linkedName)
	inspector := LocalBlobStore{namespace: LocalNamespace{OwnerUID: recorded.OwnerUID, OwnerGID: recorded.OwnerGID, Device: root.Dev}, liveDevice: root.Dev, files: files}
	for _, name := range names {
		object, known := versions[name]
		if known {
			file, _, err := inspector.openVerified(ctx, object, true)
			if err != nil {
				return nil, errors.Join(ErrLocalIdentityChanged, err)
			}
			var st unix.Stat_t
			statErr := unix.Fstat(int(file.Fd()), &st)
			closeErr := file.Close()
			if statErr != nil || closeErr != nil || (st.Nlink != 1 && st.Nlink != 2) {
				return nil, ErrLocalIdentityChanged
			}
			if sourceInventory {
				observed.Final = append(observed.Final, LocalCopiedFinal{Key: object.Key, Version: object.VersionID, SizeBytes: object.SizeBytes, SHA256: object.SHA256, Device: st.Dev, Inode: st.Ino})
				id := strings.TrimPrefix(object.VersionID, "local-v2-")
				if p, ok := pendingByID[id]; ok && p.Object == object {
					observed.Pending = append(observed.Pending, LocalCopiedPending{ObligationID: id, Temporary: false, Hardlinked: st.Nlink == 2, SizeBytes: object.SizeBytes, SHA256: object.SHA256, Device: st.Dev, Inode: st.Ino})
				}
			}
			if st.Nlink == 2 {
				id := strings.TrimPrefix(object.VersionID, "local-v2-")
				p, ok := pendingByID[id]
				if !ok || p.Object != object {
					return nil, ErrLocalIdentityChanged
				}
				links[st.Ino] = append(links[st.Ino], linkedName{name, id})
			}
			delete(versions, name)
			delete(required, name)
			continue
		}
		fd, err := openLocalAt(files.digest, name, unix.O_RDONLY, 0)
		if err != nil {
			return nil, err
		}
		file := os.NewFile(uintptr(fd), "local-pending")
		st, statErr := localStat(fd, unix.S_IFREG, recorded.OwnerUID, recorded.OwnerGID, 0600)
		var attr [128]byte
		count, attrErr := unix.Fgetxattr(fd, localMaterializationAttribute, attr[:])
		if attrErr != nil {
			file.Close()
			return nil, ErrLocalIdentityChanged
		}
		id := strings.TrimPrefix(string(attr[:count]), "local-v2-")
		p, ok := pendingByID[id]
		temporary := name == ".blob-tmp-"+id
		valid := statErr == nil && ok && string(attr[:count]) == "local-v2-"+id && st.Dev == root.Dev && (st.Nlink == 1 || st.Nlink == 2) && (temporary || name == strings.TrimPrefix(p.Object.Key, "sha256/"))
		var digest [32]byte
		if valid {
			h := sha256.New()
			_, err = io.Copy(h, &blobContextReader{ctx: ctx, reader: file})
			copy(digest[:], h.Sum(nil))
			valid = err == nil && (temporary || (st.Size == p.Object.SizeBytes && digest == p.Object.SHA256))
		}
		if file.Close() != nil || !valid {
			return nil, ErrLocalIdentityChanged
		}
		if st.Nlink == 2 {
			links[st.Ino] = append(links[st.Ino], linkedName{name, id})
		}
		observed.Pending = append(observed.Pending, LocalCopiedPending{ObligationID: id, Temporary: temporary, Hardlinked: st.Nlink == 2, SizeBytes: st.Size, SHA256: digest, Device: st.Dev, Inode: st.Ino})
		if sourceInventory && !temporary {
			observed.Final = append(observed.Final, LocalCopiedFinal{Key: p.Object.Key, Version: p.Object.VersionID, SizeBytes: st.Size, SHA256: digest, Device: st.Dev, Inode: st.Ino})
		}
	}
	for _, pair := range links {
		if len(pair) != 2 || pair[0].id != pair[1].id {
			return nil, ErrLocalIdentityChanged
		}
		p := pendingByID[pair[0].id]
		temp, final := ".blob-tmp-"+pair[0].id, strings.TrimPrefix(p.Object.Key, "sha256/")
		if !((pair[0].name == temp && pair[1].name == final) || (pair[1].name == temp && pair[0].name == final)) {
			return nil, ErrLocalIdentityChanged
		}
	}
	if len(required) != 0 {
		return nil, fmt.Errorf("%w: copied object inventory differs", ErrLocalIdentityChanged)
	}
	return copied, nil
}
