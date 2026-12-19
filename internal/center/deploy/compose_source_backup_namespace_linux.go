//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/recoveryfs"
	"houfeng/internal/center/sourceretirement"
)

const sourceBackupExpectationPath = "/run/houfeng-restore/source-expectation.json"

// SourceBackupNamespaceExpectation is supplied by the controller that holds
// the external source guard and has independently measured the APP and W2.
type SourceBackupNamespaceExpectation struct {
	DeploymentID string
	Application  sourceretirement.DomainIdentity
	Witness      sourceretirement.DomainIdentity
}

type sourceNamespaceBackupDomain struct {
	ID               string `json:"id"`
	SystemIdentifier string `json:"system_identifier"`
	DatabaseOID      uint32 `json:"database_oid"`
	DatabaseName     string `json:"database_name"`
	Epoch            uint64 `json:"epoch"`
}

func (d sourceNamespaceBackupDomain) identity() sourceretirement.DomainIdentity {
	return sourceretirement.DomainIdentity{ID: d.ID, SystemIdentifier: d.SystemIdentifier, DatabaseOID: d.DatabaseOID, DatabaseName: d.DatabaseName, Epoch: d.Epoch}
}

type sourceBackupExpectation struct {
	Version              int                         `json:"version"`
	DeploymentID         string                      `json:"deployment_id"`
	Application          sourceNamespaceBackupDomain `json:"application"`
	Witness              sourceNamespaceBackupDomain `json:"witness"`
	EnrollmentRecoveryID string                      `json:"enrollment_recovery_id"`
	BirthExpectation     string                      `json:"birth_expectation"`
	Purpose              string                      `json:"purpose,omitempty"`
}

type sourceBackupRestoreTarget struct {
	TargetApplication         sourceNamespaceBackupDomain `json:"target_application"`
	PredecessorManifestSHA256 string                      `json:"predecessor_manifest_sha256"`
	InventorySHA256           string                      `json:"inventory_sha256"`
	Btrfs                     recoveryfs.Binding          `json:"btrfs,omitzero"`
	Device                    uint64                      `json:"device,omitempty"`
	RootInode                 uint64                      `json:"root_inode,omitempty"`
}

func sourceBackupDigest(value string) ([32]byte, error) {
	var digest [32]byte
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != len(digest) || hex.EncodeToString(decoded) != value {
		return digest, errSourceBackupNamespace
	}
	copy(digest[:], decoded)
	return digest, nil
}

var errSourceBackupNamespace = errors.New("source backup namespace verification failed")

// VerifyComposeSourceBackupLocalNamespace imports the controller's live
// exported snapshot; the controller retains the fence and snapshot exporter.
// The only successful output is the inventory commitment.
func VerifyComposeSourceBackupLocalNamespace(ctx context.Context) error {
	return verifyComposeSourceBackupNamespace(ctx, false)
}

// VerifyComposeRestoredSourceBackupLocalNamespace checks the imported C84
// predecessor and copied files before any recovery or namespace mutation.
func VerifyComposeRestoredSourceBackupLocalNamespace(ctx context.Context) error {
	return verifyComposeSourceBackupNamespace(ctx, true)
}

