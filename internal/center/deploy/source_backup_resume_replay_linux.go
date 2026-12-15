//go:build linux

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net"
	"time"
)

// Resume recovery restores the original source. A definitive eligibility refusal
// is terminal for this capture ID and never invokes the archive seal callback.
func sourceBackupResumeReplay(ctx, cutCtx context.Context, intent sourceBackupIntent, intentDigest string, j *sourceBackupJournal, child *sourceBackupChild, releaseFreeze func() error, seal func(SourceBackupFence) error, refused bool) error {
	if refused {
		return sourceBackupRefusalReplay(ctx, cutCtx, intent, intentDigest, j, child, releaseFreeze)
	}
	temporary, ok, err := sourceBackupReadFenceRecord(j, "temporary.json", intentDigest)
	if err != nil || !ok {
		return errComposeOfflineFence
	}
	resuming, ok, err := sourceBackupReadFenceRecord(j, "resuming.json", intentDigest)
	if err != nil || !ok || !sourceBackupSameFence(temporary.Fence, resuming.Fence) || temporary.StoppedWriterDigest != resuming.StoppedWriterDigest {
		return errComposeOfflineFence
	}
	expected, err := sourceBackupTemporaryDigest(intentDigest, temporary.Fence, intent.Request)
	if err != nil || expected != temporary.StoppedWriterDigest || !sourceBackupRecipeMatches(intent) || sourceBackupProtectedPaths(intent.Request) != nil {
		return errComposeOfflineFence
	}
	r := intent.Request.Fence
	guard := intent.Evidence.GuardIdentity
	journal, ok, err := j.readJournal(r, &guard)
	if err != nil || !ok || !sourceBackupIntentJournalMatches(intent, journal) {
		return errComposeOfflineFence
	}
	receipt, ok, err := j.readReceipt(r.RecoveryID)
	if err != nil || !ok || receipt.NetworkID != temporary.Fence.MaintenanceNetworkID {
		return errComposeOfflineFence
	}
	cfg := SourceMaintenanceConfig{GuardIdentity: guard, portableGuard: true}
	project, err := fenceSourceInventory(cutCtx, r, &cfg)
	if err != nil || len(project) != len(intent.Containers) {
		return errComposeOfflineFence
	}
	bridge, bridgeExists, err := fenceFindNetwork(cutCtx, r)
	if err != nil || bridgeExists && (bridge.ID != receipt.NetworkID || fenceValidateNetworkMembers(bridge, r.DatabaseContainerID) != nil) {
		return errComposeOfflineFence
	}
	var address string
	for i, item := range project {
		original := intent.Containers[i]
		if !fenceSameAnchors(original.Anchor, item.anchor) || (item.anchor.Restart != original.Anchor.Restart && item.anchor.Restart != (fenceRestart{Name: "no"})) {
			return errComposeOfflineFence
		}
		if bridgeExists {
			if !fenceAllowedNetworks(original.Anchor, item, receipt.NetworkID, item.anchor.ID == r.DatabaseContainerID) || item.anchor.Restart.Name != "no" || (item.anchor.ID != r.DatabaseContainerID && item.state != "created" && item.state != "exited") {
				return errComposeOfflineFence
			}
		} else if !ordinaryExactNetworks(original.Anchor.Networks, item.anchor.Networks) || (original.State != "running" && item.state != original.State) || (original.State == "running" && item.state != "running" && item.state != "exited" && item.state != "created") {
			return errComposeOfflineFence
		}
		if item.anchor.ID == r.DatabaseContainerID {
			if item.state != "running" {
				return errComposeOfflineFence
			}
			for _, network := range item.networks {
				if net.ParseIP(network.IP) != nil {
					address = network.IP
					break
				}
			}
		}
	}
	if address == "" {
		return errComposeOfflineFence
	}
	event, err := child.send("replay-preflight", address, [32]byte{}, nil)
	if err != nil || !event.Ready || event.Evidence != nil || event.Capture != nil || event.Blocked || (!bridgeExists && (event.Opened == nil || *event.Opened != intent.LaunchOpened)) {
		return errComposeOfflineFence
	}
	event, err = child.send("resume-finish", "", [32]byte{}, nil)
	if sourceBackupReady(event, err) != nil {
		return errComposeOfflineFence
	}
	if bridgeExists {
		if child.control("resume", address, intent.LaunchOpened) != nil || sourceBackupRestoreNetworks(cutCtx, intent, j) != nil {
			return errComposeOfflineFence
		}
	}
	if err := releaseFreeze(); err != nil {
		return err
	}
	event, err = child.send("release", "", [32]byte{}, nil)
	if err != nil || event.Ready || event.Evidence != nil || event.Capture != nil || child.finish() != nil {
		return errComposeOfflineFence
	}
	if err := sourceBackupStartOriginal(ctx, intent, j, temporary); err != nil {
		return err
	}
	return sourceBackupReplayReceipt(ctx, intent, j, temporary, seal)
}

