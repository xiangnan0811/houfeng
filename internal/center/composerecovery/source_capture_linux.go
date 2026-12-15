//go:build linux

package composerecovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"filippo.io/age"

	"houfeng/internal/center/deploy"
	"houfeng/internal/center/recordbackup"
)

func sourceCaptureFenceRequest(request sourceCaptureRequest, timeout time.Duration) deploy.SourceBackupRequest {
	return deploy.SourceBackupRequest{
		Fence:                 deploy.ComposeOfflineFenceRequest{RecoveryID: request.CaptureID, Project: request.Project, WorkingDirectory: request.WorkingDirectory, DatabaseContainerID: request.DatabaseContainerID, ControlConfigPath: request.ControlConfigPath},
		EnrollmentRequestPath: request.EnrollmentRequestFile, EnrollmentRecoveryID: request.EnrollmentRecoveryID, Application: request.Application.domain(), DeploymentID: request.DeploymentID, ImageID: request.ImageID, Purpose: request.Purpose, FreezeTimeout: timeout,
	}
}

func sourceCaptureRequestUnchanged(path string, expected [32]byte) error {
	_, digest, err := readSourceCaptureRequest(path)
	if err != nil || digest != expected {
		return errors.New("source capture request changed")
	}
	return nil
}

// SourceBackupPlan inspects the protected expectation and actual predecessor;
// the request itself is never evidence of source or birth eligibility.
func SourceBackupPlan(ctx context.Context, options Options, requestPath string) (Report, error) {
	if options.FreezeTimeout <= 0 {
		return Report{}, errors.New("source capture requires a positive freeze timeout")
	}
	request, digest, err := readSourceCaptureRequest(requestPath)
	if err != nil {
		return Report{}, err
	}
	if err := sourceCapturePathSeparation(request, requestPath, options.AgentStateDir, ""); err != nil {
		return Report{}, errors.New("source capture protected paths overlap captured state")
	}
	journal, err := openSourceCaptureJournal(requestPath, request.WorkingDirectory)
	if err != nil {
		return Report{}, err
	}
	defer journal.close()
	source, err := sourceCaptureResolve(ctx, request, options)
	if err != nil {
		return Report{}, err
	}
	coverage, err := stageAgentState(ctx, source.containers["db"].ID, source.session, options.AgentStateDir, "", "", options.AllowMissingAgentState)
	if err != nil {
		return Report{}, err
	}
	if err := sourceCaptureRequestUnchanged(requestPath, digest); err != nil {
		return Report{}, err
	}
	return Report{Stage: "source_backup_planned", Identity: source.identity, AgentState: coverage}, nil
}