func verifyComposeSourceBackupNamespace(ctx context.Context, restored bool) error {
	if ctx == nil || os.Getuid() != 0 || os.Geteuid() != 0 {
		return errSourceBackupNamespace
	}
	body, err := composeRestoreReadFile(sourceBackupExpectationPath, 0, 0400, 16384)
	if err != nil {
		return errSourceBackupNamespace
	}
	var expected sourceBackupExpectation
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&expected) != nil || decoder.Decode(new(any)) != io.EOF || expected.Version != 1 || expected.BirthExpectation != "never-installed" || (expected.Purpose != "" && expected.Purpose != "backup" && expected.Purpose != "final_transfer") || expected.DeploymentID == "" || expected.EnrollmentRecoveryID == "" || expected.Application.ID == "" || expected.Witness.ID == "" || expected.Application.ID == expected.Witness.ID || expected.Application.SystemIdentifier == "" || expected.Application.SystemIdentifier == expected.Witness.SystemIdentifier || expected.Application.DatabaseOID == 0 || expected.Witness.DatabaseOID == 0 || expected.Application.DatabaseName != composeDatabaseName || expected.Witness.DatabaseName == "" || expected.Application.Epoch == 0 || expected.Witness.Epoch != 1 {
		return errSourceBackupNamespace
	}
	if restored && expected.Purpose != "final_transfer" {
		return errSourceBackupNamespace
	}
	var snapshot []byte
	var target sourceBackupRestoreTarget
	var manifest, expectedInventory [32]byte
	if restored {
		targetBody, err := composeRestoreReadFile("/run/houfeng-restore/source-target.json", 0, 0400, 16384)
		if err != nil {
			return errSourceBackupNamespace
		}
		decoder := json.NewDecoder(bytes.NewReader(targetBody))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&target) != nil || decoder.Decode(new(any)) != io.EOF || target.TargetApplication.ID != expected.Application.ID || expected.Application.Epoch >= uint64(^uint64(0)>>1) || target.TargetApplication.Epoch != expected.Application.Epoch+1 || target.TargetApplication.DatabaseName != composeDatabaseName || target.TargetApplication.DatabaseOID == 0 || target.TargetApplication.SystemIdentifier == "" || target.TargetApplication.SystemIdentifier == expected.Application.SystemIdentifier || target.TargetApplication.SystemIdentifier == expected.Witness.SystemIdentifier {
			return errSourceBackupNamespace
		}
		if !sourceRestorePreparedRootValid(target.Btrfs, target.Device, target.RootInode) {
			return errSourceBackupNamespace
		}
		manifest, err = sourceBackupDigest(target.PredecessorManifestSHA256)
		if err != nil || manifest == ([32]byte{}) {
			return errSourceBackupNamespace
		}
		expectedInventory, err = sourceBackupDigest(target.InventorySHA256)
		if err != nil || expectedInventory == ([32]byte{}) {
			return errSourceBackupNamespace
		}
	} else {
		snapshot, err = composeRestoreReadFile("/run/houfeng-restore/snapshot", 0, 0400, 128)
		if err != nil || !composeBackupSnapshotPattern.Match(snapshot) {
			return errSourceBackupNamespace
		}
		target.TargetApplication = expected.Application
	}
	state, err := recordauthority.LoadComposeState("/var/lib/houfeng/records-authority")
	if err != nil || state.MembershipVersion != 2 || state.MembershipRotation == nil || string(state.DeploymentID) != expected.DeploymentID || recordauthority.VerifyActivationReceipt("/var/lib/houfeng/records-authority", state) != nil || recordauthority.VerifyMembershipRotationReceipt("/var/lib/houfeng/records-authority", state) != nil {
		return errSourceBackupNamespace
	}
	published, err := os.ReadFile("/var/lib/houfeng/center-config/deployment-id")
	if err != nil || string(published) != expected.DeploymentID+"\n" {
		return errSourceBackupNamespace
	}
	password, err := composeRestoreReadFile(composeRestoreMigratorPassword, 10002, 0400, 4096)
	if err != nil || !validComposePassword(string(password)) {
		clear(password)
		return errSourceBackupNamespace
	}
	defer clear(password)
	pool, err := openComposePostgres(ctx, composePostgresEndpoint{Host: composeDatabaseHost, Port: composeDatabasePort, Database: composeDatabaseName, Role: composeMigratorRole, Password: string(password)})
	if err != nil {
		return errSourceBackupNamespace
	}
	defer pool.Close()
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return errSourceBackupNamespace
	}
	defer tx.Rollback(context.Background())
	if !restored && composeBackupImportSnapshot(ctx, tx, string(snapshot)) != nil {
		return errSourceBackupNamespace
	}
	if err = sourceBackupVerifyProjection(ctx, tx, expected, state, target.TargetApplication.DatabaseOID, manifest); err != nil {
		if !restored && errors.Is(err, ErrSourceBackupEligibilityBlocked) {
			if tx.Commit(ctx) != nil {
				return errSourceBackupNamespace
			}
			_, err = fmt.Fprintln(os.Stdout, `{"eligibility":"blocked"}`)
			return err
		}
		return errSourceBackupNamespace
	}
	n, err := composeRestoreLoadNamespace(ctx, tx, composeNamespaceRoot)
	if err != nil {
		return errSourceBackupNamespace
	}
	if expected.Purpose == "final_transfer" {
		if err := sourceBackupFinalGCCheck(ctx, tx, n.NamespaceID, n.IncarnationID); err != nil {
			if !restored && errors.Is(err, ErrSourceBackupEligibilityBlocked) {
				if tx.Commit(ctx) != nil {
					return errSourceBackupNamespace
				}
				_, err = fmt.Fprintln(os.Stdout, `{"eligibility":"blocked"}`)
				return err
			}
			return errSourceBackupNamespace
		}
	}
	dir, err := unix.Openat2(unix.AT_FDCWD, composeNamespaceIdentityDir, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return errSourceBackupNamespace
	}
	defer unix.Close(dir)
	if !composeNamespaceStat(dir, unix.S_IFDIR, composeNamespaceUID, composeNamespaceGID, 0700, false) {
		return errSourceBackupNamespace
	}
	identity, absent, err := readComposeNamespaceIdentity(dir, composeNamespaceUID, composeNamespaceGID)
	if err != nil || absent || identity.NamespaceID != n.NamespaceID || identity.IncarnationID != n.IncarnationID || identity.RequestID != n.RequestID {
		return errSourceBackupNamespace
	}
	anchors, err := composeRestoreAnchors(ctx, tx, n)
	if err != nil {
		return errSourceBackupNamespace
	}
	objects, optional, err := sourceBackupObjects(ctx, tx, n, false)
	if err != nil {
		return errSourceBackupNamespace
	}
	for _, group := range [][]attachments.ObjectVersion{objects, optional} {
		for _, object := range group {
			if composeRestoreValidateObject(ctx, tx, n, object) != nil {
				return errSourceBackupNamespace
			}
		}
	}
	pending, err := sourceBackupPending(ctx, tx, n)
	if err != nil {
		return errSourceBackupNamespace
	}
	var physical attachments.LocalCopiedInventory
	if restored {
		prepared := attachments.LocalSourcePreparedRoot{Btrfs: target.Btrfs, Device: target.Device, RootInode: target.RootInode}
		physical, err = attachments.InspectSourcePreparedLocalNamespaceWithPending(ctx, n, prepared, anchors, objects, optional, pending)
	} else {
		physical, err = attachments.InspectSourceCopiedLocalNamespaceWithPending(ctx, n, anchors, objects, optional, pending)
	}
	if err != nil {
		return errSourceBackupNamespace
	}
	digest, err := SourceBackupInventoryDigestWithFinals(ctx, tx, body, physical.Pending, physical.Final)
	if err != nil {
		return errSourceBackupNamespace
	}
	if restored && digest != expectedInventory {
		return errSourceBackupNamespace
	}
	if tx.Commit(ctx) != nil {
		return errSourceBackupNamespace
	}
	_, err = fmt.Fprintf(os.Stdout, "{\"inventory_sha256\":\"%x\"}\n", digest)
	return err
}

