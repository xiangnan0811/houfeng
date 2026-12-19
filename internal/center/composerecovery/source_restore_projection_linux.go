//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/recoveryfs"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store/migrate"
)

func sourceRestoreBeginJSON(p sourceRestorePrepared, capture sourceretirement.RecoveryCapture, endpoint [32]byte) ([]byte, error) {
	if !p.validIdentity() {
		return nil, errSourceRestore
	}
	return json.Marshal(struct {
		RecoveryID              string                           `json:"recovery_id"`
		DeploymentID            string                           `json:"deployment_id"`
		CaptureID               string                           `json:"capture_id"`
		CapturePurpose          string                           `json:"capture_purpose"`
		PreviousGeneration      uint64                           `json:"previous_generation"`
		Generation              uint64                           `json:"generation"`
		PreviousApplication     recordbackup.ComposeSourceDomain `json:"previous_application"`
		TargetApplication       recordbackup.ComposeSourceDomain `json:"target_application"`
		Witness                 recordbackup.ComposeSourceDomain `json:"witness"`
		EndpointDigest          string                           `json:"endpoint_digest"`
		ArchiveManifestDigest   string                           `json:"archive_manifest_digest"`
		ArchiveCiphertextDigest string                           `json:"archive_ciphertext_digest"`
		StoppedWriterDigest     string                           `json:"stopped_writer_digest"`
		InventoryDigest         string                           `json:"inventory_digest"`
		PreviousManifestDigest  string                           `json:"previous_manifest_digest"`
		PrepareHighWater        uint64                           `json:"prepare_high_water"`
		PrepareCount            uint64                           `json:"prepare_count"`
		PrepareDigest           string                           `json:"prepare_digest"`
		TerminalSequence        uint64                           `json:"terminal_sequence"`
		TerminalHash            string                           `json:"terminal_hash"`
	}{
		RecoveryID: p.RecoveryID, DeploymentID: capture.DeploymentID, CaptureID: capture.CaptureID, CapturePurpose: capture.Purpose,
		PreviousGeneration: capture.Generation, Generation: capture.Generation + 1,
		PreviousApplication: p.Summary.Source.Application, TargetApplication: p.Application, Witness: p.Summary.Source.Witness,
		EndpointDigest: hex.EncodeToString(endpoint[:]), ArchiveManifestDigest: hex.EncodeToString(capture.ManifestDigest[:]),
		ArchiveCiphertextDigest: hex.EncodeToString(capture.CiphertextDigest[:]), StoppedWriterDigest: hex.EncodeToString(capture.StoppedWriterDigest[:]),
		InventoryDigest: hex.EncodeToString(capture.InventoryDigest[:]), PreviousManifestDigest: hex.EncodeToString(p.Manifest[:]),
		PrepareHighWater: capture.PrepareHighWater, PrepareCount: capture.PrepareCount, PrepareDigest: hex.EncodeToString(capture.PrepareDigest[:]),
		TerminalSequence: capture.TerminalSequence, TerminalHash: hex.EncodeToString(capture.TerminalHash[:]),
	})
}

func sourceRestoreProjectC85(ctx context.Context, conn *pgx.Conn, p sourceRestorePrepared, begin []byte) (migrate.AppACLManifestPersistedV1, error) {
	var none migrate.AppACLManifestPersistedV1
	config, err := pgxpool.ParseConfig(conn.Config().ConnString())
	if err != nil {
		return none, errSourceRestore
	}
	config.ConnConfig = conn.Config().Copy()
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return none, errSourceRestore
	}
	defer pool.Close()
	manifest, err := migrate.ConvergeSourceRecoveryC85(ctx, pool, p.Manifest)
	if err != nil {
		return none, err
	}
	if _, err := conn.Exec(ctx, `select record_platform_internal.source_compose_recovery_begin($1::jsonb)`, begin); err != nil {
		return none, errSourceRestore
	}
	return manifest, nil
}

