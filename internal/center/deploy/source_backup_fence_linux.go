//go:build linux

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"houfeng/internal/center/sourceretirement"
)

func sourceBackupTemporaryDigest(intentDigest string, fence ComposeOfflineFence, request SourceBackupRequest) ([32]byte, error) {
	body, err := json.Marshal(struct {
		Domain    string
		Intent    string
		Request   SourceBackupRequest
		NetworkID string
		Inventory [32]byte
	}{"HOUFENG-SOURCE-BACKUP-FENCE-V1", intentDigest, request, fence.MaintenanceNetworkID, fence.InventoryDigest})
	if err != nil {
		return [32]byte{}, errComposeOfflineFence
	}
	return sha256.Sum256(body), nil
}

func sourceBackupSameFence(a, b ComposeOfflineFence) bool {
	return a.RecoveryID == b.RecoveryID && a.DatabaseContainerID == b.DatabaseContainerID && a.MaintenanceNetworkID == b.MaintenanceNetworkID && a.InventoryDigest == b.InventoryDigest
}

func sourceBackupReady(event sourceBackupEvent, err error) error {
	if err != nil || !event.Ready || event.Blocked || event.Evidence != nil || event.Capture != nil {
		return errComposeOfflineFence
	}
	return nil
}

func (c *sourceBackupChild) control(action, address string, opened bool) error {
	var event sourceBackupEvent
	if c == nil || c.joined || c.encoder.Encode(sourceBackupMessage{Action: action, Request: c.request, RequestSHA256: c.evidence.RequestSHA256, Address: address, Opened: opened}) != nil || c.decoder.Decode(&event) != nil {
		return errComposeOfflineFence
	}
	return sourceBackupReady(event, nil)
}

func sourceBackupSeal(ctx context.Context, child *sourceBackupChild, fence SourceBackupFence, seal func(SourceBackupFence) error) error {
	if seal == nil {
		return errComposeOfflineFence
	}
	if child.request.Purpose != "final_transfer" {
		return seal(fence)
	}
	registered := false
	capability := &sourceBackupRegistration{active: true}
	capability.register = func(callCtx context.Context, capture sourceretirement.RecoveryCapture) (sourceretirement.RecoveryCapture, error) {
		stop := context.AfterFunc(callCtx, func() { _ = child.cmd.Process.Kill() })
		defer stop()
		event, err := child.send("register", "", fence.StoppedWriterDigest, &capture)
		if err != nil || event.Ready || event.Evidence != nil || event.Capture == nil || callCtx.Err() != nil || ctx.Err() != nil {
			return sourceretirement.RecoveryCapture{}, errComposeOfflineFence
		}
		registered = true
		return *event.Capture, nil
	}
	fence.registration = capability
	err := seal(fence)
	capability.mu.Lock()
	capability.active = false
	capability.register = nil
	complete := registered
	capability.mu.Unlock()
	if err != nil {
		return err
	}
	if !complete {
		return errComposeOfflineFence
	}
	return nil
}