// The target handoff accepts only this existing ordinary local GC tuple. Check
// the imported snapshot while the original namespace/incarnation is intact.
func sourceBackupFinalGCCheck(ctx context.Context, tx pgx.Tx, namespaceID, incarnationID string) error {
	var invalid int64
	err := tx.QueryRow(ctx, `select count(*) from public.blob_gc_deletions g where g.namespace_id=$1 and g.deletion_state<>'completed'
		and (g.incarnation_id=$2 and g.backend_kind='local' and g.local_contract_version=2 and g.purge_mode='ordinary' and g.operation_id is null) is not true`, namespaceID, incarnationID).Scan(&invalid)
	if err != nil {
		return errSourceBackupNamespace
	}
	if invalid != 0 {
		return ErrSourceBackupEligibilityBlocked
	}
	return nil
}

// SourceBackupInventoryDigest commits exact snapshot rows and independently
// inspected pending names. The caller must validate identity, inspect the
// namespace, and commit its read-only repeatable-read transaction before
// accepting the returned digest. Copied filesystem inode numbers are excluded.
func SourceBackupInventoryDigest(ctx context.Context, tx pgx.Tx, expectation []byte, pending []attachments.LocalCopiedPending) ([32]byte, error) {
	var result [32]byte
	for _, setting := range []string{"set local timezone='UTC'", "set local datestyle='ISO, YMD'", "set local bytea_output='hex'", "set local extra_float_digits=3"} {
		if _, err := tx.Exec(ctx, setting); err != nil {
			return result, err
		}
	}
	h := sha256.New()
	sourceBackupHashField(h, []byte("houfeng-source-backup-inventory-v1"))
	sourceBackupHashField(h, expectation)
	if err := sourceBackupHashTables(ctx, tx, h); err != nil {
		return result, err
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].ObligationID != pending[j].ObligationID {
			return pending[i].ObligationID < pending[j].ObligationID
		}
		return pending[i].Temporary && !pending[j].Temporary
	})
	for _, p := range pending {
		value, err := json.Marshal(struct {
			ID         string `json:"id"`
			Temporary  bool   `json:"temporary"`
			Hardlinked bool   `json:"hardlinked"`
			Size       int64  `json:"size"`
			SHA256     string `json:"sha256"`
		}{p.ObligationID, p.Temporary, p.Hardlinked, p.SizeBytes, hex.EncodeToString(p.SHA256[:])})
		if err != nil {
			return result, err
		}
		sourceBackupHashField(h, value)
	}
	copy(result[:], h.Sum(nil))
	return result, nil
}

