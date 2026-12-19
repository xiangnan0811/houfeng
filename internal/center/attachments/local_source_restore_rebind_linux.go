//go:build linux

package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"reflect"
	"sort"

	"golang.org/x/sys/unix"
)

// RebindCopiedLocalNamespaceWithPending performs the source recovery handoff
// while the caller holds the external source fence and the APP inventory lock.
// The immutable request IDs are durable before this call. The existing marker
// derivation uses those IDs and the durable provision-lock nonce, so the exact
// successor can be reconstructed after an interrupted marker publication.
// Neither an unobserved pending name nor a copied name constitutes a cleanup
// receipt. Only the marker and an exact interrupted marker temporary are changed.
func RebindCopiedLocalNamespaceWithPending(ctx context.Context, previous LocalNamespace, incarnation, request string, anchors []LocalAnchor, objects, optional []ObjectVersion, pending []LocalPendingObject) (LocalNamespace, LocalCopiedInventory, error) {
	return RebindSourcePreparedLocalNamespaceWithPending(ctx, previous, LocalSourcePreparedRoot{}, incarnation, request, anchors, objects, optional, pending)
}

// RebindSourcePreparedLocalNamespaceWithPending checks the prepared root on
// every descriptor before the protected handoff reads or changes its contents.
func RebindSourcePreparedLocalNamespaceWithPending(ctx context.Context, previous LocalNamespace, prepared LocalSourcePreparedRoot, incarnation, request string, anchors []LocalAnchor, objects, optional []ObjectVersion, pending []LocalPendingObject) (LocalNamespace, LocalCopiedInventory, error) {
	var empty LocalNamespace
	var inventory LocalCopiedInventory
	if ctx == nil || previous.SourceRecoveryID != nil || previous.AdmissionState != "active" ||
		!validLocalUUID(incarnation) || !validLocalUUID(request) || incarnation == previous.IncarnationID ||
		incarnation == previous.NamespaceID || request == incarnation || request == previous.NamespaceID || request == previous.RequestID {
		return empty, inventory, ErrLocalIdentityChanged
	}

	// Clean only the exact request-bound marker temporary, including an
	// interrupted prefix, under the provision lock. A foreign name is retained.
	measured, successor, err := inspectSourceRestoreMarker(ctx, previous, prepared, incarnation, request)
	if err != nil {
		return empty, inventory, err
	}
	if successor {
		return inspectSourceRestoreSuccessor(ctx, previous, measured, prepared, anchors, objects, optional, pending)
	}
	before, err := InspectSourcePreparedLocalNamespaceWithPending(ctx, previous, prepared, anchors, objects, optional, pending)
	if err != nil {
		return empty, inventory, err
	}
	measured, err = rebindCopiedLocalNamespace(ctx, previous, prepared, incarnation, request)
	if err != nil {
		return empty, inventory, err
	}
	measured, inventory, err = inspectSourceRestoreSuccessor(ctx, previous, measured, prepared, anchors, objects, optional, pending)
	if err != nil {
		return empty, LocalCopiedInventory{}, err
	}
	for i := range before.Anchors {
		before.Anchors[i].IncarnationID = incarnation
	}
	sortSourceRestoreInventory(&before)
	sortSourceRestoreInventory(&inventory)
	if !reflect.DeepEqual(before, inventory) {
		return empty, LocalCopiedInventory{}, ErrLocalIdentityChanged
	}
	return measured, inventory, nil
}

