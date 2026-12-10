//go:build linux

package deploy

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

type ordinaryReadyPredecessor struct {
	link   ordinaryIntentLink
	intent ordinaryUpgradeIntent
}

// Read a linked predecessor using the immutable digest after disposition has
// advanced to ACTIVE; no live READY selection is assumed at that point.
func ordinaryLinkedPredecessor(intent ordinaryUpgradeIntent) (*ordinaryUpgradeIntent, error) {
	if intent.Previous == nil {
		return nil, nil
	}
	dirs, err := ordinaryOpenOperationDirectories(intent.Request.WorkingDirectory, intent.Previous.OperationID, false)
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	defer dirs.Close()
	body, present, err := ordinaryReadOperationFile(dirs.dirs[len(dirs.dirs)-1].fd, "intent.json")
	var prior ordinaryUpgradeIntent
	if err != nil || !present || ordinaryDigestHex(body) != intent.Previous.IntentSHA256 || fenceDecode(body, &prior) != nil || ordinaryValidateIntent(prior) != nil || prior.Request.OperationID != intent.Previous.OperationID || prior.Request.WorkingDirectory != intent.Request.WorkingDirectory || prior.Request.Project != intent.Request.Project || !composeLaunchDirectoriesUnchanged(dirs.dirs) {
		return nil, errOrdinaryUpgrade
	}
	return &prior, nil
}

func ordinaryLinkedManagedPredecessor(intent ordinaryUpgradeIntent) (*ordinaryUpgradeIntent, error) {
	prior, err := ordinaryLinkedPredecessor(intent)
	if err != nil || prior == nil || prior.ManagedBoot == nil {
		return nil, err
	}
	return prior, nil
}

// Called with the controller lock and the exclusive ordinary guard. The
// disposition is the authority for selecting the previous immutable operation.
func ordinaryLoadReadyPredecessor(request ordinaryUpgradeRequest, state ordinaryDisposition) (ordinaryReadyPredecessor, error) {
	var prior ordinaryReadyPredecessor
	if state.State != "COMMITTED_READY_FOR_RESTART" || state.OperationID == request.OperationID {
		return prior, errOrdinaryUpgrade
	}
	dirs, err := ordinaryOpenOperationDirectories(request.WorkingDirectory, state.OperationID, false)
	if err != nil {
		return prior, err
	}
	defer dirs.Close()
	dir := dirs.dirs[len(dirs.dirs)-1].fd
	body, exists, err := ordinaryReadOperationFile(dir, "intent.json")
	if err != nil || !exists || fenceDecode(body, &prior.intent) != nil {
		return ordinaryReadyPredecessor{}, errOrdinaryUpgrade
	}
	old := prior.intent.Request
	if old.OperationID != state.OperationID || old.WorkingDirectory != request.WorkingDirectory || old.Project != request.Project ||
		old.DatabaseContainerID != request.DatabaseContainerID || old.TargetImageID == request.TargetImageID {
		return ordinaryReadyPredecessor{}, errOrdinaryUpgrade
	}
	if _, present, err := ordinaryReadReady(dir, prior.intent, state.IntentSHA256); err != nil || !present || !composeLaunchDirectoriesUnchanged(dirs.dirs) {
		return ordinaryReadyPredecessor{}, errOrdinaryUpgrade
	}
	if prior.intent.Request.RecoverLocalBoot {
		link := prior.intent.Previous
		if link == nil {
			return ordinaryReadyPredecessor{}, errOrdinaryUpgrade
		}
		older, err := ordinaryOpenOperationDirectories(request.WorkingDirectory, link.OperationID, false)
		if err != nil {
			return ordinaryReadyPredecessor{}, errOrdinaryUpgrade
		}
		oldDir := older.dirs[len(older.dirs)-1].fd
		oldBody, present, readErr := ordinaryReadOperationFile(oldDir, "intent.json")
		var oldIntent ordinaryUpgradeIntent
		valid := readErr == nil && present && ordinaryDigestHex(oldBody) == link.IntentSHA256 && fenceDecode(oldBody, &oldIntent) == nil && oldIntent.Request.OperationID == link.OperationID && oldIntent.Request.WorkingDirectory == request.WorkingDirectory && oldIntent.Request.Project == request.Project && oldIntent.Request.DatabaseContainerID == request.DatabaseContainerID
		if valid {
			_, present, readErr = ordinaryReadReady(oldDir, oldIntent, link.IntentSHA256)
			valid = readErr == nil && present && composeLaunchDirectoriesUnchanged(older.dirs)
		}
		older.Close()
		if !valid {
			return ordinaryReadyPredecessor{}, errOrdinaryUpgrade
		}
	}
	prior.link = ordinaryIntentLink{OperationID: state.OperationID, IntentSHA256: state.IntentSHA256}
	return prior, nil
}

// READY is published before recreation. Authenticate the live database and
// actual selected executables against the previous target before fencing them.
// The incoming recipe can differ, and a database restart between operations is
// allowed. The new intent still pins its own exact postmaster start time.
func ordinaryVerifyReadyPredecessor(ctx context.Context, observer *pgx.Conn, physical ordinaryPhysicalDatabase, inventory fenceJournal, prior ordinaryUpgradeIntent) ([]ordinaryRuntimeProcess, error) {
	if physical.SystemIdentifier != prior.Physical.SystemIdentifier || physical.DatabaseOID != prior.Physical.DatabaseOID {
		return nil, errOrdinaryUpgrade
	}
	oldDB, found := ordinaryIntentDatabase(prior)
	if !found {
		return nil, errOrdinaryUpgrade
	}
	var sameDatabase bool
	for _, container := range inventory.Containers {
		if container.ID == oldDB.ID {
			sameDatabase = fenceSameAnchors(oldDB, container) && oldDB.Restart == container.Restart && ordinaryExactNetworks(oldDB.Networks, container.Networks)
			break
		}
	}
	if !sameDatabase {
		return nil, errOrdinaryUpgrade
	}
	if err := ordinaryVerifyTargetPostconditions(ctx, observer, prior, true); err != nil {
		return nil, err
	}
	if prior.ManagedBoot != nil {
		admission, err := ordinaryCurrentManagedAdmission(prior)
		if err != nil || !ordinaryManagedReadyMatches(prior, admission) || ordinaryVerifyManagedBootBaseline(ctx, observer, physical, prior.ManagedBoot, admission.Continuity()) != nil {
			return nil, errOrdinaryUpgrade
		}
		dirs, err := ordinaryOpenOperationDirectories(prior.Request.WorkingDirectory, prior.Request.OperationID, false)
		if err != nil {
			return nil, errOrdinaryUpgrade
		}
		body, err := json.Marshal(prior)
		if err == nil {
			_, err = managedLocalBootInventory(ctx, prior, dirs.dirs[len(dirs.dirs)-1].fd, ordinaryDigestHex(body))
		}
		unchanged := composeLaunchDirectoriesUnchanged(dirs.dirs)
		dirs.Close()
		if err != nil || !unchanged {
			return nil, errOrdinaryUpgrade
		}
	}
	processes, err := ordinaryVerifySelectedProcesses(ctx, prior)
	if err != nil {
		return nil, err
	}
	// Bind the live observations to the same containers the fence will stop.
	for _, process := range processes {
		var captured bool
		for _, container := range inventory.Containers {
			if container.ID == process.ContainerID && container.Service == process.Service && container.Image == prior.Request.TargetImageID {
				captured = true
				break
			}
		}
		if !captured {
			return nil, errOrdinaryUpgrade
		}
	}
	return processes, nil
}
