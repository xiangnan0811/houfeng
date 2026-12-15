//go:build linux

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net"
)

// sourceBackupVerifyTopology independently rejoins the captured project and
// maintenance bridge. A stopped DB is permitted only for final-transfer replay.
func sourceBackupVerifyTopology(ctx context.Context, intent sourceBackupIntent, j *sourceBackupJournal, requireStopped bool) (ComposeOfflineFence, fenceContainer, error) {
	var empty ComposeOfflineFence
	r := intent.Request.Fence
	guard := intent.Evidence.GuardIdentity
	journal, ok, err := j.readJournal(r, &guard)
	if err != nil || !ok || !sourceBackupIntentJournalMatches(intent, journal) {
		return empty, fenceContainer{}, errComposeOfflineFence
	}
	receipt, ok, err := j.readReceipt(r.RecoveryID)
	if err != nil || !ok || !j.valid() || !sourceBackupRecipeMatches(intent) || sourceBackupProtectedPaths(intent.Request) != nil {
		return empty, fenceContainer{}, errComposeOfflineFence
	}
	cfg := SourceMaintenanceConfig{GuardIdentity: guard, portableGuard: true}
	project, err := fenceInventoryModeState(ctx, r, &cfg, requireStopped)
	if err != nil || len(project) != len(journal.Containers) {
		return empty, fenceContainer{}, errComposeOfflineFence
	}
	var dbOriginal fenceContainer
	var address string
	for i, item := range project {
		old := journal.Containers[i]
		if !fenceSameAnchors(old, intent.Containers[i].Anchor) || !fenceSameAnchors(old, item.anchor) || item.anchor.Restart != (fenceRestart{Name: "no"}) || !fenceAllowedNetworks(old, item, receipt.NetworkID, old.ID == r.DatabaseContainerID) {
			return empty, fenceContainer{}, errComposeOfflineFence
		}
		if item.anchor.ID != r.DatabaseContainerID {
			if item.state != "exited" && item.state != "created" {
				return empty, fenceContainer{}, errComposeOfflineFence
			}
			continue
		}
		dbOriginal = old
		if (requireStopped && item.state != "exited") || (!requireStopped && item.state != "running") || len(item.anchor.Networks) != 1 {
			return empty, fenceContainer{}, errComposeOfflineFence
		}
		endpoint, attached := fenceDBNetwork(item, receipt.NetworkID)
		if !attached {
			return empty, fenceContainer{}, errComposeOfflineFence
		}
		alias := false
		for _, value := range endpoint.Aliases {
			alias = alias || value == "db"
		}
		if !requireStopped && (!alias || net.ParseIP(endpoint.IP) == nil) {
			return empty, fenceContainer{}, errComposeOfflineFence
		}
		address = endpoint.IP
	}
	if dbOriginal.ID == "" {
		return empty, fenceContainer{}, errComposeOfflineFence
	}
	network, exists, err := fenceFindNetwork(ctx, r)
	if err != nil || !exists || network.ID != receipt.NetworkID || fenceValidateNetworkMembers(network, r.DatabaseContainerID) != nil || (!requireStopped && len(network.Containers) != 1) {
		return empty, fenceContainer{}, errComposeOfflineFence
	}
	body, err := json.Marshal(journal)
	if err != nil {
		return empty, fenceContainer{}, errComposeOfflineFence
	}
	return ComposeOfflineFence{RecoveryID: r.RecoveryID, DatabaseContainerID: r.DatabaseContainerID, MaintenanceNetworkID: receipt.NetworkID, DatabaseAddress: address, InventoryDigest: sha256.Sum256(body)}, dbOriginal, nil
}