func sourceRestoreWithPreparedDB(ctx context.Context, p sourceRestorePrepared, run func(*pgx.Conn) error) error {
	watchdog, err := restoreStartWatchdog(p.DatabaseID, p.OperationID)
	if err != nil {
		return errSourceRestore
	}
	defer watchdog.stop()
	if err := restoreWaitDatabase(ctx, p.DatabaseID); err != nil {
		return errSourceRestore
	}
	conn, err := sourceRestoreConnection(ctx, p)
	if err != nil {
		return err
	}
	actual, err := sourceRestorePhysical(ctx, conn, p)
	if err == nil && actual != p.Application {
		err = errSourceRestore
	}
	if err == nil {
		err = run(conn)
	}
	conn.Close(context.Background())
	if stopErr := watchdog.stop(); err == nil && stopErr != nil {
		return errSourceRestore
	}
	return err
}

type sourceRestoreInventoryExpectation struct {
	TargetApplication         recordbackup.ComposeSourceDomain `json:"target_application"`
	PredecessorManifestSHA256 string                           `json:"predecessor_manifest_sha256"`
	InventorySHA256           string                           `json:"inventory_sha256"`
	Btrfs                     recoveryfs.Binding               `json:"btrfs,omitzero"`
	Device                    uint64                           `json:"device,omitempty"`
	RootInode                 uint64                           `json:"root_inode,omitempty"`
}

func sourceRestoreInventoryTarget(p sourceRestorePrepared) sourceRestoreInventoryExpectation {
	return sourceRestoreInventoryExpectation{
		TargetApplication: p.Application, PredecessorManifestSHA256: hex.EncodeToString(p.Manifest[:]),
		InventorySHA256: p.Summary.Source.RecoveryInventorySHA256,
		Btrfs:           p.Btrfs.Binding, Device: p.Btrfs.Device, RootInode: p.Btrfs.AttachmentsInode,
	}
}

func sourceRestoreCheckInventory(ctx context.Context, p sourceRestorePrepared) error {
	if p.checkBtrfsRoots(p.deployment()) != nil {
		return errSourceRestore
	}
	expected := sourceRestoreInventoryTarget(p)
	if err := restoreWriteJSON(p.directory(), "source-target.json", expected, 0400); err != nil {
		return errSourceRestore
	}
	data := filepath.Join(p.deployment(), "data")
	args := []string{"run", "--rm", "--pull=never", "--network", p.NetworkID, "--user", "0:0", "--cap-drop=ALL", "--cap-add=DAC_OVERRIDE", "--security-opt=no-new-privileges", "--read-only"}
	for _, name := range []string{"attachments", "local-namespace-init", "records-authority", "center-config"} {
		args = append(args, "--mount", restoreDockerMount(filepath.Join(data, name), "/var/lib/houfeng/"+name, true))
	}
	args = append(args,
		"--mount", restoreDockerMount(filepath.Join(p.deployment(), sourceCaptureExpectationFile), "/run/houfeng-restore/source-expectation.json", true),
		"--mount", restoreDockerMount(filepath.Join(p.directory(), "source-target.json"), "/run/houfeng-restore/source-target.json", true),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init", "houfeng_migrator_password"), "/run/secrets/houfeng_migrator_password", true),
		"--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", p.TargetImage,
		"deploy-verify-restored-source-backup-local-namespace", "--scope", "compose")
	out, err := captureLimitedDocker(ctx, 4096, args...)
	if err != nil {
		return errSourceRestore
	}
	var result struct {
		InventorySHA256 string `json:"inventory_sha256"`
	}
	if json.Unmarshal(out, &result) != nil || result.InventorySHA256 != expected.InventorySHA256 {
		return errSourceRestore
	}
	canonical, err := json.Marshal(result)
	if err != nil || !bytes.Equal(out, append(canonical, '\n')) {
		return errSourceRestore
	}
	return nil
}

func readSourceRestorePreparedNotice(path string) (sourceRestorePrepared, error) {
	var prepared sourceRestorePrepared
	body, err := readPrivateRecoveryFile(path, 1<<20)
	if err != nil || json.Unmarshal(body, &prepared) != nil {
		return prepared, errSourceRestore
	}
	canonical, err := json.Marshal(prepared)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) || !prepared.validIdentity() {
		return sourceRestorePrepared{}, errSourceRestore
	}
	return prepared, nil
}

func sourceRestoreFilePresent(file string) (bool, error) {
	_, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