// SourceBackupInventoryDigestWithFinals adds the stable content identity of
// every observed final name. Device and inode differ between source and copy,
// so they are committed only by the later physical handoff digest.
func SourceBackupInventoryDigestWithFinals(ctx context.Context, tx pgx.Tx, expectation []byte, pending []attachments.LocalCopiedPending, finals []attachments.LocalCopiedFinal) ([32]byte, error) {
	var result [32]byte
	base, err := SourceBackupInventoryDigest(ctx, tx, expectation, pending)
	if err != nil {
		return result, err
	}
	sort.Slice(finals, func(i, j int) bool { return finals[i].Key < finals[j].Key })
	h := sha256.New()
	sourceBackupHashField(h, []byte("houfeng-source-backup-finals-v1"))
	sourceBackupHashField(h, base[:])
	for _, final := range finals {
		value, err := json.Marshal(struct {
			Key     string `json:"key"`
			Version string `json:"version"`
			Size    int64  `json:"size"`
			SHA256  string `json:"sha256"`
		}{final.Key, final.Version, final.SizeBytes, hex.EncodeToString(final.SHA256[:])})
		if err != nil {
			return result, err
		}
		sourceBackupHashField(h, value)
	}
	copy(result[:], h.Sum(nil))
	return result, nil
}