// sourceBackupRestoreNetworks uses the root-owned backup journal rather than
// touching the original publisher-owned enrollment journal.
func sourceBackupRestoreNetworks(ctx context.Context, intent sourceBackupIntent, j *sourceBackupJournal) error {
	r := intent.Request.Fence
	guard := intent.Evidence.GuardIdentity
	journal, ok, err := j.readJournal(r, &guard)
	if err != nil || !ok {
		return errComposeOfflineFence
	}
	receipt, ok, err := j.readReceipt(r.RecoveryID)
	if err != nil || !ok || !j.valid() {
		return errComposeOfflineFence
	}
	cfg := SourceMaintenanceConfig{GuardIdentity: guard, portableGuard: true}
	project, err := fenceSourceInventory(ctx, r, &cfg)
	if err != nil || len(project) != len(journal.Containers) {
		return errComposeOfflineFence
	}
	var original fenceContainer
	var db fenceObservation
	for i, item := range project {
		old := journal.Containers[i]
		if !fenceSameAnchors(old, item.anchor) || item.anchor.Restart.Name != "no" || !fenceAllowedNetworks(old, item, receipt.NetworkID, old.ID == r.DatabaseContainerID) {
			return errComposeOfflineFence
		}
		if old.ID == r.DatabaseContainerID {
			original, db = old, item
		} else if item.state != "created" && item.state != "exited" {
			return errComposeOfflineFence
		}
	}
	if original.ID == "" || db.state != "running" || len(original.Networks) == 0 {
		return errComposeOfflineFence
	}
	network, exists, err := fenceFindNetwork(ctx, r)
	if err != nil || (exists && (network.ID != receipt.NetworkID || fenceValidateNetworkMembers(network, r.DatabaseContainerID) != nil)) {
		return errComposeOfflineFence
	}
	if !exists && !ordinaryExactNetworks(original.Networks, db.anchor.Networks) {
		return errComposeOfflineFence
	}
	for _, anchor := range original.Networks {
		if _, attached := fenceDBNetwork(db, anchor.ID); attached {
			continue
		}
		args := []string{"network", "connect"}
		for _, alias := range anchor.Aliases {
			args = append(args, "--alias", alias)
		}
		args = append(args, anchor.ID, r.DatabaseContainerID)
		if _, err := fenceDocker(ctx, args...); err != nil {
			return errComposeOfflineFence
		}
		db, err = fenceInspect(ctx, r.DatabaseContainerID)
		if err != nil || !fenceSameAnchors(original, db.anchor) || !fenceAllowedNetworks(original, db, receipt.NetworkID, true) {
			return errComposeOfflineFence
		}
	}
	if exists {
		if _, attached := fenceDBNetwork(db, receipt.NetworkID); attached {
			if _, err := fenceDocker(ctx, "network", "disconnect", receipt.NetworkID, r.DatabaseContainerID); err != nil {
				return errComposeOfflineFence
			}
		}
		db, err = fenceInspect(ctx, r.DatabaseContainerID)
		if err != nil || !fenceSameAnchors(original, db.anchor) || !ordinaryExactNetworks(original.Networks, db.anchor.Networks) {
			return errComposeOfflineFence
		}
		network, exists, err = fenceFindNetwork(ctx, r)
		if err != nil || !exists || network.ID != receipt.NetworkID || len(network.Containers) != 0 {
			return errComposeOfflineFence
		}
		if _, err := fenceDocker(ctx, "network", "rm", receipt.NetworkID); err != nil {
			return errComposeOfflineFence
		}
	}
	if !ordinaryExactNetworks(original.Networks, db.anchor.Networks) || j.sync() != nil {
		return errComposeOfflineFence
	}
	project, err = fenceSourceInventory(ctx, r, &cfg)
	if err != nil || len(project) != len(journal.Containers) {
		return errComposeOfflineFence
	}
	for i, item := range project {
		old := journal.Containers[i]
		if !fenceSameAnchors(old, item.anchor) || item.anchor.Restart.Name != "no" || !ordinaryExactNetworks(old.Networks, item.anchor.Networks) || (old.ID != r.DatabaseContainerID && item.state != "created" && item.state != "exited") {
			return errComposeOfflineFence
		}
	}
	if _, exists, err := fenceFindNetwork(ctx, r); err != nil || exists {
		return errComposeOfflineFence
	}
	return nil
}