// sourceBackupRefusalRecords checks all durable decisions before replay makes
// any change. The missing resuming record is the one permitted interruption.
func sourceBackupRefusalRecords(j *sourceBackupJournal, intent sourceBackupIntent, intentDigest string) (sourceBackupFenceRecord, bool, bool, error) {
	var empty sourceBackupFenceRecord
	if intent.Request.Purpose != "final_transfer" && intent.Request.Purpose != "backup" {
		return empty, false, false, errComposeOfflineFence
	}
	for _, name := range []string{"stop-intent.json", "stopped.json"} {
		if _, exists, err := j.read(name); err != nil || exists {
			return empty, false, false, errComposeOfflineFence
		}
	}
	temporary, ok, err := sourceBackupReadFenceRecord(j, "temporary.json", intentDigest)
	if err != nil || !ok {
		return empty, false, false, errComposeOfflineFence
	}
	refusal, ok, err := sourceBackupReadFenceRecord(j, "refused.json", intentDigest)
	refusal.Reason = ""
	if err != nil || !ok || refusal != temporary {
		return empty, false, false, errComposeOfflineFence
	}
	expected, err := sourceBackupTemporaryDigest(intentDigest, temporary.Fence, intent.Request)
	if err != nil || expected != temporary.StoppedWriterDigest || temporary.Fence.RecoveryID != intent.Request.Fence.RecoveryID || temporary.Fence.DatabaseContainerID != intent.Request.Fence.DatabaseContainerID {
		return empty, false, false, errComposeOfflineFence
	}
	resuming, hasResuming, err := sourceBackupReadFenceRecord(j, "resuming.json", intentDigest)
	if err != nil || hasResuming && resuming != temporary {
		return empty, false, false, errComposeOfflineFence
	}
	resumed, hasResumed, err := sourceBackupReadFenceRecord(j, "resumed.json", intentDigest)
	if err != nil || hasResumed && (!hasResuming || resumed != temporary) {
		return empty, false, false, errComposeOfflineFence
	}
	return temporary, hasResuming, hasResumed, nil
}

// A bridge can remain while its DB endpoint is being restored or removed.
// The remaining attachments must always be a subset of the original ones.
func sourceBackupRefusalTopology(intent sourceBackupIntent, project []fenceObservation, bridgeExists bool, bridgeID string) (fenceObservation, bool, error) {
	var db fenceObservation
	if len(project) != len(intent.Containers) {
		return db, false, errComposeOfflineFence
	}
	writersStopped := true
	for i, item := range project {
		original := intent.Containers[i]
		if !fenceSameAnchors(original.Anchor, item.anchor) || (item.anchor.Restart != original.Anchor.Restart && item.anchor.Restart != (fenceRestart{Name: "no"})) {
			return fenceObservation{}, false, errComposeOfflineFence
		}
		isDB := item.anchor.ID == intent.Request.Fence.DatabaseContainerID
		if bridgeExists {
			if item.anchor.Restart != (fenceRestart{Name: "no"}) || !fenceAllowedNetworks(original.Anchor, item, bridgeID, isDB) || (!isDB && item.state != "created" && item.state != "exited") {
				return fenceObservation{}, false, errComposeOfflineFence
			}
		} else if !ordinaryExactNetworks(original.Anchor.Networks, item.anchor.Networks) || (original.State != "running" && item.state != original.State) || (original.State == "running" && item.state != "running" && item.state != "exited" && item.state != "created") {
			return fenceObservation{}, false, errComposeOfflineFence
		}
		if isDB {
			if original.State != "running" || (item.state != "running" && item.state != "exited") {
				return fenceObservation{}, false, errComposeOfflineFence
			}
			db = item
		} else if item.state == "running" {
			writersStopped = false
		}
	}
	if db.anchor.ID == "" || len(db.anchor.Networks) == 0 {
		return fenceObservation{}, false, errComposeOfflineFence
	}
	if bridgeExists {
		endpoint, attached := fenceDBNetwork(db, bridgeID)
		if attached {
			alias := false
			for _, value := range endpoint.Aliases {
				alias = alias || value == "db"
			}
			if !alias {
				return fenceObservation{}, false, errComposeOfflineFence
			}
		} else {
			var original fenceContainer
			for _, item := range intent.Containers {
				if item.Anchor.ID == db.anchor.ID {
					original = item.Anchor
				}
			}
			if !ordinaryExactNetworks(original.Networks, db.anchor.Networks) {
				return fenceObservation{}, false, errComposeOfflineFence
			}
		}
	}
	return db, writersStopped, nil
}

