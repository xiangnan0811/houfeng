//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/sourceretirement"
)

// sourceLaunchIntent is the immutable original handoff, not a launch command.
// The predecessor's canonical bindings contain the measured executable hashes.
type sourceLaunchIntent struct {
	Version              int                             `json:"version"`
	Request              ComposeOfflineFenceRequest      `json:"request"`
	GuardIdentity        MaintenanceGuardIdentity        `json:"guard_identity"`
	InventorySHA256      string                          `json:"inventory_sha256"`
	MaintenanceNetworkID string                          `json:"maintenance_network_id"`
	APPIdentity          sourceretirement.DomainIdentity `json:"app_identity"`
	WitnessIdentity      sourceretirement.DomainIdentity `json:"witness_identity"`
	DeploymentID         string                          `json:"deployment_id"`
	Predecessor          sourceLaunchPredecessor         `json:"predecessor"`
	Target               sourceLaunchTarget              `json:"target"`
}

func readSourceLaunchIntent(dir int, rid string) (sourceLaunchIntent, []byte, bool, error) {
	var intent sourceLaunchIntent
	if !fenceRID.MatchString(rid) {
		return intent, nil, false, errComposeOfflineFence
	}
	body, exists, err := fenceReadFile(dir, rid+".launch-intent")
	if err != nil || !exists {
		return intent, nil, exists, err
	}
	if fenceDecode(body, &intent) != nil || intent.Version != 1 || intent.Request.RecoveryID != rid {
		return sourceLaunchIntent{}, nil, false, errComposeOfflineFence
	}
	return intent, body, true, nil
}

func sourceLaunchIntentHeaderValid(intent sourceLaunchIntent, r ComposeOfflineFenceRequest, cfg SourceMaintenanceConfig, result ComposeOfflineFence) bool {
	app := intent.APPIdentity
	p := intent.Predecessor
	t := intent.Target
	return intent.Version == 1 && cfg.portableGuard && fenceStockSourcePath(r) && !cfg.BirthInstalled &&
		intent.Request == r && intent.GuardIdentity == cfg.GuardIdentity && intent.WitnessIdentity == cfg.Witness &&
		intent.InventorySHA256 == hex.EncodeToString(result.InventoryDigest[:]) && intent.MaintenanceNetworkID == result.MaintenanceNetworkID &&
		app.ID != "" && app.SystemIdentifier != "" && app.DatabaseOID != 0 && app.DatabaseName != "" && app.Epoch != 0 && intent.DeploymentID != "" &&
		p.Revision > 0 && fenceID.MatchString(p.ManifestSHA256) && fenceID.MatchString(p.ActivationReceiptSHA256) &&
		p.RuntimeRole == composeRuntimeRole && p.WorkerRole == composeDeletionWorkerRole && len(p.Activation) != 0 && len(p.CenterBinding) != 0 && len(p.ProcessorBinding) != 0 &&
		strings.HasPrefix(t.ImageID, "sha256:") && fenceID.MatchString(strings.TrimPrefix(t.ImageID, "sha256:")) &&
		fenceID.MatchString(t.CenterContainerID) && fenceID.MatchString(t.ProcessorContainerID) && t.CenterContainerID != t.ProcessorContainerID &&
		t.Directory == filepath.Join(r.WorkingDirectory, "data", "center-config") && t.Destination == sourceLaunchDestination && t.Inode != 0
}

// sourceLaunchPersist never replaces an existing intent and requires canonical
// byte-for-byte replay. A crash after publication is verified on the next call.
func sourceLaunchPersist(dir int, config string, intent sourceLaunchIntent, old []byte, exists bool) error {
	body, err := json.Marshal(intent)
	if err != nil || !fenceJournalDirMatches(config, dir) {
		return errComposeOfflineFence
	}
	if exists {
		if !bytes.Equal(old, body) {
			return errComposeOfflineFence
		}
	} else if err := fencePublish(dir, intent.Request.RecoveryID+".launch-intent", intent); err != nil {
		return err
	}
	_, published, ok, err := readSourceLaunchIntent(dir, intent.Request.RecoveryID)
	if err != nil || !ok || !bytes.Equal(published, body) || unix.Fsync(dir) != nil || !fenceJournalDirMatches(config, dir) {
		return errComposeOfflineFence
	}
	return nil
}

