//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"houfeng/internal/center/deploy"
	"houfeng/internal/center/recordbirth"
)

const sourceCaptureExpectationFile = "source-expectation.json"

type sourceCaptureSnapshotExpectation struct {
	Version              int                 `json:"version"`
	DeploymentID         string              `json:"deployment_id"`
	Application          sourceCaptureDomain `json:"application"`
	Witness              sourceCaptureDomain `json:"witness"`
	EnrollmentRecoveryID string              `json:"enrollment_recovery_id"`
	BirthExpectation     string              `json:"birth_expectation"`
	Purpose              string              `json:"purpose"`
}

type sourceCaptureSnapshotResult struct {
	InventorySHA256 string `json:"inventory_sha256"`
}

func sourceCaptureVerifyControllerImage(ctx context.Context, image, platform string) error {
	actual, err := imageID(ctx, image)
	if err != nil || actual != image {
		return errors.New("source capture controller image is unavailable")
	}
	gotPlatform, err := docker(ctx, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", image)
	if err != nil || strings.TrimSpace(string(gotPlatform)) != platform {
		return errors.New("source capture controller platform differs")
	}
	digest, err := recordbirth.DigestExecutable("/proc/self/exe")
	if err != nil {
		return errors.New("source capture controller identity unavailable")
	}
	data, err := docker(ctx, "run", "--rm", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--entrypoint=sha256sum", image, "/usr/local/bin/houfeng-backup")
	fields := strings.Fields(string(data))
	if err != nil || len(fields) != 2 || fields[0] != hex.EncodeToString(digest[:]) {
		return errors.New("source capture controller image differs")
	}
	return nil
}

// The worker verifies the staged physical namespace and the APP obligation
// inventory against the same exported database snapshot used by pg_dump.
func sourceCaptureVerifySnapshot(ctx context.Context, request sourceCaptureRequest, source captureSource, stage, snapshot, network string) (string, error) {
	if !captureSnapshotPattern.MatchString(snapshot) || network == "" {
		return "", errors.New("invalid source capture snapshot or network")
	}
	expectation := sourceCaptureSnapshotExpectation{Version: 1, DeploymentID: request.DeploymentID, Application: request.Application, Witness: request.Witness, EnrollmentRecoveryID: request.EnrollmentRecoveryID, BirthExpectation: request.BirthExpectation, Purpose: request.Purpose}
	wire, err := json.Marshal(expectation)
	if err != nil {
		return "", err
	}
	wire = append(wire, '\n')
	snapshotPath := filepath.Join(stage, "snapshot")
	expectationPath := filepath.Join(stage, "deployment", sourceCaptureExpectationFile)
	if err := os.WriteFile(snapshotPath, []byte(snapshot), 0400); err != nil {
		return "", err
	}
	defer os.Remove(snapshotPath)
	if err := os.WriteFile(expectationPath, wire, 0400); err != nil {
		return "", err
	}
	data := filepath.Join(stage, "deployment", "data")
	args := []string{"run", "--rm", "--pull=never", "--network", network, "--user", "0:0", "--cap-drop=ALL", "--cap-add=DAC_OVERRIDE", "--security-opt=no-new-privileges", "--read-only",
		"--mount", restoreDockerMount(filepath.Join(data, "attachments"), "/var/lib/houfeng/attachments", true),
		"--mount", restoreDockerMount(filepath.Join(data, "local-namespace-init"), "/var/lib/houfeng/local-namespace-init", true),
		"--mount", restoreDockerMount(filepath.Join(data, "records-authority"), "/var/lib/houfeng/records-authority", true),
		"--mount", restoreDockerMount(filepath.Join(data, "center-config"), "/var/lib/houfeng/center-config", true),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init"), "/run/houfeng-restore/db-init", true),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "processor"), "/run/houfeng-restore/processor", true),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "local-namespace-init"), "/run/houfeng-restore/local-namespace-init", true),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init", "houfeng_migrator_password"), "/run/secrets/houfeng_migrator_password", true),
		"--mount", restoreDockerMount(snapshotPath, "/run/houfeng-restore/snapshot", true),
		"--mount", restoreDockerMount(expectationPath, "/run/houfeng-restore/source-expectation.json", true),
		"--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", request.ControllerImageID, "deploy-verify-source-backup-local-namespace", "--scope", "compose"}
	body, err := captureLimitedDocker(ctx, 4096, args...)
	if err != nil {
		return "", errors.New("source backup snapshot readback failed")
	}
	if bytes.Equal(body, []byte("{\"eligibility\":\"blocked\"}\n")) {
		return "", deploy.ErrSourceBackupEligibilityBlocked
	}
	var result sourceCaptureSnapshotResult
	if json.Unmarshal(body, &result) != nil || !sourceCaptureHashPattern.MatchString(result.InventorySHA256) {
		return "", errors.New("invalid source backup inventory readback")
	}
	canonical, err := json.Marshal(result)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) {
		return "", errors.New("noncanonical source backup inventory readback")
	}
	return result.InventorySHA256, nil
}
