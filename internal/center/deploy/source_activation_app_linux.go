//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store/migrate"
)

// ReadSourceActivationEvidence validates the sealed, credential-free files in
// the original source handoff. Docker and database observations belong to the
// controller and the later participant actions respectively.
func ReadSourceActivationEvidence(ctx context.Context, r ComposeOfflineFenceRequest, app sourceretirement.DomainIdentity, deployment, imageID string) (SourceActivationEvidence, error) {
	var evidence SourceActivationEvidence
	if ctx == nil || os.Getuid() != composeLaunchPublisherUID || os.Geteuid() != composeLaunchPublisherUID || !fenceRequestValid(r) || !strings.HasPrefix(imageID, "sha256:") || !fenceID.MatchString(strings.TrimPrefix(imageID, "sha256:")) {
		return evidence, errComposeOfflineFence
	}
	cfg, err := LoadSourceMaintenanceConfig(r.ControlConfigPath)
	if err != nil || !cfg.portableGuard || !fenceStockSourcePath(r) || cfg.BirthInstalled {
		return evidence, errComposeOfflineFence
	}
	err = WithMaintenanceGuard(ctx, cfg.GuardDirectory, cfg.GuardIdentity, false, func() error {
		var e error
		evidence, e = readSourceActivationEvidenceLocked(r, cfg, app, deployment, imageID, nil)
		return e
	})
	if err != nil {
		return SourceActivationEvidence{}, errComposeOfflineFence
	}
	return evidence, nil
}

