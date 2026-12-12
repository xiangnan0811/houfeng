//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/store/migrate"
)

const (
	restoreForwardSourceContract  = "3b59f3290149d94d4e931ee248bfb3c5052c4bfb076f6918f9a7c7641936eb29"
	restoreForwardTargetContract  = "f239a260c408be4ab5af4e92441e2b84aacfe80cb02ff8d7c3aa18c3b5a38147"
	restoreHistoricalC85Contract  = "ff0757330ef038006d6ddbc89365eed59ce98d5084a546128faa5620a2e258cf"
	restoreForwardSelectionPath   = "/run/houfeng-restore/forward-selection.json"
	restoreForwardPasswordPath    = "/run/houfeng-restore/db-init/houfeng_migrator_password"
	restoreForwardAuthority       = "/var/lib/houfeng/records-authority"
	restoreForwardLaunchDirectory = "/var/lib/houfeng/center-config"
)

// RestoreForwardSelection is the host-sealed identity of the only supported
// cross-image restore edge. Its JSON is canonical declared-field order.
type RestoreForwardSelection struct {
	Version               int    `json:"version"`
	OperationID           string `json:"operation_id"`
	ManifestSHA256        string `json:"manifest_sha256"`
	DeploymentID          string `json:"deployment_id"`
	Platform              string `json:"platform"`
	SourceImageID         string `json:"source_image_id"`
	TargetImageID         string `json:"target_image_id"`
	SourceCenterSHA256    string `json:"source_center_sha256"`
	SourceProcessorSHA256 string `json:"source_processor_sha256"`
}

// ValidateRestoreForwardContracts admits only the released C83 contract and
// this C84 contract, both in the ordinary canonical probe wire format.
func ValidateRestoreForwardContracts(source, target []byte) error {
	s, err := ordinaryDecodeTargetContract(source)
	if err != nil || s.SchemaVersion != 83 || s.SourceIdentitySHA256 != restoreForwardSourceContract {
		return errors.New("unsupported forward restore source contract")
	}
	t, err := ordinaryDecodeTargetContract(target)
	if err != nil || t.SchemaVersion != 84 || t.SourceIdentitySHA256 != restoreForwardTargetContract {
		return errors.New("unsupported forward restore target contract")
	}
	return nil
}

// ValidateRestoreHistoricalContract identifies only canonical compiler contracts
// already supported by ordinary restore. C83 is retained for matching controllers.
func ValidateRestoreHistoricalContract(body []byte) (uint64, error) {
	contract, err := ordinaryDecodeTargetContract(body)
	if err != nil {
		return 0, errors.New("invalid historical restore contract")
	}
	switch contract.SchemaVersion {
	case 83:
		if contract.SourceIdentitySHA256 == restoreForwardSourceContract {
			return 83, nil
		}
	case 84:
		if contract.SourceIdentitySHA256 == restoreForwardTargetContract {
			return 84, nil
		}
	case 85:
		if contract.SourceIdentitySHA256 == restoreHistoricalC85Contract {
			return 85, nil
		}
	}
	return 0, errors.New("unsupported historical restore contract")
}

func restoreForwardHex(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func restoreForwardReadSelection() (RestoreForwardSelection, error) {
	var selection RestoreForwardSelection
	fd, err := unix.Openat2(unix.AT_FDCWD, restoreForwardSelectionPath, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return selection, err
	}
	file := os.NewFile(uintptr(fd), "forward-selection")
	defer file.Close()
	var before, after unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&07777 != 0440 || before.Uid != 0 || before.Gid != 10002 || before.Nlink != 1 || before.Size <= 0 || before.Size > 4096 {
		return selection, errors.New("invalid forward selection metadata")
	}
	body, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || int64(len(body)) != before.Size || unix.Fstat(fd, &after) != nil || !sameComposeNamespaceFile(before, after) || json.Unmarshal(body, &selection) != nil {
		return selection, errors.New("invalid forward selection")
	}
	canonical, err := json.Marshal(selection)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) || selection.Version != 1 || !validComposeNamespaceUUID(selection.OperationID) || !restoreForwardHex(selection.ManifestSHA256) || !strings.HasPrefix(selection.DeploymentID, "dp-") || !restoreForwardHex(strings.TrimPrefix(selection.DeploymentID, "dp-")) || selection.Platform != "linux/"+runtime.GOARCH || !strings.HasPrefix(selection.SourceImageID, "sha256:") || !restoreForwardHex(strings.TrimPrefix(selection.SourceImageID, "sha256:")) || !strings.HasPrefix(selection.TargetImageID, "sha256:") || !restoreForwardHex(strings.TrimPrefix(selection.TargetImageID, "sha256:")) || selection.SourceImageID == selection.TargetImageID || !restoreForwardHex(selection.SourceCenterSHA256) || !restoreForwardHex(selection.SourceProcessorSHA256) {
		return selection, errors.New("invalid forward selection identity")
	}
	return selection, nil
}

