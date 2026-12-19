//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
)

const sourceRecoveryFilesInput = "/run/houfeng/source-restore-files/input.json"

var errSourceRecoveryFiles = errors.New("source recovery file publication rejected")

// SourceRecoveryFilesInput is a private, bounded input supplied by the restore
// coordinator after it has verified the closed C85 launch registry.
type SourceRecoveryFilesInput struct {
	Version           int                                              `json:"version"`
	ReaderURL         string                                           `json:"reader_url"`
	PreviousCenter    []byte                                           `json:"previous_center"`
	PreviousProcessor []byte                                           `json:"previous_processor"`
	Center            []byte                                           `json:"center"`
	Processor         []byte                                           `json:"processor"`
	Binding           recordauthority.ComposeRecoveryCredentialBinding `json:"binding"`
	AuthorityPassword string                                           `json:"authority_password"`
}

func sourceRecoveryFilesPair(center, processor []byte) (composeBirthLaunchPair, error) {
	c, err := recordbirth.DecodeLaunchBinding(center)
	if err != nil {
		return composeBirthLaunchPair{}, errSourceRecoveryFiles
	}
	p, err := recordbirth.DecodeLaunchBinding(processor)
	if err != nil || c.ProcessKind != "center" || p.ProcessKind != "content-processor" {
		return composeBirthLaunchPair{}, errSourceRecoveryFiles
	}
	common := p
	common.ProcessKind, common.BinaryDigest = c.ProcessKind, c.BinaryDigest
	if common != c {
		return composeBirthLaunchPair{}, errSourceRecoveryFiles
	}
	pair, err := encodeComposeBirthLaunchPair(c, p)
	if err != nil || !bytes.Equal(pair.centerBytes, center) || !bytes.Equal(pair.processorBytes, processor) {
		return composeBirthLaunchPair{}, errSourceRecoveryFiles
	}
	return pair, nil
}

// RunSourceRestoreFiles is a fixed-path restore participant. UID 10002 publishes
// the private control state and launch pair; root publishes the runtime reader.
// Both invocations receive exactly the same protected input file.
func RunSourceRestoreFiles(ctx context.Context) error {
	if ctx == nil || os.Getuid() != os.Geteuid() || (os.Getuid() != 0 && os.Getuid() != composeLaunchPublisherUID) {
		return errSourceRecoveryFiles
	}
	body, err := composeRestoreReadFile(sourceRecoveryFilesInput, composeLaunchPublisherUID, 0400, 128<<10)
	if err != nil {
		return errSourceRecoveryFiles
	}
	defer clear(body)
	var input SourceRecoveryFilesInput
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil {
		return errSourceRecoveryFiles
	}
	canonical, err := json.Marshal(input)
	if err != nil || !bytes.Equal(body, canonical) || input.Version != 1 {
		return errSourceRecoveryFiles
	}
	defer clear(canonical)
	old, err := sourceRecoveryFilesPair(input.PreviousCenter, input.PreviousProcessor)
	if err != nil {
		return errSourceRecoveryFiles
	}
	target, err := sourceRecoveryFilesPair(input.Center, input.Processor)
	if err != nil || old.center.BirthInstalled || target.center.BirthInstalled || old.center.DeploymentID != target.center.DeploymentID || old.center.SourceGeneration+1 != input.Binding.Generation || target.center.SourceGeneration != input.Binding.Generation || old.center.Witness != input.Binding.Witness || target.center.Witness != input.Binding.Witness {
		return errSourceRecoveryFiles
	}
	if os.Getuid() == 0 {
		var evidence SourceActivationEvidence
		evidence.Request.WorkingDirectory = "/work"
		evidence.ReaderURL, evidence.WitnessIdentity = input.ReaderURL, input.Binding.Witness
		if sourceActivationStageReader(evidence) != nil || sourceActivationVerifyReader(evidence) != nil {
			return errSourceRecoveryFiles
		}
		return nil
	}
	config, err := provisionSourceMaintenanceConfig(SourceMaintenanceConfigPath, input.Binding.Witness, input.ReaderURL, true)
	if err != nil {
		return errSourceRecoveryFiles
	}
	if err := WithMaintenanceGuard(ctx, config.GuardDirectory, config.GuardIdentity, true, func() error {
		observed, err := LoadSourceMaintenanceConfig(SourceMaintenanceConfigPath)
		if err != nil || observed != config {
			return errSourceRecoveryFiles
		}
		const authority = "/var/lib/houfeng/records-authority"
		state, err := recordauthority.LoadComposeState(authority)
		if err != nil || string(state.DeploymentID) != target.center.DeploymentID {
			return errSourceRecoveryFiles
		}
		if recordauthority.PersistComposeRecoveryCredential(authority, input.Binding, input.AuthorityPassword) != nil {
			return errSourceRecoveryFiles
		}
		state, err = recordauthority.LoadComposeState(authority)
		if err != nil {
			return errSourceRecoveryFiles
		}
		binding, ok := state.RecoveryCredentialBinding()
		if !ok || binding != input.Binding || state.DatabasePassword() != input.AuthorityPassword {
			return errSourceRecoveryFiles
		}
		if replaceOrdinaryComposeBirthLaunchPair(restoreForwardLaunchDirectory, old, target) != nil {
			return errSourceRecoveryFiles
		}
		_, _, centerTarget, processorTarget, err := sourceLaunchFiles(restoreForwardLaunchDirectory, old, target)
		if err != nil || !centerTarget || !processorTarget {
			return errSourceRecoveryFiles
		}
		return nil
	}); err != nil {
		return errSourceRecoveryFiles
	}
	return nil
}