const sourceBackupProjectionQuery = `select current_user=session_user and current_setting('role')='none' and current_database()=$1
	 and r.rolname=$2 and r.rolcanlogin and not r.rolsuper and not r.rolcreaterole and not r.rolcreatedb and not r.rolreplication and not r.rolbypassrls and not r.rolinherit
	 and not exists(select 1 from pg_auth_members m where m.member=r.oid or m.roleid=r.oid)
	 and d.domain_id=$3 and d.domain_kind='application' and d.identity_mode='postgres_system' and d.postgres_system_identifier=$4 and d.database_oid=$5 and d.database_name=$1 and d.identity_epoch=$6
	 and (select count(*) from public.record_platform_domain_identity)=1 and (select oid from pg_database where datname=current_database())=$18
	 and s.deployment_id=$7 and s.active_profile='postgres_sync' and s.active_domain_identity_epoch=2
	 and src.deployment_id=$7 and src.generation=1 and src.mode='closed' and src.witness_domain_id=$8 and src.witness_system_identifier=$9 and src.witness_database_oid=$10 and src.witness_database_name=$11 and src.witness_identity_epoch=$12
	 and src.recovery_id is null and src.coverage_seal is null and src.credential_manifest_digest is null and src.namespace_handoff_digest is null
	 and a.rid=$13 and a.source_admission=(to_jsonb(src)||'{"mode":"active"}'::jsonb) and a.current_manifest=h.manifest_digest and a.runtime_principal=$14 and a.worker_principal=$15
	 and t.activation_command=$16 and t.rotation_command=$17 and t.manifest_digest=h.manifest_digest and t.migration_set_digest=m.sorted_migration_set_digest
	 and not l.opened and l.revision=a.target_revision and l.manifest_digest=h.manifest_digest and l.runtime_principal=$14 and l.worker_principal=$15 and l.center_binding=a.center_target and l.processor_binding=a.processor_target
	 and not exists(select 1 from record_platform_internal.record_birth_lineage) and not exists(select 1 from record_platform_internal.record_birth_keys) and not exists(select 1 from record_platform_internal.record_birth_bindings) and not exists(select 1 from record_platform_internal.record_birth_enabled)
	 from pg_roles r cross join public.record_platform_domain_identity d cross join public.deployment_contract_state s cross join public.source_authority_admission src cross join record_platform_internal.compose_source_membership_c84 a cross join record_platform_internal.compose_membership_transition t cross join record_platform_internal.record_birth_launch_state l cross join public.app_acl_manifest_head h join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest
	 where r.rolname=session_user and s.project_id='default' and src.singleton and a.singleton and t.singleton and l.singleton and h.singleton`

