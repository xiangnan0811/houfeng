//go:build linux

package composerecovery

import (
	"context"
	"encoding/hex"
	"errors"
	"math"
	"path/filepath"
	"strings"

	"houfeng/internal/center/deploy"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/sourceretirement"
)

func sourceCaptureBundleDomain(d sourceCaptureDomain) (recordbackup.ComposeSourceDomain, error) {
	if !d.valid() || d.Epoch > math.MaxInt64 {
		return recordbackup.ComposeSourceDomain{}, errSourceCaptureRequest
	}
	return recordbackup.ComposeSourceDomain{ID: d.ID, SystemIdentifier: d.SystemIdentifier, DatabaseOID: d.DatabaseOID, DatabaseName: d.DatabaseName, Epoch: int64(d.Epoch)}, nil
}

func sourceCaptureHash(value string) ([32]byte, error) {
	var sum [32]byte
	if !sourceCaptureHashPattern.MatchString(value) {
		return sum, errSourceCaptureJournal
	}
	data, err := hex.DecodeString(value)
	if err != nil {
		return sum, errSourceCaptureJournal
	}
	copy(sum[:], data)
	return sum, nil
}

func sourceCaptureFenceMatches(request sourceCaptureRequest, fence deploy.SourceBackupFence) bool {
	return fence.RecoveryID == request.CaptureID && fence.DatabaseContainerID == request.DatabaseContainerID &&
		fence.Application == request.Application.domain() && fence.Witness == request.Witness.domain() && fence.StoppedWriterDigest != [32]byte{}
}

func sourceCaptureSealMatches(request sourceCaptureRequest, intent sourceCaptureIntent, baseline sourceCaptureBaseline, fence deploy.SourceBackupFence, seal sourceCaptureSeal) bool {
	app, err := sourceCaptureBundleDomain(request.Application)
	if err != nil {
		return false
	}
	witness, err := sourceCaptureBundleDomain(request.Witness)
	if err != nil {
		return false
	}
	summary := seal.Summary
	return seal.Version == 1 && seal.CaptureID == request.CaptureID && seal.RequestSHA256 == intent.RequestSHA256 &&
		seal.Archive == intent.Archive && filepath.Dir(seal.Pending) == filepath.Dir(seal.Archive) &&
		strings.HasPrefix(filepath.Base(seal.Pending), ".houfeng-bundle-") && seal.Pending != seal.Archive &&
		sourceCaptureHashPattern.MatchString(seal.ManifestSHA256) && sourceCaptureHashPattern.MatchString(seal.CiphertextSHA256) &&
		summary.Bundle.ManifestSHA256 == seal.ManifestSHA256 && summary.CiphertextSHA256 == seal.CiphertextSHA256 &&
		summary.Bundle.Identity == baseline.Identity && summary.Source.CaptureID == request.CaptureID &&
		summary.Source.Purpose == request.Purpose && summary.Source.PredecessorGeneration == 1 &&
		summary.Source.Application == app && summary.Source.Witness == witness &&
		summary.Source.StoppedWriterProofSHA256 == hex.EncodeToString(fence.StoppedWriterDigest[:]) &&
		sourceCaptureHashPattern.MatchString(summary.Source.RecoveryInventorySHA256)
}

// The caller holds the source fence through journal publication, full
// ciphertext readback and (for a final transfer) W2 registration/readback.
func sourceCapturePublish(ctx context.Context, request sourceCaptureRequest, intent sourceCaptureIntent, baseline sourceCaptureBaseline, fence deploy.SourceBackupFence, journal *sourceCaptureJournal, stage sourceCaptureStage, inventory string, coverage recordbackup.ComposeAgentCoverage, replay *sourceCaptureSeal, recipient string) (recordbackup.ComposeSourceBundleSummary, error) {
	var empty recordbackup.ComposeSourceBundleSummary
	if !sourceCaptureFenceMatches(request, fence) {
		return empty, errors.New("source fence identity changed")
	}
	var seal sourceCaptureSeal
	if replay != nil {
		seal = *replay
		if !sourceCaptureSealMatches(request, intent, baseline, fence, seal) {
			return empty, errSourceCaptureJournal
		}
		if err := recordbackup.ResumeComposeSourceCiphertext(ctx, seal.Pending, seal.Archive, seal.CiphertextSHA256); err != nil {
			return empty, err
		}
	} else {
		app, err := sourceCaptureBundleDomain(request.Application)
		if err != nil {
			return empty, err
		}
		witness, err := sourceCaptureBundleDomain(request.Witness)
		if err != nil || !sourceCaptureHashPattern.MatchString(inventory) {
			return empty, errSourceCaptureJournal
		}
		metadata := recordbackup.ComposeSourceBundleMetadata{CaptureID: request.CaptureID, Purpose: request.Purpose, PredecessorGeneration: 1, Application: app, Witness: witness, StoppedWriterProofSHA256: hex.EncodeToString(fence.StoppedWriterDigest[:]), RecoveryInventorySHA256: inventory}
		_, err = recordbackup.SealComposeSourceBundleForCapture(ctx, stage.root, intent.Archive, recipient, baseline.Identity, metadata, func(summary recordbackup.ComposeSourceBundleSummary, pending string) error {
			seal = sourceCaptureSeal{Version: 1, CaptureID: request.CaptureID, RequestSHA256: intent.RequestSHA256, Archive: intent.Archive, Pending: pending, Summary: summary, ManifestSHA256: summary.Bundle.ManifestSHA256, CiphertextSHA256: summary.CiphertextSHA256}
			if !sourceCaptureSealMatches(request, intent, baseline, fence, seal) {
				return errSourceCaptureJournal
			}
			return journal.publish(request.CaptureID, "seal", seal)
		}, coverage.OmittedActiveSessions...)
		if err != nil {
			return empty, err
		}
	}
	if err := recordbackup.VerifyComposeSourceCiphertext(ctx, seal.Archive, seal.CiphertextSHA256); err != nil {
		return empty, err
	}
	if request.Purpose == "final_transfer" {
		manifest, err := sourceCaptureHash(seal.ManifestSHA256)
		if err != nil {
			return empty, err
		}
		ciphertext, err := sourceCaptureHash(seal.CiphertextSHA256)
		if err != nil {
			return empty, err
		}
		inventoryDigest, err := sourceCaptureHash(seal.Summary.Source.RecoveryInventorySHA256)
		if err != nil {
			return empty, err
		}
		wanted := sourceretirement.RecoveryCapture{CaptureID: request.CaptureID, Generation: 1, DeploymentID: request.DeploymentID, Witness: fence.Witness, Application: fence.Application, Purpose: request.Purpose, ManifestDigest: manifest, CiphertextDigest: ciphertext, StoppedWriterDigest: fence.StoppedWriterDigest, InventoryDigest: inventoryDigest}
		actual, err := fence.RegisterFinalCapture(ctx, wanted)
		if err != nil || actual.CaptureID != wanted.CaptureID || actual.Generation != wanted.Generation || actual.DeploymentID != wanted.DeploymentID || actual.Witness != wanted.Witness || actual.Application != wanted.Application || actual.Purpose != wanted.Purpose || actual.ManifestDigest != wanted.ManifestDigest || actual.CiphertextDigest != wanted.CiphertextDigest || actual.StoppedWriterDigest != wanted.StoppedWriterDigest || actual.InventoryDigest != wanted.InventoryDigest {
			return empty, errors.New("source witness cutpoint registration differs or is uncertain")
		}
	}
	return seal.Summary, nil
}