func readSourceActivationEvidenceLocked(r ComposeOfflineFenceRequest, cfg SourceMaintenanceConfig, app sourceretirement.DomainIdentity, deployment, imageID string, stateOut *recordauthority.VerifiedComposeState) (SourceActivationEvidence, error) {
	var result SourceActivationEvidence
	dir, err := sourceLaunchOpenExistingJournal(r.ControlConfigPath)
	if err != nil {
		return result, errComposeOfflineFence
	}
	defer unix.Close(dir)
	if sourceLaunchNoJournalRepair(dir, r.RecoveryID) != nil {
		return result, errComposeOfflineFence
	}
	intent, seal, ok, err := readSourceLaunchIntent(dir, r.RecoveryID)
	if err != nil || !ok || intent.APPIdentity != app || intent.DeploymentID != deployment || intent.Predecessor.Revision >= math.MaxInt64-1 {
		return result, errComposeOfflineFence
	}
	journal, ok, err := fenceReadJournal(dir, r, &cfg.GuardIdentity)
	if err != nil || !ok {
		return result, errComposeOfflineFence
	}
	inventory, err := json.Marshal(journal)
	if err != nil {
		return result, errComposeOfflineFence
	}
	receipt, ok, err := fenceReadReceipt(dir, r.RecoveryID)
	if err != nil || !ok {
		return result, errComposeOfflineFence
	}
	fence := ComposeOfflineFence{RecoveryID: r.RecoveryID, DatabaseContainerID: r.DatabaseContainerID, MaintenanceNetworkID: receipt.NetworkID, InventoryDigest: sha256.Sum256(inventory)}
	if !sourceLaunchIntentHeaderValid(intent, r, cfg, fence) || intent.Target.revalidateDirectory() != nil {
		return result, errComposeOfflineFence
	}
	prep, prepBytes, ok, err := sourceLaunchReadPreparation(dir, r.RecoveryID)
	if err != nil || !ok {
		return result, errComposeOfflineFence
	}
	target, targetBytes, ok, err := sourceDualReadTarget(dir, r.RecoveryID)
	if err != nil || !ok || target.ImageID != imageID || target.Revision != prep.Revision+1 || prep.Revision != intent.Predecessor.Revision+1 || prep.IntentSHA256 != ordinaryDigestHex(seal) || target.SourceIntentSHA256 != ordinaryDigestHex(seal) || target.SourcePreparationSHA256 != ordinaryDigestHex(prepBytes) || target.EnrollmentSHA256 != prep.EnrollmentSHA256 || !fenceID.MatchString(target.EnrollmentSHA256) || !fenceID.MatchString(target.CenterSHA256) || !fenceID.MatchString(target.ProcessorSHA256) || !fenceID.MatchString(target.AdminSHA256) {
		return result, errComposeOfflineFence
	}
	oldCenter, e1 := recordbirth.DecodeLaunchBinding(intent.Predecessor.CenterBinding)
	oldProcessor, e2 := recordbirth.DecodeLaunchBinding(intent.Predecessor.ProcessorBinding)
	if e1 != nil || e2 != nil {
		return result, errComposeOfflineFence
	}
	_, prepared, err := sourceLaunchPairs(intent, oldCenter.BinaryDigest, oldProcessor.BinaryDigest)
	if err != nil || !bytes.Equal(prepared.centerBytes, prep.Center) || !bytes.Equal(prepared.processorBytes, prep.Processor) {
		return result, errComposeOfflineFence
	}
	center, processor := prepared.center, prepared.processor
	for _, item := range []struct {
		encoded string
		dst     *[32]byte
	}{{target.CenterSHA256, &center.BinaryDigest}, {target.ProcessorSHA256, &processor.BinaryDigest}} {
		b, err := hex.DecodeString(item.encoded)
		if err != nil || len(b) != 32 {
			return result, errComposeOfflineFence
		}
		copy(item.dst[:], b)
	}
	pair, err := encodeComposeBirthLaunchPair(center, processor)
	if err != nil || !bytes.Equal(pair.centerBytes, target.Center) || !bytes.Equal(pair.processorBytes, target.Processor) {
		return result, errComposeOfflineFence
	}
	_, _, ct, pt, err := sourceLaunchFiles(intent.Target.Directory, prepared, pair)
	if err != nil || !ct || !pt {
		return result, errComposeOfflineFence
	}
	root := filepath.Join(r.WorkingDirectory, "data", "records-authority")
	state, err := recordauthority.LoadComposeState(root)
	if err != nil || string(state.DeploymentID) != deployment || state.MembershipVersion != 2 || state.MembershipRotation == nil || recordauthority.VerifyActivationReceipt(root, state) != nil || recordauthority.VerifyMembershipRotationReceipt(root, state) != nil {
		return result, errComposeOfflineFence
	}
	activation, e1 := state.ActivationCommand.MarshalBinary()
	rotation, e2 := state.MembershipRotation.MarshalBinary()
	activationReceipt, e3 := ordinaryReadAuthorityComponent(root, "activation-receipt.json", 16<<10)
	if e1 != nil || e2 != nil || e3 != nil || !bytes.Equal(activation, intent.Predecessor.Activation) || !bytes.Equal(rotation, target.Rotation) || ordinaryDigestHex(activationReceipt) != intent.Predecessor.ActivationReceiptSHA256 {
		return result, errComposeOfflineFence
	}
	current, err := LoadSourceMaintenanceConfig(r.ControlConfigPath)
	if err != nil || current != cfg || !fenceJournalDirMatches(r.ControlConfigPath, dir) {
		return result, errComposeOfflineFence
	}
	if stateOut != nil {
		*stateOut = state
	}
	return SourceActivationEvidence{Request: r, GuardIdentity: cfg.GuardIdentity, AppIdentity: app, WitnessIdentity: cfg.Witness, DeploymentID: deployment, SealSHA256: ordinaryDigestHex(seal), PreparationSHA256: ordinaryDigestHex(prepBytes), TargetSHA256: ordinaryDigestHex(targetBytes), MaintenanceNetworkID: receipt.NetworkID, InventorySHA256: ordinaryDigestHex(inventory), ImageID: imageID, CenterSHA256: target.CenterSHA256, ProcessorSHA256: target.ProcessorSHA256, AdminSHA256: target.AdminSHA256, ReaderURL: cfg.ReaderDatabaseURL, Inventory: inventory, Revision: target.Revision, Center: target.Center, Processor: target.Processor}, nil
}

// ObserveSourceActivation verifies the physical database, frozen C84 edge,
// source transition, launch and both memberships in one database snapshot.
func ObserveSourceActivation(ctx context.Context, input SourceActivationInput, evidence SourceActivationEvidence, app *pgxpool.Pool) (SourceActivationObservation, error) {
	return observeSourceActivation(ctx, input, evidence, app, nil, nil)
}