func inspectSourceRestoreMarker(ctx context.Context, previous LocalNamespace, prepared LocalSourcePreparedRoot, incarnation, request string) (LocalNamespace, bool, error) {
	var measured LocalNamespace
	files := emptyLocalDescriptors()
	defer files.close()
	var err error
	files.root, err = openLocalRoot(previous.RootPath, false, previous.OwnerUID, previous.OwnerGID)
	if err != nil {
		return measured, false, err
	}
	if err := checkLocalSourcePreparedRoot(files.root, prepared); err != nil {
		return measured, false, err
	}
	if prepared != (LocalSourcePreparedRoot{}) {
		var root unix.Stat_t
		if unix.Fstat(files.root, &root) != nil || !sourceCopiedRootSeparated(previous, root, prepared, nil) {
			return measured, false, ErrLocalIdentityChanged
		}
	}
	files.provision, err = openLocalProvisionLock(ctx, files.root, true, false, previous.OwnerUID, previous.OwnerGID)
	if err != nil {
		return measured, false, err
	}
	lock, err := localStat(files.provision, unix.S_IFREG, previous.OwnerUID, previous.OwnerGID, 0600)
	if err != nil || lock.Nlink != 1 {
		return measured, false, ErrLocalIdentityChanged
	}
	nonce, err := localReadFile(files.provision, 36)
	if err != nil || !validLocalUUID(string(nonce)) {
		return measured, false, ErrLocalIdentityChanged
	}
	marker, _, body, err := readLocalMarker(files.root, previous.OwnerUID, previous.OwnerGID)
	if err != nil || marker.ProvisionLockNonce != string(nonce) {
		return measured, false, ErrLocalIdentityChanged
	}
	target := localMarkerForRequest(LocalProvisionRequest{NamespaceID: previous.NamespaceID, IncarnationID: incarnation, RequestID: request}, lock, nonce)
	targetBody, err := json.Marshal(target)
	if err != nil {
		return measured, false, err
	}
	oldDigest := sha256.Sum256(body)
	old := marker.NamespaceID == previous.NamespaceID && marker.IncarnationID == previous.IncarnationID && marker.RequestID == previous.RequestID && marker.Nonce == previous.MarkerNonce && hexDigest(oldDigest) == previous.MarkerDigest
	successor := bytes.Equal(body, targetBody)
	if !old && !successor {
		return measured, false, ErrLocalIdentityChanged
	}
	if err = cleanupLocalMarkerTemp(files.root, localMarkerTempPrefix+request, targetBody, previous.OwnerUID, previous.OwnerGID); err != nil {
		return measured, false, err
	}
	if !successor {
		return measured, false, nil
	}
	// A rename may have completed just before interruption; persist it before
	// measuring the successor, even when the original fsync reply was lost.
	if err = unix.Fsync(files.root); err != nil {
		return measured, false, err
	}
	files.digest, err = openLocalAt(files.root, "sha256", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return measured, false, err
	}
	files.locks, err = openLocalAt(files.root, ".locks", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return measured, false, err
	}
	measured, err = inspectLocalNamespace(previous.RootPath, files, previous.OwnerUID, previous.OwnerGID)
	return measured, true, err
}

func inspectSourceRestoreSuccessor(ctx context.Context, previous, successor LocalNamespace, prepared LocalSourcePreparedRoot, anchors []LocalAnchor, objects, optional []ObjectVersion, pending []LocalPendingObject) (LocalNamespace, LocalCopiedInventory, error) {
	var empty LocalNamespace
	// The inspector checks marker and all actual content while requiring a root
	// physically distinct from the original source. Original lock nonces remain
	// the authority; their inode/device are measured anew in the target tree.
	check := successor
	check.AdmissionState = "active"
	check.Device, check.RootInode = previous.Device, previous.RootInode
	mapped := make([]LocalAnchor, len(anchors))
	copy(mapped, anchors)
	for i := range mapped {
		mapped[i].IncarnationID = successor.IncarnationID
	}
	inventory, err := InspectSourcePreparedLocalNamespaceWithPending(ctx, check, prepared, mapped, objects, optional, pending)
	if err != nil {
		return empty, LocalCopiedInventory{}, err
	}
	sortSourceRestoreInventory(&inventory)
	return successor, inventory, nil
}

func sortSourceRestoreInventory(inventory *LocalCopiedInventory) {
	sort.Slice(inventory.Anchors, func(i, j int) bool { return inventory.Anchors[i].Key < inventory.Anchors[j].Key })
	sort.Slice(inventory.Final, func(i, j int) bool { return inventory.Final[i].Key < inventory.Final[j].Key })
	sort.Slice(inventory.Pending, func(i, j int) bool {
		if inventory.Pending[i].ObligationID != inventory.Pending[j].ObligationID {
			return inventory.Pending[i].ObligationID < inventory.Pending[j].ObligationID
		}
		return inventory.Pending[i].Temporary && !inventory.Pending[j].Temporary
	})
}