func sourceBackupRefusalReplay(ctx, cutCtx context.Context, intent sourceBackupIntent, intentDigest string, j *sourceBackupJournal, child *sourceBackupChild, releaseFreeze func() error) error {
	temporary, resuming, resumed, err := sourceBackupRefusalRecords(j, intent, intentDigest)
	if err != nil || !sourceBackupRecipeMatches(intent) || sourceBackupProtectedPaths(intent.Request) != nil || !j.valid() {
		return errComposeOfflineFence
	}
	r := intent.Request.Fence
	guard := intent.Evidence.GuardIdentity
	journal, ok, err := j.readJournal(r, &guard)
	if err != nil || !ok || !sourceBackupIntentJournalMatches(intent, journal) {
		return errComposeOfflineFence
	}
	body, err := json.Marshal(journal)
	if err != nil || sha256.Sum256(body) != temporary.Fence.InventoryDigest {
		return errComposeOfflineFence
	}
	receipt, ok, err := j.readReceipt(r.RecoveryID)
	if err != nil || !ok || receipt.NetworkID != temporary.Fence.MaintenanceNetworkID {
		return errComposeOfflineFence
	}
	if event, err := child.send("refusal-witness", "", [32]byte{}, nil); sourceBackupReady(event, err) != nil {
		return errComposeOfflineFence
	}
	if !resuming && sourceBackupPublishFenceRecord(j, "resuming.json", temporary) != nil {
		return errComposeOfflineFence
	}
	if resumed && sourceBackupOriginalTopology(cutCtx, intent, j) != nil {
		return errComposeOfflineFence
	}
	cfg := SourceMaintenanceConfig{GuardIdentity: guard, portableGuard: true}
	project, err := fenceInventoryModeState(cutCtx, r, &cfg, !resumed)
	if err != nil {
		return errComposeOfflineFence
	}
	bridge, bridgeExists, err := fenceFindNetwork(cutCtx, r)
	if err != nil || bridgeExists && (bridge.ID != receipt.NetworkID || fenceValidateNetworkMembers(bridge, r.DatabaseContainerID) != nil) {
		return errComposeOfflineFence
	}
	db, writersStopped, err := sourceBackupRefusalTopology(intent, project, bridgeExists, receipt.NetworkID)
	if err != nil {
		return errComposeOfflineFence
	}
	if bridgeExists {
		_, attached := fenceDBNetwork(db, receipt.NetworkID)
		_, present := bridge.Containers[r.DatabaseContainerID]
		if present && !attached || db.state == "running" && attached != present {
			return errComposeOfflineFence
		}
	}
	allowed := make(map[string]bool)
	if db.state == "running" {
		for _, item := range project {
			if item.state == "running" {
				allowed[item.anchor.ID] = true
			}
		}
	}
	for _, network := range db.anchor.Networks {
		if network.ID != receipt.NetworkID && sourceActivationCheckOriginalNetwork(cutCtx, network.ID, journal, allowed) != nil {
			return errComposeOfflineFence
		}
	}
	if db.state == "exited" {
		if resumed || !writersStopped || db.anchor.Restart != (fenceRestart{Name: "no"}) {
			return errComposeOfflineFence
		}
		original := sourceActivationOriginalDB(journal, r.DatabaseContainerID)
		checked, data, err := sourceBackupStockDatabase(cutCtx, r, original)
		if err != nil || checked.state != "exited" || !ordinaryExactNetworks(db.anchor.Networks, checked.anchor.Networks) || sourceBackupVerifyPostgresIdentity(cutCtx, original.Image, data, intent.Request.Application.SystemIdentifier) != nil {
			return errComposeOfflineFence
		}
		beforeNetworks := db.anchor.Networks
		if _, err := fenceDocker(cutCtx, "start", r.DatabaseContainerID); err != nil || sourceActivationWaitHealthy(cutCtx, r.DatabaseContainerID, 3*time.Minute) != nil {
			return errComposeOfflineFence
		}
		project, err = fenceInventoryModeState(cutCtx, r, &cfg, false)
		if err != nil {
			return errComposeOfflineFence
		}
		db, writersStopped, err = sourceBackupRefusalTopology(intent, project, bridgeExists, receipt.NetworkID)
		if err != nil || !writersStopped || db.state != "running" || !ordinaryExactNetworks(beforeNetworks, db.anchor.Networks) {
			return errComposeOfflineFence
		}
		current, exists, err := fenceFindNetwork(cutCtx, r)
		if err != nil || exists != bridgeExists || exists && (current.ID != receipt.NetworkID || fenceValidateNetworkMembers(current, r.DatabaseContainerID) != nil) {
			return errComposeOfflineFence
		}
		bridge = current
	}
	if bridgeExists {
		_, attached := fenceDBNetwork(db, receipt.NetworkID)
		_, present := bridge.Containers[r.DatabaseContainerID]
		if attached != present {
			return errComposeOfflineFence
		}
	}
	address := ""
	if bridgeExists {
		if _, attached := fenceDBNetwork(db, receipt.NetworkID); attached {
			if _, present := bridge.Containers[r.DatabaseContainerID]; !present {
				return errComposeOfflineFence
			}
			address = sourceActivationAddress(db, receipt.NetworkID)
		}
	}
	if address == "" {
		for _, network := range db.networks {
			if net.ParseIP(network.IP) != nil {
				address = network.IP
				break
			}
		}
	}
	if address == "" {
		return errComposeOfflineFence
	}
	event, err := child.send("replay-preflight", address, [32]byte{}, nil)
	if err != nil || !event.Ready || event.Evidence != nil || event.Capture != nil || (event.Opened != nil && *event.Opened != intent.LaunchOpened) {
		return errComposeOfflineFence
	}
	closed := event.Opened == nil
	if closed && (!bridgeExists || len(db.anchor.Networks) != 1 || sourceActivationAddress(db, receipt.NetworkID) == "") {
		return errComposeOfflineFence
	}
	if !event.Blocked {
		event, err = child.send("resume-refused-finish", "", [32]byte{}, nil)
		if sourceBackupReady(event, err) != nil {
			return errComposeOfflineFence
		}
	}
	if bridgeExists {
		if closed && child.control("resume-refused", address, intent.LaunchOpened) != nil {
			return errComposeOfflineFence
		}
		if sourceBackupRestoreNetworks(cutCtx, intent, j) != nil {
			return errComposeOfflineFence
		}
	}
	if resumed && sourceBackupOriginalTopology(cutCtx, intent, j) != nil {
		return errComposeOfflineFence
	}
	if releaseFreeze() != nil {
		return errComposeOfflineFence
	}
	event, err = child.send("release", "", [32]byte{}, nil)
	if err != nil || event.Ready || event.Blocked || event.Evidence != nil || event.Capture != nil || child.finish() != nil {
		return errComposeOfflineFence
	}
	if !resumed && sourceBackupStartOriginal(ctx, intent, j, temporary) != nil {
		return errComposeOfflineFence
	}
	return ErrSourceBackupEligibilityBlocked
}