// Reconstruct the stopped project from the authenticated original journal and
// receipt. This is deliberately read-only; it never repairs a changed fence.
func sourceLaunchObserveFence(ctx context.Context, r ComposeOfflineFenceRequest, cfg SourceMaintenanceConfig, guardFD, dir int) ([]fenceObservation, ComposeOfflineFence, error) {
	var result ComposeOfflineFence
	if ctx == nil || ctx.Err() != nil || !fenceRequestValid(r) || !fenceJournalDirMatches(r.ControlConfigPath, dir) {
		return nil, result, errComposeOfflineFence
	}
	now, err := LoadSourceMaintenanceConfig(r.ControlConfigPath)
	if err != nil || now != cfg {
		return nil, result, errComposeOfflineFence
	}
	path, guardDir, err := openMaintenanceGuardDirectory(cfg.GuardDirectory, false)
	if err != nil {
		return nil, result, errComposeOfflineFence
	}
	err = validateMaintenanceGuardPath(path, guardDir, guardFD, cfg.GuardIdentity)
	unix.Close(guardDir)
	if err != nil {
		return nil, result, errComposeOfflineFence
	}
	journal, found, err := fenceReadJournal(dir, r, fenceJournalGuard(&cfg))
	if err != nil || !found {
		return nil, result, errComposeOfflineFence
	}
	encoded, err := json.Marshal(journal)
	if err != nil {
		return nil, result, errComposeOfflineFence
	}
	receipt, found, err := fenceReadReceipt(dir, r.RecoveryID)
	if err != nil || !found {
		return nil, result, errComposeOfflineFence
	}
	project, err := fenceSourceInventory(ctx, r, &cfg)
	if err != nil || len(project) != len(journal.Containers) {
		return nil, result, errComposeOfflineFence
	}
	var address string
	for i, o := range project {
		isDB := o.anchor.ID == r.DatabaseContainerID
		if !fenceSameAnchors(journal.Containers[i], o.anchor) || !fenceAllowedNetworks(journal.Containers[i], o, receipt.NetworkID, isDB) || o.anchor.Restart.Name != "no" {
			return nil, result, errComposeOfflineFence
		}
		if isDB {
			if len(o.anchor.Networks) != 1 {
				return nil, result, errComposeOfflineFence
			}
			n, ok := fenceDBNetwork(o, receipt.NetworkID)
			if !ok || net.ParseIP(n.IP) == nil {
				return nil, result, errComposeOfflineFence
			}
			address = n.IP
		} else if o.state != "exited" && o.state != "created" {
			return nil, result, errComposeOfflineFence
		}
	}
	network, found, err := fenceFindNetwork(ctx, r)
	if err != nil || !found || network.ID != receipt.NetworkID || len(network.Containers) != 1 || fenceValidateNetworkMembers(network, r.DatabaseContainerID) != nil || address == "" || ctx.Err() != nil || !fenceJournalDirMatches(r.ControlConfigPath, dir) {
		return nil, result, errComposeOfflineFence
	}
	result = ComposeOfflineFence{RecoveryID: r.RecoveryID, DatabaseContainerID: r.DatabaseContainerID, MaintenanceNetworkID: receipt.NetworkID, DatabaseAddress: address, InventoryDigest: sha256.Sum256(encoded)}
	return project, result, nil
}

func sourceLaunchFenceObservation(ctx context.Context, r ComposeOfflineFenceRequest, cfg SourceMaintenanceConfig, guardFD, dir int, result ComposeOfflineFence) ([]fenceObservation, error) {
	project, current, err := sourceLaunchObserveFence(ctx, r, cfg, guardFD, dir)
	if err != nil || current != result {
		return nil, errComposeOfflineFence
	}
	return project, nil
}

func captureSourceLaunchIntent(ctx context.Context, r ComposeOfflineFenceRequest, cfg SourceMaintenanceConfig, guardFD int, result ComposeOfflineFence, app *pgxpool.Pool, identity sourceretirement.DomainIdentity, deploymentID string, pristine bool) error {
	if ctx == nil || ctx.Err() != nil {
		return errComposeOfflineFence
	}
	dir, err := fenceJournalDir(r.ControlConfigPath)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	_, old, exists, err := readSourceLaunchIntent(dir, r.RecoveryID)
	if err != nil {
		return err
	}
	// Older enrollment attempts cannot acquire a newly inferred predecessor.
	if !exists && !pristine {
		return nil
	}
	if !cfg.portableGuard || !fenceStockSourcePath(r) || cfg.BirthInstalled {
		if exists {
			return errComposeOfflineFence
		}
		return nil
	}
	if app == nil {
		return errComposeOfflineFence
	}
	project, err := sourceLaunchFenceObservation(ctx, r, cfg, guardFD, dir, result)
	if err != nil {
		return err
	}
	target, targetErr := observeSourceLaunchTarget(r, project)
	if targetErr != nil {
		if !exists && errors.Is(targetErr, errSourceLaunchNonStock) {
			return nil
		}
		if exists {
			return errComposeOfflineFence
		}
	}
	predecessor, eligible, err := readSourceLaunchPredecessor(ctx, app, r.WorkingDirectory, identity, deploymentID, exists)
	if err != nil {
		return err
	}
	if !eligible {
		if exists {
			return errComposeOfflineFence
		}
		return nil
	}
	if targetErr != nil {
		return errComposeOfflineFence
	}
	intent := sourceLaunchIntent{
		Version: 1, Request: r, GuardIdentity: cfg.GuardIdentity,
		InventorySHA256: hex.EncodeToString(result.InventoryDigest[:]), MaintenanceNetworkID: result.MaintenanceNetworkID,
		APPIdentity: identity, WitnessIdentity: cfg.Witness, DeploymentID: deploymentID,
		Predecessor: predecessor, Target: target,
	}
	// Reobserve the publication directory and the authenticated fence at both
	// sides of persistence, so a changed mount never becomes the sealed target.
	project, err = sourceLaunchFenceObservation(ctx, r, cfg, guardFD, dir, result)
	if err != nil {
		return err
	}
	current, err := observeSourceLaunchTarget(r, project)
	if err != nil || current != target || target.revalidateDirectory() != nil {
		return errComposeOfflineFence
	}
	if err = sourceLaunchPersist(dir, r.ControlConfigPath, intent, old, exists); err != nil {
		return err
	}
	project, err = sourceLaunchFenceObservation(ctx, r, cfg, guardFD, dir, result)
	if err != nil {
		return err
	}
	current, err = observeSourceLaunchTarget(r, project)
	if err != nil || current != target || target.revalidateDirectory() != nil {
		return errComposeOfflineFence
	}
	return nil
}