func sourceBackupVerifyProjection(ctx context.Context, tx pgx.Tx, e sourceBackupExpectation, state recordauthority.VerifiedComposeState, actualOID uint32, predecessorManifest [32]byte) error {
	if err := sourceBackupOriginEligibility(ctx, tx, predecessorManifest); err != nil {
		return err
	}
	activation, err := state.ActivationCommand.MarshalBinary()
	if err != nil {
		return errSourceBackupNamespace
	}
	rotation, err := state.MembershipRotation.MarshalBinary()
	if err != nil {
		return errSourceBackupNamespace
	}
	var centerWire, processorWire []byte
	var ok bool
	err = tx.QueryRow(ctx, sourceBackupProjectionQuery, e.Application.DatabaseName, composeMigratorRole, e.Application.ID, e.Application.SystemIdentifier, e.Application.DatabaseOID, e.Application.Epoch, e.DeploymentID, e.Witness.ID, e.Witness.SystemIdentifier, e.Witness.DatabaseOID, e.Witness.DatabaseName, e.Witness.Epoch, e.EnrollmentRecoveryID, composeRuntimeRole, composeDeletionWorkerRole, activation, rotation, actualOID).Scan(&ok)
	if err != nil || !ok {
		return errSourceBackupNamespace
	}
	activationCommand, e1 := recordplatform.ParseContractActivationProjectionCommandV1(activation)
	rotationCommand, e2 := recordplatform.ParseDomainRotationProjectionCommandV1(rotation)
	if e1 != nil || e2 != nil {
		return errSourceBackupNamespace
	}
	receipt := recordplatform.ProjectionCASReceiptDigestV1(rotation)
	err = tx.QueryRow(ctx, `select coalesce(s.deployment_id=$1 and s.activation_sequence=1 and s.activation_mutation_id=$2
		and s.activation_plan_digest=$3 and s.activation_authorization_artifact_digest=$4 and s.activation_bundle_digest=$5
		and s.inventory_digest=$6 and s.approval_policy_digest=$7 and s.activation_adapter_policy_generation=$8 and s.activation_adapter_policy_digest=$9
		and s.drain_receipt_digest=$10 and s.activation_domain_identity_epoch=$11 and s.activation_domain_identity_set_digest=$12
		and s.active_adapter_policy_generation=$13 and s.active_adapter_policy_digest=$14 and s.active_domain_identity_epoch=$15 and s.active_domain_identity_set_digest=$16
		and s.witnessed_ledger_sequence=$17 and s.witnessed_ledger_hash=$18 and s.last_domain_identity_sequence=$17 and s.last_domain_identity_entry_hash=$18
		and s.trust_revision=$19 and s.trust_head_hash=$20 and s.minimum_fence_contract_version=$21 and t.rotation_receipt=$22,false)
		from public.deployment_contract_state s cross join record_platform_internal.compose_membership_transition t where s.project_id='default' and t.singleton`,
		activationCommand.DeploymentID, activationCommand.ActivationMutationID, activationCommand.PlanDigest[:], activationCommand.AuthorizationArtifactDigest[:], activationCommand.ActivationBundleDigest[:], activationCommand.InventoryDigest[:], activationCommand.ApprovalPolicyDigest[:], int64(activationCommand.AdapterPolicyGeneration), activationCommand.AdapterPolicyDigest[:], activationCommand.DrainReceiptDigest[:], int64(activationCommand.IdentitySetEpoch), activationCommand.IdentitySetDigest[:], int64(rotationCommand.NextAdapterPolicyGeneration), rotationCommand.NextAdapterPolicyDigest[:], int64(rotationCommand.NextIdentitySetEpoch), rotationCommand.NextIdentitySetDigest[:], int64(rotationCommand.NextWitnessedLedgerSequence), rotationCommand.NextWitnessedLedgerHash[:], int64(rotationCommand.NextTrustRevision), rotationCommand.NextTrustHeadHash[:], int64(rotationCommand.NextMinimumFenceContractVersion), receipt[:]).Scan(&ok)
	if err != nil || !ok {
		return errSourceBackupNamespace
	}
	if err := tx.QueryRow(ctx, `select center_binding,processor_binding from record_platform_internal.record_birth_launch_state where singleton`).Scan(&centerWire, &processorWire); err != nil {
		return errSourceBackupNamespace
	}
	for _, item := range []struct {
		wire       []byte
		name, kind string
	}{{centerWire, "birth-launch.json", "center"}, {processorWire, "birth-launch-processor.json", "content-processor"}} {
		binding, err := recordbirth.DecodeLaunchBinding(item.wire)
		if err != nil || binding.BirthInstalled || binding.DeploymentID != e.DeploymentID || binding.SourceGeneration != 1 || binding.Witness != e.Witness.identity() || binding.ActivationBundleDigest != state.ActivationCommand.ActivationBundleDigest {
			return errSourceBackupNamespace
		}
		actual, digest, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join("/var/lib/houfeng/center-config", item.name), item.kind)
		if err != nil || actual != binding || digest != sha256.Sum256(item.wire) {
			return errSourceBackupNamespace
		}
	}
	return nil
}