// AdvanceRestoredComposeLocalNamespace performs the isolated C83 to C84 APP
// transition after the released source participant has rebound the namespace.
func AdvanceRestoredComposeLocalNamespace(ctx context.Context) error {
	if ctx == nil || os.Getuid() != 10002 || os.Geteuid() != 10002 || os.Getgid() != 10002 || os.Getegid() != 10002 {
		return errors.New("forward restore requires the Compose launch publisher identity")
	}
	groups, err := os.Getgroups()
	if err != nil {
		return err
	}
	hasLaunchGroup := false
	for _, group := range groups {
		if group == 10001 {
			hasLaunchGroup = true
		}
	}
	if !hasLaunchGroup {
		return errors.New("forward restore requires the Compose launch group")
	}
	selection, err := restoreForwardReadSelection()
	if err != nil {
		return err
	}
	return WithOrdinaryComposeGuard(ctx, "", true, func() error { return restoreForwardTransition(ctx, selection) })
}

func restoreForwardTransition(ctx context.Context, selection RestoreForwardSelection) error {
	state, err := recordauthority.LoadComposeState(restoreForwardAuthority)
	if err != nil || string(state.DeploymentID) != selection.DeploymentID || state.MembershipVersion != 2 || state.MembershipRotation == nil || recordauthority.VerifyActivationReceipt(restoreForwardAuthority, state) != nil || recordauthority.VerifyMembershipRotationReceipt(restoreForwardAuthority, state) != nil {
		return errors.New("forward restore authority mismatch")
	}
	published, err := os.ReadFile(filepath.Join(restoreForwardLaunchDirectory, "deployment-id"))
	if err != nil || string(published) != selection.DeploymentID+"\n" {
		return errors.New("forward restore deployment mismatch")
	}
	activation, err := state.ActivationCommand.MarshalBinary()
	if err != nil {
		return err
	}
	rotation, err := state.MembershipRotation.MarshalBinary()
	if err != nil {
		return err
	}
	current, err := ordinaryCurrentTargetContract()
	if err != nil || current.SchemaVersion != 84 || current.SourceIdentitySHA256 != restoreForwardTargetContract {
		return errors.New("forward restore target contract mismatch")
	}
	password, err := composeRestoreReadFile(restoreForwardPasswordPath, 10002, 0400, 4096)
	if err != nil || !validComposePassword(string(password)) {
		clear(password)
		return errors.New("forward restore migrator credential unavailable")
	}
	defer clear(password)
	pool, err := openComposePostgres(ctx, composePostgresEndpoint{Host: composeDatabaseHost, Port: composeDatabasePort, Database: composeDatabaseName, Role: composeMigratorRole, Password: string(password)})
	if err != nil {
		return fmt.Errorf("forward restore database: %w", err)
	}
	defer pool.Close()
	old, predecessor, err := restoreForwardPreflight(ctx, pool, selection, activation, rotation)
	if err != nil {
		return err
	}
	target, err := expectedComposeBirthLaunch(ctx, pool, state, nil, normalComposeExecutablePaths())
	if err != nil {
		return errors.New("forward restore target launch mismatch")
	}
	var intent ordinaryUpgradeIntent
	intent.Predecessor.RegistryRevision = old.revision
	intent.Predecessor.RegistryManifestSHA256 = hex.EncodeToString(predecessor[:])
	intent.Predecessor.CenterLaunch, intent.Predecessor.ProcessorLaunch = old.centerBytes, old.processorBytes
	if err := ordinaryCloseExactLaunch(ctx, pool, intent); err != nil {
		return fmt.Errorf("forward restore close launch: %w", err)
	}
	registry, manifest, head, err := ordinaryParticipantRegistry(ctx, pool, false)
	if err != nil || registry == nil || registry.opened || !ordinaryParticipantRegistryExpected(registry, manifest, head, intent) || manifest != head {
		return errors.New("forward restore closed launch mismatch")
	}
	result, err := migrate.ConvergeAppACLCurrent(ctx, pool, composeRuntimeRole, composeAdminRole, composeDeletionWorkerRole)
	if err != nil {
		return fmt.Errorf("forward restore convergence: %w", err)
	}
	if result.PreviousManifestDigest != predecessor || !bytes.Equal(result.CanonicalMigrationSet, current.CanonicalMigrationSet) || !bytes.Equal(result.CanonicalPrivilegeSet, current.CanonicalPrivilegeSet) {
		return errors.New("forward restore successor manifest mismatch")
	}
	// Recheck the ordinary-only scope after convergence; the old launch remains
	// closed, so the open-only qualification is performed before the close.
	var scopeOK bool
	if err := pool.QueryRow(ctx, `select not exists(select 1 from public.source_authority_admission) and not exists(select 1 from record_platform_internal.record_birth_lineage) and not exists(select 1 from public.record_platform_domain_identity)`).Scan(&scopeOK); err != nil || !scopeOK {
		return errors.New("forward restore scope changed")
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: composeRuntimeRole, PlatformAdmin: composeAdminRole, DeletionWorker: composeDeletionWorkerRole, Migrator: composeMigratorRole}
	receipt, err := migrate.ProjectOrdinaryComposeMembershipV2(ctx, pool, roles, activation, rotation, predecessor)
	expectedReceipt := recordplatform.ProjectionCASReceiptDigestV1(rotation)
	if err != nil || !bytes.Equal(receipt, expectedReceipt[:]) || recordauthority.VerifyMembershipRotationReceipt(restoreForwardAuthority, state) != nil {
		return errors.New("forward restore projection receipt mismatch")
	}
	var revision int64
	if err := pool.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,$5::bigint)`, target.centerBytes, target.processorBytes, composeRuntimeRole, composeDeletionWorkerRole, old.revision).Scan(&revision); err != nil || revision != old.revision+1 {
		return errors.New("forward restore launch staging failed")
	}
	registry, manifest, head, err = ordinaryParticipantRegistry(ctx, pool, false)
	if err != nil || registry == nil || registry.opened || registry.revision != revision || registry.runtimeRole != composeRuntimeRole || registry.workerRole != composeDeletionWorkerRole || manifest != head || head != hex.EncodeToString(result.ManifestDigest[:]) || !bytes.Equal(registry.centerBytes, target.centerBytes) || !bytes.Equal(registry.processorBytes, target.processorBytes) {
		return errors.New("forward restore staged launch mismatch")
	}
	if err := replaceOrdinaryComposeBirthLaunchPair(restoreForwardLaunchDirectory, old, target); err != nil {
		return fmt.Errorf("forward restore publish launch: %w", err)
	}
	observed, err := inspectPublishedComposeBirthLaunch(ctx, pool, state, nil, restoreForwardLaunchDirectory, false, normalComposeExecutablePaths())
	if err != nil || observed.revision != revision || !bytes.Equal(observed.centerBytes, target.centerBytes) || !bytes.Equal(observed.processorBytes, target.processorBytes) {
		return errors.New("forward restore closed launch readback failed")
	}
	if _, err := pool.Exec(ctx, `select record_platform_internal.record_birth_launch_open($1::bigint)`, revision); err != nil {
		return fmt.Errorf("forward restore open launch: %w", err)
	}
	observed, err = inspectPublishedComposeBirthLaunch(ctx, pool, state, nil, restoreForwardLaunchDirectory, true, normalComposeExecutablePaths())
	if err != nil || observed.revision != revision || !bytes.Equal(observed.centerBytes, target.centerBytes) || !bytes.Equal(observed.processorBytes, target.processorBytes) {
		return errors.New("forward restore open launch readback failed")
	}
	return nil
}

func restoreForwardPreflight(ctx context.Context, pool *pgxpool.Pool, selection RestoreForwardSelection, activation, rotation []byte) (composeBirthLaunchPair, [32]byte, error) {
	var empty composeBirthLaunchPair
	var head [32]byte
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return empty, head, err
	}
	defer tx.Rollback(context.Background())
	snapshot, err := migrate.ReadOrdinaryComposeAppACLSnapshotInTransaction(ctx, tx)
	if err != nil || !snapshot.LegacyC83 || snapshot.Manifest.Head == nil || len(snapshot.Manifest.Manifests) == 0 {
		return empty, head, errors.New("forward restore source catalog mismatch")
	}
	latest := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1]
	if ordinaryContractDigest(latest.CanonicalMigrationSet, latest.CanonicalPrivilegeSet) != restoreForwardSourceContract {
		return empty, head, errors.New("forward restore source contract mismatch")
	}
	head = snapshot.Manifest.Head.ManifestDigest
	if err := composeRestoreQualify(ctx, tx, composeRestoreIntent{DeploymentID: selection.DeploymentID}); err != nil {
		return empty, head, err
	}
	var registry composeBirthLaunchRegistry
	var manifest []byte
	if err := tx.QueryRow(ctx, `select revision,opened,runtime_principal::text,worker_principal::text,center_binding,processor_binding,manifest_digest from record_platform_internal.record_birth_launch_state where singleton`).Scan(&registry.revision, &registry.opened, &registry.runtimeRole, &registry.workerRole, &registry.centerBytes, &registry.processorBytes, &manifest); err != nil || registry.revision <= 0 || !registry.opened || registry.runtimeRole != composeRuntimeRole || registry.workerRole != composeDeletionWorkerRole || !bytes.Equal(manifest, head[:]) {
		return empty, head, errors.New("forward restore source launch mismatch")
	}
	center, e1 := recordbirth.DecodeLaunchBinding(registry.centerBytes)
	processor, e2 := recordbirth.DecodeLaunchBinding(registry.processorBytes)
	old, e3 := encodeComposeBirthLaunchPair(center, processor)
	if e1 != nil || e2 != nil || e3 != nil || !bytes.Equal(old.centerBytes, registry.centerBytes) || !bytes.Equal(old.processorBytes, registry.processorBytes) || hex.EncodeToString(center.BinaryDigest[:]) != selection.SourceCenterSHA256 || hex.EncodeToString(processor.BinaryDigest[:]) != selection.SourceProcessorSHA256 {
		return empty, head, errors.New("forward restore source executable mismatch")
	}
	activationCommand, err := recordplatform.ParseContractActivationProjectionCommandV1(activation)
	if err != nil || activationCommand.DeploymentID != selection.DeploymentID {
		return empty, head, errors.New("forward restore source activation mismatch")
	}
	expectedCenter := recordbirth.LaunchBinding{ProtocolVersion: 1, ProcessKind: "center", DeploymentID: selection.DeploymentID, ActivationBundleDigest: activationCommand.ActivationBundleDigest, BinaryDigest: center.BinaryDigest}
	expectedProcessor := expectedCenter
	expectedProcessor.ProcessKind, expectedProcessor.BinaryDigest = "content-processor", processor.BinaryDigest
	if center != expectedCenter || processor != expectedProcessor {
		return empty, head, errors.New("forward restore source launch identity mismatch")
	}
	old.revision = registry.revision
	var proof ordinaryUpgradeIntent
	proof.Predecessor.RegistryRevision = old.revision
	proof.Target.ActivationCommand, proof.Target.RotationCommand = activation, rotation
	proof.Target.CenterLaunch, proof.Target.ProcessorLaunch = old.centerBytes, old.processorBytes
	contract := ordinaryTargetContract{SchemaVersion: 83, CanonicalMigrationSet: latest.CanonicalMigrationSet, CanonicalPrivilegeSet: latest.CanonicalPrivilegeSet}
	if err := ordinaryVerifyAppliedProjection(ctx, tx, proof, contract, false, false); err != nil {
		return empty, head, fmt.Errorf("forward restore source projection: %w", err)
	}
	namespace, err := composeRestoreLoadNamespace(ctx, tx, composeNamespaceRoot)
	if err != nil {
		return empty, head, err
	}
	if err := composeRestoreClassify(ctx, tx, namespace); err != nil {
		return empty, head, err
	}
	if err := tx.Commit(ctx); err != nil {
		return empty, head, err
	}
	return old, head, nil
}
