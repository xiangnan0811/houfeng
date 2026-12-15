//go:build linux

package deploy

import "context"

func sourceBackupOriginalTopology(ctx context.Context, intent sourceBackupIntent, j *sourceBackupJournal) error {
	if !sourceBackupRecipeMatches(intent) || sourceBackupProtectedPaths(intent.Request) != nil || !j.valid() {
		return errComposeOfflineFence
	}
	cfg := SourceMaintenanceConfig{GuardIdentity: intent.Evidence.GuardIdentity, portableGuard: true}
	project, err := fenceSourceInventory(ctx, intent.Request.Fence, &cfg)
	if err != nil || len(project) != len(intent.Containers) {
		return errComposeOfflineFence
	}
	for i, item := range project {
		original := intent.Containers[i]
		if !fenceSameAnchors(original.Anchor, item.anchor) || !ordinaryExactNetworks(original.Anchor.Networks, item.anchor.Networks) || original.Anchor.Restart != item.anchor.Restart || original.State != item.state {
			return errComposeOfflineFence
		}
	}
	if _, exists, err := fenceFindNetwork(ctx, intent.Request.Fence); err != nil || exists {
		return errComposeOfflineFence
	}
	return nil
}

// Only an already published archive may use this replay path. The source has
// been independently restored; this guarded callback reads the original sealed
// ciphertext and returns the same receipt without taking another snapshot.
func sourceBackupReplayReceipt(ctx context.Context, intent sourceBackupIntent, j *sourceBackupJournal, temporary sourceBackupFenceRecord, seal func(SourceBackupFence) error) error {
	child, err := startSourceBackupChild(ctx, intent.Request, "receipt")
	if err != nil {
		return errComposeOfflineFence
	}
	defer child.abort()
	if _, _, ok, err := sourceBackupReadIntent(j, intent.Request, child.evidence); err != nil || !ok || sourceBackupOriginalTopology(ctx, intent, j) != nil {
		return errComposeOfflineFence
	}
	_, address, err := sourceBackupObserveProject(ctx, intent.Request, child.evidence)
	if err != nil {
		return errComposeOfflineFence
	}
	event, err := child.send("observe", address, [32]byte{}, nil)
	if sourceBackupReady(event, err) != nil || event.Opened == nil || *event.Opened != intent.LaunchOpened {
		return errComposeOfflineFence
	}
	if err := seal(SourceBackupFence{ComposeOfflineFence: temporary.Fence, Application: intent.Request.Application, Witness: child.evidence.WitnessIdentity, StoppedWriterDigest: temporary.StoppedWriterDigest}); err != nil {
		return err
	}
	if sourceBackupOriginalTopology(ctx, intent, j) != nil {
		return errComposeOfflineFence
	}
	event, err = child.send("release", "", [32]byte{}, nil)
	if err != nil || event.Ready || event.Evidence != nil || event.Capture != nil || child.finish() != nil {
		return errComposeOfflineFence
	}
	return nil
}
