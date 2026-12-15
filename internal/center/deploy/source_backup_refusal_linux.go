//go:build linux

package deploy

import "context"

// sourceBackupRecordRefusal durably binds the proven refusal to the original
// temporary fence before any APP or network reopening is attempted.
func sourceBackupRecordRefusal(intent sourceBackupIntent, intentDigest string, j *sourceBackupJournal, fence ComposeOfflineFence) (sourceBackupFenceRecord, error) {
	var empty sourceBackupFenceRecord
	if (intent.Request.Purpose != "final_transfer" && intent.Request.Purpose != "backup") || !fenceID.MatchString(intentDigest) || fence.RecoveryID != intent.Request.Fence.RecoveryID || fence.DatabaseContainerID != intent.Request.Fence.DatabaseContainerID {
		return empty, errComposeOfflineFence
	}
	if _, exists, err := j.read("stop-intent.json"); err != nil || exists {
		return empty, errComposeOfflineFence
	}
	if _, exists, err := j.read("stopped.json"); err != nil || exists {
		return empty, errComposeOfflineFence
	}
	digest, err := sourceBackupTemporaryDigest(intentDigest, fence, intent.Request)
	if err != nil {
		return empty, errComposeOfflineFence
	}
	temporary := sourceBackupFenceRecord{Version: 1, IntentSHA256: intentDigest, Fence: fence, StoppedWriterDigest: digest}
	stored, exists, err := sourceBackupReadFenceRecord(j, "temporary.json", intentDigest)
	if err != nil || exists && (!sourceBackupSameFence(stored.Fence, fence) || stored.StoppedWriterDigest != digest) {
		return empty, errComposeOfflineFence
	}
	if exists {
		temporary = stored
	} else if sourceBackupPublishFenceRecord(j, "temporary.json", temporary) != nil {
		return empty, errComposeOfflineFence
	}
	refusal := temporary
	refusal.Reason = "unsupported_recovery_obligation"
	if sourceBackupPublishFenceRecord(j, "refused.json", refusal) != nil || sourceBackupPublishFenceRecord(j, "resuming.json", temporary) != nil {
		return empty, errComposeOfflineFence
	}
	return temporary, nil
}

// sourceBackupRefuseAndRestore is restricted to a proven, pre-stop refusal.
// It records that decision before reopening and never publishes a final cut.
func sourceBackupRefuseAndRestore(ctx context.Context, intent sourceBackupIntent, intentDigest string, j *sourceBackupJournal, child *sourceBackupChild) error {
	if intent.Request.Purpose != "final_transfer" && intent.Request.Purpose != "backup" {
		return errComposeOfflineFence
	}
	if _, exists, err := j.read("stop-intent.json"); err != nil || exists {
		return errComposeOfflineFence
	}
	if _, exists, err := j.read("stopped.json"); err != nil || exists {
		return errComposeOfflineFence
	}
	fence, _, err := sourceBackupVerifyTopology(ctx, intent, j, false)
	if err != nil || child.control("drain", fence.DatabaseAddress, false) != nil {
		return errComposeOfflineFence
	}
	current, _, err := sourceBackupVerifyTopology(ctx, intent, j, false)
	if err != nil || !sourceBackupSameFence(current, fence) {
		return errComposeOfflineFence
	}
	temporary, err := sourceBackupRecordRefusal(intent, intentDigest, j, fence)
	if err != nil {
		return errComposeOfflineFence
	}
	if child.control("resume-refused", fence.DatabaseAddress, intent.LaunchOpened) != nil || sourceBackupRestoreNetworks(ctx, intent, j) != nil {
		return errComposeOfflineFence
	}
	event, err := child.send("release", "", [32]byte{}, nil)
	if err != nil || event.Ready || event.Blocked || event.Evidence != nil || event.Capture != nil || child.finish() != nil {
		return errComposeOfflineFence
	}
	if err := sourceBackupStartOriginal(ctx, intent, j, temporary); err != nil {
		return err
	}
	return ErrSourceBackupEligibilityBlocked
}

// A prior interrupted attempt may have stopped containers before APP closure.
// Finish only its exact recorded fence, close the signed predecessor, and then
// use the same durable refusal route. Without a journal there were no effects.
func sourceBackupSettleBlockedPreflight(ctx, cutCtx context.Context, intent sourceBackupIntent, intentDigest string, j *sourceBackupJournal, child *sourceBackupChild, releaseFreeze func() error) error {
	guard := intent.Evidence.GuardIdentity
	journal, exists, err := j.readJournal(intent.Request.Fence, &guard)
	if err != nil {
		return errComposeOfflineFence
	}
	if !exists {
		if sourceBackupOriginalTopology(cutCtx, intent, j) != nil || releaseFreeze() != nil {
			return errComposeOfflineFence
		}
		event, err := child.send("release", "", [32]byte{}, nil)
		if err != nil || event.Ready || event.Blocked || event.Evidence != nil || event.Capture != nil || child.finish() != nil {
			return errComposeOfflineFence
		}
		return ErrSourceBackupEligibilityBlocked
	}
	if !sourceBackupIntentJournalMatches(intent, journal) {
		return errComposeOfflineFence
	}
	cfg := SourceMaintenanceConfig{GuardIdentity: guard, portableGuard: true}
	var fence ComposeOfflineFence
	if fencePerformWithJournal(cutCtx, intent.Request.Fence, &fence, nil, &cfg, j) != nil || child.control("close-refused", fence.DatabaseAddress, false) != nil || releaseFreeze() != nil {
		return errComposeOfflineFence
	}
	return sourceBackupRefuseAndRestore(ctx, intent, intentDigest, j, child)
}