type sourceActivationComparison func(context.Context, pgx.Tx) (SourceActivationObservation, error)

func observeSourceActivation(ctx context.Context, input SourceActivationInput, evidence SourceActivationEvidence, app *pgxpool.Pool, state *recordauthority.VerifiedComposeState, comparison *sourceActivationComparison) (SourceActivationObservation, error) {
	if app == nil || (input.ManifestSHA256 != "" && !fenceID.MatchString(input.ManifestSHA256)) {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	tx, err := app.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	defer tx.Rollback(context.Background())
	observation, err := sourceActivationObserveTx(ctx, tx, input, evidence, state, comparison, false)
	if err != nil || tx.Commit(ctx) != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	return observation, nil
}

func sourceActivationObserveTx(ctx context.Context, tx pgx.Tx, input SourceActivationInput, evidence SourceActivationEvidence, preState *recordauthority.VerifiedComposeState, comparison *sourceActivationComparison, backupClosed bool) (SourceActivationObservation, error) {
	var result SourceActivationObservation
	dir, err := sourceLaunchOpenExistingJournal(evidence.Request.ControlConfigPath)
	if err != nil {
		return result, errComposeOfflineFence
	}
	defer unix.Close(dir)
	intent, seal, ok, err := readSourceLaunchIntent(dir, evidence.Request.RecoveryID)
	if err != nil || !ok || ordinaryDigestHex(seal) != evidence.SealSHA256 {
		return result, errComposeOfflineFence
	}
	prep, prepBytes, ok, err := sourceLaunchReadPreparation(dir, evidence.Request.RecoveryID)
	if err != nil || !ok || ordinaryDigestHex(prepBytes) != evidence.PreparationSHA256 {
		return result, errComposeOfflineFence
	}
	target, targetBytes, ok, err := sourceDualReadTarget(dir, evidence.Request.RecoveryID)
	if err != nil || !ok || ordinaryDigestHex(targetBytes) != evidence.TargetSHA256 {
		return result, errComposeOfflineFence
	}
	id := evidence.AppIdentity
	if ledgerAppIdentity(ctx, tx, RecordLedgerApplicationIdentity{ID: id.ID, SystemIdentifier: id.SystemIdentifier, DatabaseName: id.DatabaseName, DatabaseOID: id.DatabaseOID, Epoch: id.Epoch}) != nil {
		return result, errComposeOfflineFence
	}
	snapshot, err := migrate.ReadOrdinaryComposeAppACLSnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC80 || snapshot.LegacyC81 || snapshot.LegacyC82 || snapshot.LegacyC83 || snapshot.Manifest.Head == nil || len(snapshot.Manifest.Manifests) < 2 {
		return result, errComposeOfflineFence
	}
	last := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1]
	result.ManifestSHA256 = hex.EncodeToString(snapshot.Manifest.Head.ManifestDigest[:])
	if hex.EncodeToString(last.PreviousManifestDigest[:]) != intent.Predecessor.ManifestSHA256 || (input.ManifestSHA256 != "" && input.ManifestSHA256 != result.ManifestSHA256) {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	privileges, err := migrate.ParseCanonicalPrivilegeSetBodyV2(last.CanonicalPrivilegeSet)
	if err != nil || last.MigratorCatalogRole != composeMigratorRole || len(privileges.RoleBindings) != 3 {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	roles := map[migrate.AppACLSubject]string{}
	for _, b := range privileges.RoleBindings {
		roles[b.Subject] = b.CatalogRole
	}
	if roles[migrate.AppACLSubjectCenterRuntime] != composeRuntimeRole || roles[migrate.AppACLSubjectPlatformAdmin] != composeAdminRole || roles[migrate.AppACLSubjectRecordDeletionWorker] != composeDeletionWorkerRole {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	root := filepath.Join(evidence.Request.WorkingDirectory, "data", "records-authority")
	var state recordauthority.VerifiedComposeState
	if preState == nil {
		state, err = recordauthority.LoadComposeState(root)
	} else {
		state = *preState
	}
	if err != nil || state.MembershipRotation == nil || recordauthority.VerifyActivationReceipt(root, state) != nil || recordauthority.VerifyMembershipRotationReceipt(root, state) != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	activationBytes, e1 := state.ActivationCommand.MarshalBinary()
	rotationBytes, e2 := state.MembershipRotation.MarshalBinary()
	activation, e3 := recordplatform.ParseContractActivationProjectionCommandV1(activationBytes)
	rotation, e4 := recordplatform.ParseDomainRotationProjectionCommandV1(rotationBytes)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !bytes.Equal(activationBytes, intent.Predecessor.Activation) || !bytes.Equal(rotationBytes, target.Rotation) {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	receipt := recordplatform.ProjectionCASReceiptDigestV1(rotationBytes)
	manifestSHA256 := result.ManifestSHA256
	compareTx := func(ctx context.Context, tx pgx.Tx) (SourceActivationObservation, error) {
		result := SourceActivationObservation{ManifestSHA256: manifestSHA256}
		var valid, pending, active bool
		err := tx.QueryRow(ctx, `select
		coalesce(s.deployment_id=$1 and s.active_profile='postgres_sync' and s.activation_sequence=1 and s.activation_mutation_id=$2
		and s.activation_plan_digest=$3 and s.activation_authorization_artifact_digest=$4 and s.activation_bundle_digest=$5
		and s.inventory_digest=$6 and s.approval_policy_digest=$7 and s.activation_adapter_policy_generation=$8
		and s.activation_adapter_policy_digest=$9 and s.drain_receipt_digest=$10 and s.activation_domain_identity_epoch=$11
		and s.activation_domain_identity_set_digest=$12 and s.active_adapter_policy_generation=$13 and s.active_adapter_policy_digest=$14
		and s.active_domain_identity_epoch=$15 and s.active_domain_identity_set_digest=$16 and s.witnessed_ledger_sequence=$17
		and s.witnessed_ledger_hash=$18 and s.last_domain_identity_sequence=$17 and s.last_domain_identity_entry_hash=$18
		and s.trust_revision=$19 and s.trust_head_hash=$20 and s.minimum_fence_contract_version=$21
		and t.activation_command=$22 and t.rotation_command=$23 and t.rotation_receipt=$24
		and t.manifest_digest=h.manifest_digest and t.migration_set_digest=m.sorted_migration_set_digest
		and a.rid=$25 and a.intent_digest=$26 and a.predecessor_manifest=$27 and a.current_manifest=h.manifest_digest
		and a.prepared_revision=$28 and a.center_predecessor=$29 and a.processor_predecessor=$30
		and a.runtime_principal=$31 and a.worker_principal=$32 and a.source_admission=(case when $42::boolean then jsonb_set(to_jsonb(src),'{mode}', '"active"'::jsonb) else to_jsonb(src) end)
		and a.enrollment_activation=$33 and a.target_revision=$34 and a.center_target=$35 and a.processor_target=$36
		and l.revision=$34 and l.runtime_principal=$31 and l.worker_principal=$32 and l.center_binding=$35 and l.processor_binding=$36
		and l.manifest_digest=h.manifest_digest and src.deployment_id=$1 and src.mode=(case when $42::boolean then 'closed' else 'active' end) and src.generation=1
		and src.witness_domain_id=$37 and src.witness_system_identifier=$38 and src.witness_database_oid=$39::oid
		and src.witness_database_name=$40 and src.witness_identity_epoch=$41 and src.recovery_id is null
		and src.coverage_seal is null and src.credential_manifest_digest is null and src.namespace_handoff_digest is null
		and not exists(select 1 from record_platform_internal.record_birth_lineage)
		and not exists(select 1 from record_platform_internal.record_birth_keys)
		and not exists(select 1 from record_platform_internal.record_birth_bindings)
		and not exists(select 1 from record_platform_internal.record_birth_enabled)
		and (select count(*) from public.deployment_membership)=2
		and c.deployment_id=$1 and w.deployment_id=$1 and c.project_id='default' and w.project_id='default'
		and c.instance_kind='api' and w.instance_kind='worker' and c.capability='records.runtime' and w.capability='records.runtime'
		and c.deployment_epoch=2 and w.deployment_epoch=2 and c.fence_contract_version=1 and w.fence_contract_version=1, false),
		l.opened, (not c.load_balancer_admitted and not c.queue_admitted and not w.load_balancer_admitted and not w.queue_admitted),
		(c.load_balancer_admitted and not c.queue_admitted and not w.load_balancer_admitted and w.queue_admitted
		and c.heartbeat_expires_at=w.heartbeat_expires_at and c.updated_at=w.updated_at),
		c.heartbeat_expires_at,c.updated_at,clock_timestamp()
		from public.deployment_contract_state s
		join public.app_acl_manifest_head h on h.singleton
		join public.app_acl_manifest_revisions m using(manifest_revision,manifest_digest)
		join record_platform_internal.compose_membership_transition t on t.singleton
		join record_platform_internal.compose_source_membership_c84 a on a.singleton
		join record_platform_internal.record_birth_launch_state l on l.singleton
		join public.source_authority_admission src on src.singleton
		join public.deployment_membership c on c.instance_id='compose-center'
		join public.deployment_membership w on w.instance_id='compose-processor'
		where s.project_id='default'`,
			activation.DeploymentID, activation.ActivationMutationID, activation.PlanDigest[:], activation.AuthorizationArtifactDigest[:], activation.ActivationBundleDigest[:], activation.InventoryDigest[:], activation.ApprovalPolicyDigest[:], int64(activation.AdapterPolicyGeneration), activation.AdapterPolicyDigest[:], activation.DrainReceiptDigest[:], int64(activation.IdentitySetEpoch), activation.IdentitySetDigest[:], int64(rotation.NextAdapterPolicyGeneration), rotation.NextAdapterPolicyDigest[:], int64(rotation.NextIdentitySetEpoch), rotation.NextIdentitySetDigest[:], int64(rotation.NextWitnessedLedgerSequence), rotation.NextWitnessedLedgerHash[:], int64(rotation.NextTrustRevision), rotation.NextTrustHeadHash[:], int64(rotation.NextMinimumFenceContractVersion), activationBytes, rotationBytes, receipt[:], evidence.Request.RecoveryID, mustSourceActivationDigest(evidence.TargetSHA256), mustSourceActivationDigest(intent.Predecessor.ManifestSHA256), prep.Revision, prep.Center, prep.Processor, composeRuntimeRole, composeDeletionWorkerRole, mustSourceActivationDigest(prep.EnrollmentSHA256), target.Revision, target.Center, target.Processor, evidence.WitnessIdentity.ID, evidence.WitnessIdentity.SystemIdentifier, evidence.WitnessIdentity.DatabaseOID, evidence.WitnessIdentity.DatabaseName, int64(evidence.WitnessIdentity.Epoch), backupClosed).Scan(&valid, &result.Opened, &pending, &active, &result.Expiry, &result.UpdatedAt, &result.DBTime)
		if err != nil || !valid || (!pending && !active) {
			return SourceActivationObservation{}, errComposeOfflineFence
		}
		result.Pending = pending
		result.Live = active && result.Expiry.After(result.DBTime)
		return result, nil
	}
	observed, err := compareTx(ctx, tx)
	if err != nil {
		return SourceActivationObservation{}, err
	}
	if comparison != nil {
		*comparison = compareTx
	}
	return observed, nil
}

func mustSourceActivationDigest(s string) []byte { b, _ := hex.DecodeString(s); return b }

// OpenSourceActivation holds the original exclusive guard across the root
// fence handshake and the direct owner's durable, same-revision launch CAS.
func OpenSourceActivation(ctx context.Context, input SourceActivationInput, evidence SourceActivationEvidence, app, owner *pgxpool.Pool, verify func(context.Context) ([32]byte, error), ready func() error) (SourceActivationObservation, error) {
	var result SourceActivationObservation
	if ctx == nil || app == nil || owner == nil || verify == nil || ready == nil || !fenceID.MatchString(input.IntentSHA256) || !fenceID.MatchString(input.ManifestSHA256) {
		return result, errComposeOfflineFence
	}
	cfg, err := LoadSourceMaintenanceConfig(evidence.Request.ControlConfigPath)
	if err != nil || cfg.GuardIdentity != evidence.GuardIdentity {
		return result, errComposeOfflineFence
	}
	err = WithMaintenanceGuard(ctx, cfg.GuardDirectory, cfg.GuardIdentity, true, func() error {
		var preState recordauthority.VerifiedComposeState
		current, err := readSourceActivationEvidenceLocked(evidence.Request, cfg, evidence.AppIdentity, evidence.DeploymentID, evidence.ImageID, &preState)
		if err != nil {
			return errComposeOfflineFence
		}
		current.RequestSHA256 = evidence.RequestSHA256
		a, e1 := json.Marshal(current)
		b, e2 := json.Marshal(evidence)
		if e1 != nil || e2 != nil || !bytes.Equal(a, b) || sourceLaunchCheckOwner(ctx, app, owner) != nil {
			return errComposeOfflineFence
		}
		digest, err := verify(ctx)
		if err != nil || digest == [32]byte{} {
			return errComposeOfflineFence
		}
		dir, err := sourceLaunchOpenExistingJournal(evidence.Request.ControlConfigPath)
		if err != nil {
			return errComposeOfflineFence
		}
		prep, _, ok, err := sourceLaunchReadPreparation(dir, evidence.Request.RecoveryID)
		unix.Close(dir)
		if err != nil || !ok || hex.EncodeToString(digest[:]) != prep.EnrollmentSHA256 {
			return errComposeOfflineFence
		}
		var compare sourceActivationComparison
		before, err := observeSourceActivation(ctx, input, evidence, app, &preState, &compare)
		if err != nil || (!before.Opened && !before.Pending) {
			return errComposeOfflineFence
		}
		if ready() != nil {
			return errComposeOfflineFence
		}
		again, err := verify(ctx)
		if err != nil || again != digest {
			return errComposeOfflineFence
		}
		tx, err := owner.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			return errComposeOfflineFence
		}
		defer tx.Rollback(context.Background())
		if _, err = tx.Exec(ctx, `set local synchronous_commit = 'local'`); err != nil {
			return errComposeOfflineFence
		}
		// Same order as launch admission and the V2 heartbeat: source, birth,
		// launch, manifest, contract, then the ordered membership pair.
		for _, q := range []string{
			`lock table public.source_authority_admission in share mode`,
			`select singleton from public.source_authority_admission where singleton for share`,
			`lock table record_platform_internal.record_birth_lineage in share mode`,
			`select singleton from record_platform_internal.record_birth_launch_state where singleton for update`,
			`select singleton from public.app_acl_manifest_head where singleton for share`,
			`select project_id from public.deployment_contract_state where project_id='default' for share`,
			`lock table public.deployment_membership in share mode`,
			`select instance_id from public.deployment_membership where instance_id in ('compose-center','compose-processor') order by instance_id for update`,
		} {
			if _, err = tx.Exec(ctx, q); err != nil {
				return errComposeOfflineFence
			}
		}
		// The bootstrap snapshot proved the physical database and catalog; pin
		// its manifest while the owner repeats the C84 comparison under locks.
		var sameManifest bool
		if tx.QueryRow(ctx, `select manifest_digest=decode($1,'hex') from public.app_acl_manifest_head where singleton`, before.ManifestSHA256).Scan(&sameManifest) != nil || !sameManifest {
			return errComposeOfflineFence
		}
		observed, err := compare(ctx, tx)
		if err != nil || observed.Opened != before.Opened || (!observed.Opened && !observed.Pending) {
			return errComposeOfflineFence
		}
		if !observed.Opened {
			if _, err = tx.Exec(ctx, `select record_platform_internal.record_birth_launch_open($1::bigint)`, evidence.Revision); err != nil {
				return errComposeOfflineFence
			}
		}
		if tx.Commit(ctx) != nil {
			return errComposeOfflineFence
		}
		result, err = ObserveSourceActivation(ctx, input, evidence, app)
		if err != nil || !result.Opened {
			return errComposeOfflineFence
		}
		return nil
	})
	if err != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	return result, nil
}