// SourceBackupCreate creates or resumes the same protected capture. A successful
// final transfer has a durable, independently read-back W2 cutpoint.
func SourceBackupCreate(ctx context.Context, options Options, requestPath string) (result recordbackup.ComposeSourceBundleSummary, resultErr error) {
	request, requestHash, err := readSourceCaptureRequest(requestPath)
	if err != nil {
		return result, err
	}
	if options.ProjectDir != request.WorkingDirectory || options.ProjectName != "" && options.ProjectName != request.Project || options.FreezeTimeout <= 0 {
		return result, errors.New("source capture options differ from request")
	}
	if _, err := age.ParseX25519Recipient(options.Recipient); err != nil {
		return result, errors.New("invalid source archive recipient")
	}
	if err := sourceCaptureArchiveOutsideState(options.Archive, request, options.AgentStateDir); err != nil {
		return result, err
	}
	if err := sourceCapturePathSeparation(request, requestPath, options.AgentStateDir, options.Archive); err != nil {
		return result, errors.New("source capture protected or archive paths overlap captured state")
	}
	journal, err := openSourceCaptureJournal(requestPath, request.WorkingDirectory)
	if err != nil {
		return result, err
	}
	defer journal.close()
	recipientHash := sha256.Sum256([]byte(options.Recipient))
	intent := sourceCaptureIntent{Version: 1, CaptureID: request.CaptureID, RequestSHA256: hex.EncodeToString(requestHash[:]), Archive: options.Archive, RecipientSHA256: hex.EncodeToString(recipientHash[:]), AgentStateDir: options.AgentStateDir, AllowMissingAgents: options.AllowMissingAgentState, FreezeTimeoutNanos: int64(options.FreezeTimeout)}
	if err := journal.publish(request.CaptureID, "intent", intent); err != nil {
		return result, err
	}
	var baseline sourceCaptureBaseline
	hasBaseline, err := journal.read(request.CaptureID, "baseline", &baseline)
	if err != nil {
		return result, err
	}
	var sealed sourceCaptureSeal
	hasSeal, err := journal.read(request.CaptureID, "seal", &sealed)
	if err != nil || hasSeal && !hasBaseline {
		return result, errSourceCaptureJournal
	}
	var staged sourceCaptureStageRecord
	hasStage, err := journal.read(request.CaptureID, "stage", &staged)
	if err != nil || hasStage && !hasBaseline {
		return result, errSourceCaptureJournal
	}
	var source captureSource
	if hasBaseline {
		if baseline.Version != 1 || baseline.CaptureID != request.CaptureID || baseline.RequestSHA256 != intent.RequestSHA256 {
			return result, errSourceCaptureJournal
		}
		if !hasSeal && !hasStage {
			source, err = sourceCaptureReplayBaseline(ctx, request, baseline)
		}
	} else {
		source, err = sourceCaptureResolve(ctx, request, options)
		if err == nil {
			sessionHash := sha256.Sum256([]byte(source.session))
			baseline = sourceCaptureBaseline{Version: 1, CaptureID: request.CaptureID, RequestSHA256: intent.RequestSHA256, Identity: source.identity, ConfigDigests: source.configDigests, SessionSHA256: hex.EncodeToString(sessionHash[:])}
			err = journal.publish(request.CaptureID, "baseline", baseline)
		}
	}
	if err != nil {
		return result, err
	}
	var stage sourceCaptureStage
	var createdStage string
	var verifiedStageHash string
	if !hasSeal && hasStage {
		if !sourceCaptureStageRecordValid(staged, request, intent) {
			return result, errSourceCaptureJournal
		}
		stage.root = staged.Stage
	} else if !hasSeal {
		stage, err = prepareSourceCaptureStage(ctx, source, options.Archive)
		if err != nil {
			return result, err
		}
		createdStage = stage.root
	}
	defer func() {
		var saved sourceCaptureStageRecord
		stageExists, stageErr := journal.read(request.CaptureID, "stage", &saved)
		var published sourceCaptureSeal
		sealExists, sealErr := journal.read(request.CaptureID, "seal", &published)
		if stageErr != nil || sealErr != nil || stageExists && !sourceCaptureStageRecordValid(saved, request, intent) {
			result = recordbackup.ComposeSourceBundleSummary{}
			resultErr = errors.Join(resultErr, errSourceCaptureJournal)
			return
		}
		remove := []string{}
		if createdStage != "" && (!stageExists || createdStage != saved.Stage) {
			remove = append(remove, createdStage)
		}
		if stageExists && sealExists && published.CaptureID == request.CaptureID && published.RequestSHA256 == intent.RequestSHA256 && published.Archive == intent.Archive {
			remove = append(remove, saved.Stage)
		}
		for _, path := range remove {
			if err := os.RemoveAll(path); err != nil {
				result = recordbackup.ComposeSourceBundleSummary{}
				resultErr = errors.Join(resultErr, fmt.Errorf("remove private source capture stage: %w", err))
			}
		}
	}()
	var inventory string
	var coverage recordbackup.ComposeAgentCoverage
	var stageFn func(deploy.SourceBackupFence) error
	if !hasSeal {
		stageFn = func(fence deploy.SourceBackupFence) error {
			if fence.Application != request.Application.domain() || fence.Witness != request.Witness.domain() || fence.DatabaseContainerID != request.DatabaseContainerID || sourceCaptureRequestUnchanged(requestPath, requestHash) != nil {
				return errors.New("source capture fence differs from request")
			}
			if err := sourceCapturePathSeparation(request, requestPath, options.AgentStateDir, options.Archive); err != nil {
				return errors.New("source capture path separation changed")
			}
			var current sourceCaptureStageRecord
			found, err := journal.read(request.CaptureID, "stage", &current)
			if err != nil {
				return err
			}
			if found {
				stage, err = sourceCaptureReopenStage(ctx, current, request, intent)
				if err != nil {
					return err
				}
				verifiedStageHash = current.StageSHA256
				inventory, coverage = current.Inventory, current.Coverage
				return nil
			}
			inventory, coverage, err = stage.capture(ctx, request, options, source, fence.MaintenanceNetworkID)
			if err != nil {
				return err
			}
			digest, err := sourceCaptureStageDigest(ctx, stage.root, true)
			if err != nil {
				return err
			}
			current = sourceCaptureStageRecord{Version: 1, CaptureID: request.CaptureID, RequestSHA256: intent.RequestSHA256, Archive: intent.Archive, Stage: stage.root, StageSHA256: digest, Inventory: inventory, Coverage: coverage}
			if err := journal.publish(request.CaptureID, "stage", current); err != nil {
				return err
			}
			verifiedStageHash = digest
			return nil
		}
	} else if request.Purpose == "backup" {
		stageFn = func(deploy.SourceBackupFence) error { return nil }
	}
	sealCompleted := false
	err = deploy.WithSourceBackupFence(ctx, sourceCaptureFenceRequest(request, options.FreezeTimeout), stageFn, func(fence deploy.SourceBackupFence) error {
		if err := sourceCaptureRequestUnchanged(requestPath, requestHash); err != nil {
			return err
		}
		if err := sourceCapturePathSeparation(request, requestPath, options.AgentStateDir, options.Archive); err != nil {
			return errors.New("source capture path separation changed")
		}
		var latest sourceCaptureSeal
		found, err := journal.read(request.CaptureID, "seal", &latest)
		if err != nil || hasSeal && !found {
			return errSourceCaptureJournal
		}
		var replay *sourceCaptureSeal
		if found {
			replay = &latest
		} else {
			var current sourceCaptureStageRecord
			stageFound, err := journal.read(request.CaptureID, "stage", &current)
			if err != nil || !stageFound {
				return errSourceCaptureJournal
			}
			if !sourceCaptureStageRecordValid(current, request, intent) {
				return errSourceCaptureJournal
			}
			if stage.root != current.Stage || verifiedStageHash != current.StageSHA256 {
				stage, err = sourceCaptureReopenStage(ctx, current, request, intent)
				if err != nil {
					return err
				}
			}
			inventory, coverage = current.Inventory, current.Coverage
		}
		result, err = sourceCapturePublish(ctx, request, intent, baseline, fence, journal, stage, inventory, coverage, replay, options.Recipient)
		sealCompleted = err == nil
		return err
	})
	if err != nil {
		return recordbackup.ComposeSourceBundleSummary{}, err
	}
	if !sealCompleted {
		return recordbackup.ComposeSourceBundleSummary{}, errors.New("source capture seal was not completed")
	}
	return result, nil
}