// Only a bound nonterminal ordinary GC could already have removed its exact
// final name. Preserve that object's SQL identity while observing whether its
// bytes remain; omission is never recorded as a deletion or cleanup receipt.
func sourceBackupObjects(ctx context.Context, tx pgx.Tx, n attachments.LocalNamespace, replay bool) ([]attachments.ObjectVersion, []attachments.ObjectVersion, error) {
	objects, err := composeRestoreObjects(ctx, tx, n)
	if err != nil {
		return nil, nil, err
	}
	rows, err := tx.Query(ctx, `select blob_key,object_version from public.blob_gc_deletions
		where namespace_id=$1 and incarnation_id=$2 and local_contract_version=2 and purge_mode='ordinary'
		and operation_id is null and deletion_state in ('claimed','retry_wait')
		and final_identity_bound and final_was_present and object_version is not null`, n.NamespaceID, n.IncarnationID)
	if err != nil {
		return nil, nil, err
	}
	optionalKeys := make(map[string]string)
	for rows.Next() {
		var key, version string
		if err = rows.Scan(&key, &version); err != nil {
			rows.Close()
			return nil, nil, err
		}
		optionalKeys[key] = version
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	if replay {
		rows, err = tx.Query(ctx, `select original_task->>'blob_key',original_task->>'object_version'
			from record_platform_internal.source_compose_recovery_gc_handoff where namespace_id=$1 and previous_incarnation_id=$2
			and original_task->>'deletion_state' in ('claimed','retry_wait')
			and original_task->>'final_identity_bound'='true' and original_task->>'final_was_present'='true'
			and original_task->>'object_version' is not null`, n.NamespaceID, n.IncarnationID)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var key, version string
			if err = rows.Scan(&key, &version); err != nil {
				rows.Close()
				return nil, nil, err
			}
			optionalKeys[key] = version
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	var required, optional []attachments.ObjectVersion
	for _, object := range objects {
		if optionalKeys[object.Key] == object.VersionID {
			optional = append(optional, object)
		} else {
			required = append(required, object)
		}
	}
	return required, optional, nil
}
func sourceBackupPending(ctx context.Context, tx pgx.Tx, n attachments.LocalNamespace) ([]attachments.LocalPendingObject, error) {
	rows, err := tx.Query(ctx, `select o.obligation_id,o.canonical_key,o.sha256_digest,o.size_bytes from public.record_write_obligations o
		where o.namespace_id=$1 and o.backend_kind='local' and o.dispatched_at is not null
		and (o.cleanup_completed_at is null or exists(select 1 from public.blob_gc_deletions g where g.namespace_id=o.namespace_id and g.blob_key=o.canonical_key and g.deletion_state<>'completed'))
		and (o.incarnation_id=$2 or exists(select 1 from public.local_blob_restore_provenance p where p.namespace_id=o.namespace_id and p.incarnation_id=$2 and p.obligation_id=o.obligation_id and p.source_incarnation_id=o.incarnation_id and p.canonical_key=o.canonical_key and p.object_version=o.object_version)) order by o.obligation_id`, n.NamespaceID, n.IncarnationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []attachments.LocalPendingObject
	for rows.Next() {
		var p attachments.LocalPendingObject
		var digest []byte
		if err := rows.Scan(&p.ObligationID, &p.Object.Key, &digest, &p.Object.SizeBytes); err != nil || len(digest) != 32 {
			return nil, errSourceBackupNamespace
		}
		copy(p.Object.SHA256[:], digest)
		p.Object.VersionID = "local-v2-" + p.ObligationID
		result = append(result, p)
	}
	return result, rows.Err()
}

func sourceBackupHashField(h hash.Hash, value []byte) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(value)))
	_, _ = h.Write(size[:])
	_, _ = h.Write(value)
}

func sourceBackupHashTables(ctx context.Context, tx pgx.Tx, h hash.Hash) error {
	// The DB dump retains these exact rows; this digest binds the complete
	// immutable and outstanding responsibilities including orphaned roots.
	for _, table := range []string{"public.record_write_obligations", "public.record_write_obligation_targets", "public.local_blob_namespaces", "public.local_blob_namespace_incarnations", "public.local_blob_key_anchors", "public.local_blob_restore_provenance", "public.local_blob_gc_obligations", "public.blob_gc_deletions", "public.blob_gc_pins", "public.blob_publication_intents", "public.blob_objects", "public.attachment_uploads", "public.attachment_upload_parts", "public.attachment_quota_accounts", "public.record_attachments", "public.record_revision_attachments", "public.record_import_artifacts", "public.record_export_artifacts", "public.record_platform_domain_identity", "public.source_authority_admission", "public.deployment_contract_state", "public.deployment_membership", "public.app_acl_manifest_head", "public.app_acl_manifest_revisions", "record_platform_internal.record_birth_launch_state", "record_platform_internal.compose_membership_transition", "record_platform_internal.compose_source_membership_c84"} {
		sourceBackupHashField(h, []byte(table))
		rows, err := tx.Query(ctx, "select to_jsonb(t)::text from "+table+" t order by to_jsonb(t)::text collate \"C\"")
		if err != nil {
			return err
		}
		for rows.Next() {
			var row string
			if err = rows.Scan(&row); err != nil {
				rows.Close()
				return err
			}
			sourceBackupHashField(h, []byte(row))
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