// WithSourceBackupFence freezes one enrolled source. The root controller lock
// precedes the publisher-owned source guard, and intent precedes Docker/SQL
// effects. A completed final stop always bypasses stage, even if a concurrent
// caller arrived with a stale non-nil stage callback.
func WithSourceBackupFence(ctx context.Context, request SourceBackupRequest, stage, seal func(SourceBackupFence) error) error {
	if ctx == nil || ctx.Err() != nil || request.FreezeTimeout <= 0 || seal == nil || !fenceRequestValid(request.Fence) || fenceValidateDocker(ctx) != nil || sourceBackupProtectedPaths(request) != nil || (request.Purpose != "backup" && request.Purpose != "final_transfer") {
		return errComposeOfflineFence
	}
	cutCtx, cancelCut := context.WithTimeout(ctx, request.FreezeTimeout)
	defer cancelCut()
	return ordinaryWithControllerLock(cutCtx, request.Fence.WorkingDirectory, func() error {
		j, err := openSourceBackupJournal(request.Fence.WorkingDirectory, request.Fence.RecoveryID)
		if err != nil {
			return errComposeOfflineFence
		}
		defer j.close()
		_, stoppedExists, err := j.read("stopped.json")
		if err != nil {
			return errComposeOfflineFence
		}
		_, stopIntentExists, err := j.read("stop-intent.json")
		_, refused, refusalErr := j.read("refused.json")
		if err != nil || refusalErr != nil || stoppedExists && !stopIntentExists || (stage == nil && !stoppedExists && !stopIntentExists && !refused) || (request.Purpose == "backup" && stage == nil) || (request.Purpose != "final_transfer" && (stoppedExists || stopIntentExists)) || refused && (stoppedExists || stopIntentExists) {
			return errComposeOfflineFence
		}
		action := "fence"
		if stopIntentExists {
			action = "stopped-replay"
		}
		child, err := startSourceBackupChild(ctx, request, action, cutCtx)
		if err != nil {
			return errComposeOfflineFence
		}
		defer child.abort()
		stopOnDeadline := context.AfterFunc(cutCtx, func() { _ = child.cmd.Process.Kill() })
		defer stopOnDeadline()
		releaseFreeze := func() error {
			if !stopOnDeadline() && cutCtx.Err() != nil {
				return errComposeOfflineFence
			}
			cancelCut()
			return nil
		}
		intent, intentBody, exists, err := sourceBackupReadIntent(j, request, child.evidence)
		if err != nil || ((stoppedExists || stopIntentExists) && !exists) {
			return errComposeOfflineFence
		}
		_, resuming, resumeErr := j.read("resuming.json")
		if resumeErr != nil {
			return errComposeOfflineFence
		}
		if resuming || refused {
			if (!refused && request.Purpose != "backup") || !exists || stoppedExists || stopIntentExists {
				return errComposeOfflineFence
			}
			return sourceBackupResumeReplay(ctx, cutCtx, intent, ordinaryDigestHex(intentBody), j, child, releaseFreeze, seal, refused)
		}
		var project []fenceObservation
		var address string
		if action != "stopped-replay" {
			project, address, err = sourceBackupObserveProject(cutCtx, request, child.evidence)
			if err != nil {
				return errComposeOfflineFence
			}
			preflight := "preflight"
			if exists {
				_, fenced, fenceErr := j.read("temporary.json")
				if fenceErr != nil {
					return errComposeOfflineFence
				}
				if fenced || stopIntentExists {
					preflight = "closed-preflight"
				} else {
					preflight = "replay-preflight"
				}
			}
			event, callErr := child.send(preflight, address, [32]byte{}, nil)
			if callErr != nil || !event.Ready || event.Evidence != nil || event.Capture != nil {
				return errComposeOfflineFence
			}
			if event.Blocked {
				if !exists {
					if releaseFreeze() != nil {
						return errComposeOfflineFence
					}
					finished, finishErr := child.send("release", "", [32]byte{}, nil)
					if finishErr != nil || finished.Ready || finished.Blocked || finished.Evidence != nil || finished.Capture != nil || child.finish() != nil {
						return errComposeOfflineFence
					}
					return ErrSourceBackupEligibilityBlocked
				}
				return sourceBackupSettleBlockedPreflight(ctx, cutCtx, intent, ordinaryDigestHex(intentBody), j, child, releaseFreeze)
			}
			if !exists {
				if event.Opened == nil {
					return errComposeOfflineFence
				}
				intent, err = sourceBackupCaptureIntent(cutCtx, request, child.evidence, project, *event.Opened)
				if err != nil {
					return errComposeOfflineFence
				}
				intentBody, err = json.Marshal(intent)
				if err != nil || j.publish("intent.json", intentBody) != nil {
					return errComposeOfflineFence
				}
			}
		}
		if !exists && len(intentBody) == 0 {
			return errComposeOfflineFence
		}
		intentDigest := ordinaryDigestHex(intentBody)
		if !sourceBackupRecipeMatches(intent) || sourceBackupProtectedPaths(request) != nil || j.sync() != nil {
			return errComposeOfflineFence
		}
		if stopIntentExists {
			stopIntent, ok, readErr := sourceBackupReadFenceRecord(j, "stop-intent.json", intentDigest)
			prior, priorOK, priorErr := sourceBackupReadFenceRecord(j, "temporary.json", intentDigest)
			priorDigest, digestErr := sourceBackupTemporaryDigest(intentDigest, prior.Fence, request)
			if readErr != nil || !ok || priorErr != nil || !priorOK || digestErr != nil || !sourceBackupSameFence(stopIntent.Fence, prior.Fence) || stopIntent.StoppedWriterDigest != priorDigest || prior.StoppedWriterDigest != priorDigest {
				return errComposeOfflineFence
			}
		}
		var fence ComposeOfflineFence
		blockedAfterFence := false
		var original fenceContainer
		if action == "stopped-replay" {
			event, callErr := child.send("stopped-replay", "", [32]byte{}, nil)
			if sourceBackupReady(event, callErr) != nil {
				return errComposeOfflineFence
			}
			db, inspectErr := fenceInspect(cutCtx, request.Fence.DatabaseContainerID)
			if inspectErr != nil || (db.state != "running" && db.state != "exited") {
				return errComposeOfflineFence
			}
			fence, original, err = sourceBackupVerifyTopology(cutCtx, intent, j, db.state == "exited")
			if err == nil && db.state == "running" {
				err = sourceBackupSocketStopPreflight(cutCtx, intent)
			}
		} else {
			cfg := SourceMaintenanceConfig{GuardIdentity: child.evidence.GuardIdentity, portableGuard: true}
			storedJournal, journalExists, readErr := j.readJournal(request.Fence, &cfg.GuardIdentity)
			if readErr != nil {
				return errComposeOfflineFence
			}
			if !journalExists {
				storedJournal = fenceJournal{Version: 1, Request: request.Fence, GuardIdentity: &cfg.GuardIdentity}
				for i, item := range project {
					if i >= len(intent.Containers) || item.state != intent.Containers[i].State {
						return errComposeOfflineFence
					}
					storedJournal.Containers = append(storedJournal.Containers, item.anchor)
				}
			}
			if !sourceBackupIntentJournalMatches(intent, storedJournal) {
				return errComposeOfflineFence
			}
			if err = fencePerformWithJournal(cutCtx, request.Fence, &fence, nil, &cfg, j); err != nil {
				return errComposeOfflineFence
			}
			event, callErr := child.send("observe", fence.DatabaseAddress, [32]byte{}, nil)
			if callErr != nil || !event.Ready || event.Evidence != nil || event.Capture != nil {
				return errComposeOfflineFence
			}
			blockedAfterFence = event.Blocked
			fence, original, err = sourceBackupVerifyTopology(cutCtx, intent, j, false)
		}
		if err != nil {
			return errComposeOfflineFence
		}
		temporaryDigest, err := sourceBackupTemporaryDigest(intentDigest, fence, request)
		if err != nil {
			return errComposeOfflineFence
		}
		temporary := sourceBackupFenceRecord{Version: 1, IntentSHA256: intentDigest, Fence: fence, StoppedWriterDigest: temporaryDigest}
		if stopIntentExists {
			stopIntent, ok, readErr := sourceBackupReadFenceRecord(j, "stop-intent.json", intentDigest)
			prior, priorOK, priorErr := sourceBackupReadFenceRecord(j, "temporary.json", intentDigest)
			if readErr != nil || !ok || priorErr != nil || !priorOK || !sourceBackupSameFence(stopIntent.Fence, fence) || !sourceBackupSameFence(prior.Fence, fence) || stopIntent.StoppedWriterDigest != temporaryDigest || prior.StoppedWriterDigest != temporaryDigest {
				return errComposeOfflineFence
			}
		}
		if action != "stopped-replay" && !stopIntentExists && !stoppedExists {
			stored, present, readErr := sourceBackupReadFenceRecord(j, "temporary.json", intentDigest)
			if readErr != nil || present && (!sourceBackupSameFence(stored.Fence, fence) || stored.StoppedWriterDigest != temporaryDigest) || !present && sourceBackupPublishFenceRecord(j, "temporary.json", temporary) != nil {
				return errComposeOfflineFence
			}
		}
		if releaseFreeze() != nil {
			return errComposeOfflineFence
		}
		if blockedAfterFence {
			return sourceBackupRefuseAndRestore(ctx, intent, intentDigest, j, child)
		}
		if !stopIntentExists && !stoppedExists {
			if stage == nil {
				return errComposeOfflineFence
			}
			if err := stage(SourceBackupFence{ComposeOfflineFence: fence, Application: request.Application, Witness: child.evidence.WitnessIdentity, StoppedWriterDigest: temporaryDigest}); err != nil {
				if errors.Is(err, ErrSourceBackupEligibilityBlocked) {
					return sourceBackupRefuseAndRestore(ctx, intent, intentDigest, j, child)
				}
				return err
			}
			if child.control("drain", fence.DatabaseAddress, false) != nil {
				return errComposeOfflineFence
			}
			current, _, err := sourceBackupVerifyTopology(ctx, intent, j, false)
			if err != nil || !sourceBackupSameFence(current, fence) {
				return errComposeOfflineFence
			}
			if request.Purpose == "final_transfer" {
				if sourceBackupPublishFenceRecord(j, "stop-intent.json", temporary) != nil {
					return errComposeOfflineFence
				}
				stopIntentExists = true
			}
		}
		if request.Purpose == "final_transfer" {
			storedStop, hasStop, err := sourceBackupReadFenceRecord(j, "stopped.json", intentDigest)
			if err != nil {
				return errComposeOfflineFence
			}
			stoppedDigest, err := sourceBackupStopDatabase(ctx, request, original, fence.InventoryDigest)
			if err != nil {
				return errComposeOfflineFence
			}
			stoppedFence, _, err := sourceBackupVerifyTopology(ctx, intent, j, true)
			if err != nil || !sourceBackupSameFence(stoppedFence, fence) {
				return errComposeOfflineFence
			}
			if hasStop {
				if !sourceBackupSameFence(storedStop.Fence, fence) || storedStop.StoppedWriterDigest != stoppedDigest {
					return errComposeOfflineFence
				}
			} else if sourceBackupPublishFenceRecord(j, "stopped.json", sourceBackupFenceRecord{Version: 1, IntentSHA256: intentDigest, Fence: fence, StoppedWriterDigest: stoppedDigest}) != nil {
				return errComposeOfflineFence
			}
			if err := sourceBackupSeal(ctx, child, SourceBackupFence{ComposeOfflineFence: fence, Application: request.Application, Witness: child.evidence.WitnessIdentity, StoppedWriterDigest: stoppedDigest}, seal); err != nil {
				return err
			}
		} else {
			if err := sourceBackupSeal(ctx, child, SourceBackupFence{ComposeOfflineFence: fence, Application: request.Application, Witness: child.evidence.WitnessIdentity, StoppedWriterDigest: temporaryDigest}, seal); err != nil {
				return err
			}
			if err := sourceBackupResume(ctx, intent, j, child, fence, temporary); err != nil {
				return err
			}
		}
		event, err := child.send("release", "", [32]byte{}, nil)
		if err != nil || event.Ready || event.Evidence != nil || event.Capture != nil || child.finish() != nil {
			return errComposeOfflineFence
		}
		if request.Purpose == "backup" {
			return sourceBackupStartOriginal(ctx, intent, j, temporary)
		}
		return nil
	})
}
