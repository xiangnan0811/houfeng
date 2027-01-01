//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"path/filepath"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/store/migrate"
)

// Validate the C81 state in a single catalog and membership snapshot. After
// convergence the existing pinned C82 recovery path owns validation instead.
func ordinaryVerifyC81Predecessor(ctx context.Context, conn *pgx.Conn, work string, p ordinaryPredecessorIntent, activationBytes, rotationBytes []byte, fenced bool, targets ...bool) error {
	targetC87 := len(targets) > 0 && targets[0]
	targetC88 := len(targets) > 1 && targets[1]
	targetC89 := len(targets) > 2 && targets[2]
	targetC90 := len(targets) > 3 && targets[3]
	targetC91 := len(targets) > 4 && targets[4]
	targetC92 := len(targets) > 5 && targets[5]
	if len(targets) > 6 || (targetC87 && targetC88) || (targetC89 && (targetC87 || targetC88)) || (targetC90 && (targetC87 || targetC88 || targetC89)) || (targetC91 && (targetC87 || targetC88 || targetC89 || targetC90)) || (targetC92 && (targetC87 || targetC88 || targetC89 || targetC90 || targetC91)) {
		return errOrdinaryUpgrade
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	var snapshot migrate.OrdinaryComposeAppACLSnapshot
	if targetC92 && ordinaryPredecessorSupportsTarget(p.CatalogClass, 92) {
		snapshot, err = migrate.ReadOrdinaryComposeC92SnapshotInTransaction(ctx, tx)
	} else if targetC91 && (p.CatalogClass == ordinaryPredecessorC84Exact || p.CatalogClass == ordinaryPredecessorC85Exact || p.CatalogClass == ordinaryPredecessorC87Exact || p.CatalogClass == ordinaryPredecessorC88Exact || p.CatalogClass == ordinaryPredecessorC89Exact || p.CatalogClass == ordinaryPredecessorC90Exact) {
		snapshot, err = migrate.ReadOrdinaryComposeC91SnapshotInTransaction(ctx, tx)
	} else if targetC90 && (p.CatalogClass == ordinaryPredecessorC84Exact || p.CatalogClass == ordinaryPredecessorC85Exact || p.CatalogClass == ordinaryPredecessorC87Exact || p.CatalogClass == ordinaryPredecessorC88Exact || p.CatalogClass == ordinaryPredecessorC89Exact) {
		snapshot, err = migrate.ReadOrdinaryComposeC90SnapshotInTransaction(ctx, tx)
	} else if targetC89 && (p.CatalogClass == ordinaryPredecessorC84Exact || p.CatalogClass == ordinaryPredecessorC85Exact || p.CatalogClass == ordinaryPredecessorC87Exact || p.CatalogClass == ordinaryPredecessorC88Exact) {
		snapshot, err = migrate.ReadOrdinaryComposeC89SnapshotInTransaction(ctx, tx)
	} else if targetC88 && (p.CatalogClass == ordinaryPredecessorC84Exact || p.CatalogClass == ordinaryPredecessorC85Exact || p.CatalogClass == ordinaryPredecessorC87Exact) {
		snapshot, err = migrate.ReadOrdinaryComposeC88SnapshotInTransaction(ctx, tx)
	} else if targetC87 && (p.CatalogClass == ordinaryPredecessorC84Exact || p.CatalogClass == ordinaryPredecessorC85Exact) {
		snapshot, err = migrate.ReadOrdinaryComposeC87SnapshotInTransaction(ctx, tx)
	} else if p.CatalogClass == ordinaryPredecessorC84Exact {
		snapshot, err = migrate.ReadOrdinaryComposeC85SnapshotInTransaction(ctx, tx)
	} else {
		snapshot, err = migrate.ReadOrdinaryComposeAppACLSnapshotInTransaction(ctx, tx)
	}
	if err != nil || snapshot.Manifest.Head == nil || len(snapshot.Manifest.Manifests) == 0 {
		return errOrdinaryUpgrade
	}
	pinned, err := hex.DecodeString(p.CatalogManifestSHA256)
	if err != nil || len(pinned) != 32 {
		return errOrdinaryUpgrade
	}
	legacy := snapshot.LegacyC81 && p.CatalogClass == ordinaryPredecessorC81Exact || snapshot.LegacyC82 && p.CatalogClass == ordinaryPredecessorC82Exact || snapshot.LegacyC83 && p.CatalogClass == ordinaryPredecessorC83Exact || snapshot.LegacyC84 && p.CatalogClass == ordinaryPredecessorC84Exact || snapshot.LegacyC85 && p.CatalogClass == ordinaryPredecessorC85Exact || snapshot.LegacyC87 && p.CatalogClass == ordinaryPredecessorC87Exact || snapshot.LegacyC88 && p.CatalogClass == ordinaryPredecessorC88Exact || snapshot.LegacyC89 && p.CatalogClass == ordinaryPredecessorC89Exact || snapshot.LegacyC90 && p.CatalogClass == ordinaryPredecessorC90Exact || snapshot.LegacyC91 && p.CatalogClass == ordinaryPredecessorC91Exact
	if !legacy {
		latest := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1]
		if !fenced || snapshot.LegacyC80 || snapshot.LegacyC81 || snapshot.LegacyC82 || snapshot.LegacyC83 || ((targetC87 || targetC88 || targetC89 || targetC90 || targetC91 || targetC92) && (snapshot.LegacyC84 || snapshot.LegacyC85)) || ((targetC88 || targetC89 || targetC90 || targetC91 || targetC92) && snapshot.LegacyC87) || ((targetC89 || targetC90 || targetC91 || targetC92) && snapshot.LegacyC88) || ((targetC90 || targetC91 || targetC92) && snapshot.LegacyC89) || ((targetC91 || targetC92) && snapshot.LegacyC90) || (targetC92 && snapshot.LegacyC91) || !bytes.Equal(latest.PreviousManifestDigest[:], pinned) {
			return errOrdinaryUpgrade
		}
		if err := tx.Commit(ctx); err != nil {
			return errOrdinaryUpgrade
		}
		return nil
	}
	if !bytes.Equal(snapshot.Manifest.Head.ManifestDigest[:], pinned) {
		return errOrdinaryUpgrade
	}
	activation, err := recordplatform.ParseContractActivationProjectionCommandV1(activationBytes)
	if err != nil || activation.DeploymentID != p.DeploymentID {
		return errOrdinaryUpgrade
	}
	rotation, err := recordplatform.ParseDomainRotationProjectionCommandV1(rotationBytes)
	if err != nil || rotation.DeploymentID != p.DeploymentID {
		return errOrdinaryUpgrade
	}
	if p.RegistryRevision > 0 {
		for _, item := range []struct {
			body []byte
			kind string
		}{{p.CenterLaunch, "center"}, {p.ProcessorLaunch, "content-processor"}} {
			binding, err := recordbirth.DecodeLaunchBinding(item.body)
			if err != nil || binding.ProcessKind != item.kind || binding.DeploymentID != activation.DeploymentID || binding.ActivationBundleDigest != activation.ActivationBundleDigest || binding.SourceGeneration != 0 || binding.BirthInstalled {
				return errOrdinaryUpgrade
			}
		}
	}
	var epoch int64
	if err := tx.QueryRow(ctx, `select active_domain_identity_epoch from public.deployment_contract_state where project_id='default'`).Scan(&epoch); err != nil {
		return errOrdinaryUpgrade
	}
	switch epoch {
	case 2:
		if p.RegistryRevision <= 0 || (!fenced && !p.RegistryOpened) {
			return errOrdinaryUpgrade
		}
		latest := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1]
		version := uint64(81)
		if snapshot.LegacyC82 {
			version = 82
		}
		if snapshot.LegacyC83 {
			version = 83
		}
		if snapshot.LegacyC84 {
			version = 84
		}
		if snapshot.LegacyC85 {
			version = 85
		}
		if snapshot.LegacyC87 {
			version = 87
		}
		if snapshot.LegacyC88 {
			version = 88
		}
		if snapshot.LegacyC89 {
			version = 89
		}
		if snapshot.LegacyC90 {
			version = 90
		}
		if snapshot.LegacyC91 {
			version = 91
		}
		contract := ordinaryTargetContract{SchemaVersion: version, CanonicalMigrationSet: latest.CanonicalMigrationSet, CanonicalPrivilegeSet: latest.CanonicalPrivilegeSet}
		var proof ordinaryUpgradeIntent
		proof.Predecessor.RegistryRevision = p.RegistryRevision
		proof.Target.ActivationCommand, proof.Target.RotationCommand = activationBytes, rotationBytes
		proof.Target.CenterLaunch, proof.Target.ProcessorLaunch = p.CenterLaunch, p.ProcessorLaunch
		if err := ordinaryVerifyAppliedProjection(ctx, tx, proof, contract, !fenced, true); err != nil {
			return err
		}
		root := filepath.Join(work, "data", "records-authority")
		state, err := recordauthority.LoadComposeState(root)
		if err != nil || state.MembershipVersion != 2 || state.MembershipRotation == nil || recordauthority.VerifyMembershipRotationReceipt(root, state) != nil {
			return errOrdinaryUpgrade
		}
		actualActivation, e1 := state.ActivationCommand.MarshalBinary()
		actualRotation, e2 := state.MembershipRotation.MarshalBinary()
		if e1 != nil || e2 != nil || !bytes.Equal(actualActivation, activationBytes) || !bytes.Equal(actualRotation, rotationBytes) {
			return errOrdinaryUpgrade
		}
	case 1:
		if err := ordinaryVerifyC81V1Projection(ctx, tx, p, activation, fenced); err != nil {
			return err
		}
	default:
		return errOrdinaryUpgrade
	}
	if (p.CatalogClass == ordinaryPredecessorC84Exact || p.CatalogClass == ordinaryPredecessorC85Exact || p.CatalogClass == ordinaryPredecessorC87Exact || p.CatalogClass == ordinaryPredecessorC88Exact || p.CatalogClass == ordinaryPredecessorC89Exact || p.CatalogClass == ordinaryPredecessorC90Exact || p.CatalogClass == ordinaryPredecessorC91Exact) && epoch != 2 {
		return errOrdinaryUpgrade
	}
	if err := tx.Commit(ctx); err != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

// A same-contract C87 predecessor still needs its signed live projection;
// the catalog alone does not establish that the existing launch is authorized.
func ordinaryVerifyCurrentC87Predecessor(ctx context.Context, conn *pgx.Conn, work string, p ordinaryPredecessorIntent, contract ordinaryTargetContract, activation, rotation []byte) error {
	if !p.RegistryOpened || p.RegistryRevision <= 0 {
		return errOrdinaryUpgrade
	}
	root := filepath.Join(work, "data", "records-authority")
	state, err := recordauthority.LoadComposeState(root)
	if err != nil || state.MembershipVersion != 2 || state.MembershipRotation == nil || recordauthority.VerifyMembershipRotationReceipt(root, state) != nil {
		return errOrdinaryUpgrade
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	var proof ordinaryUpgradeIntent
	proof.Predecessor.RegistryRevision = p.RegistryRevision
	proof.Target.ActivationCommand, proof.Target.RotationCommand = activation, rotation
	proof.Target.CenterLaunch, proof.Target.ProcessorLaunch = p.CenterLaunch, p.ProcessorLaunch
	if ordinaryVerifyAppliedProjection(ctx, tx, proof, contract, true, true) != nil || tx.Commit(ctx) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

// V1 can have no center row yet, but must not contain any partial V2 state.
func ordinaryVerifyC81V1Projection(ctx context.Context, tx pgx.Tx, p ordinaryPredecessorIntent, a recordplatform.ContractActivationProjectionCommandV1, fenced bool) error {
	return sourceLaunchVerifyV1Projection(ctx, tx, p, a, fenced, false)
}

// The source enrollment replay may already have installed its admission row;
// the enrollment checker separately verifies that row's exact identity.
func sourceLaunchVerifyV1Projection(ctx context.Context, tx pgx.Tx, p ordinaryPredecessorIntent, a recordplatform.ContractActivationProjectionCommandV1, fenced, allowSource bool) error {
	var valid bool
	err := tx.QueryRow(ctx, `select coalesce(
		s.deployment_id=$1 and s.active_profile='postgres_sync' and s.activation_sequence=1 and s.activation_mutation_id=$2
		and s.activation_plan_digest=$3 and s.activation_authorization_artifact_digest=$4 and s.activation_bundle_digest=$5
		and s.inventory_digest=$6 and s.approval_policy_digest=$7 and s.activation_adapter_policy_generation=$8
		and s.activation_adapter_policy_digest=$9 and s.drain_receipt_digest=$10 and s.activation_domain_identity_epoch=$11
		and s.activation_domain_identity_set_digest=$12 and s.active_adapter_policy_generation=$8 and s.active_adapter_policy_digest=$9
		and s.active_domain_identity_epoch=$11 and s.active_domain_identity_set_digest=$12
		and s.witnessed_ledger_sequence=$13 and s.witnessed_ledger_hash=$14 and s.last_domain_identity_sequence=$13
		and s.last_domain_identity_entry_hash=$14 and s.trust_revision=$15 and s.trust_head_hash=$16
		and s.minimum_fence_contract_version=$17, false)
		and ($25::boolean or not exists(select 1 from public.source_authority_admission))
		and not exists(select 1 from record_platform_internal.record_birth_lineage)
		and not exists(select 1 from record_platform_internal.compose_membership_transition)
		and not exists(select 1 from public.deployment_membership where deployment_id=$1 and project_id='default' and instance_id<>'compose-center')
		and not exists(select 1 from public.deployment_membership where instance_id='compose-processor')
		and not exists(select 1 from public.deployment_membership where instance_id='compose-center' and
		  (deployment_id,project_id,instance_kind,capability,deployment_epoch,fence_contract_version,load_balancer_admitted,queue_admitted)
		  is distinct from ($1,'default','api','records.runtime',1::bigint,1::bigint,true,false))
		and (($18::bigint=0 and not exists(select 1 from record_platform_internal.record_birth_launch_state))
		  or exists(select 1 from record_platform_internal.record_birth_launch_state l join public.app_acl_manifest_head h on h.singleton
		    where l.singleton and l.revision=$18 and l.runtime_principal=$19 and l.worker_principal=$20 and l.manifest_digest=h.manifest_digest
		    and l.center_binding=$21 and l.processor_binding=$22 and (l.opened=$23 or ($24::boolean and not l.opened))))
		from public.deployment_contract_state s where s.project_id='default'`,
		a.DeploymentID, a.ActivationMutationID, a.PlanDigest[:], a.AuthorizationArtifactDigest[:], a.ActivationBundleDigest[:], a.InventoryDigest[:], a.ApprovalPolicyDigest[:], int64(a.AdapterPolicyGeneration), a.AdapterPolicyDigest[:], a.DrainReceiptDigest[:], int64(a.IdentitySetEpoch), a.IdentitySetDigest[:], int64(a.WitnessedLedgerSequence), a.WitnessedLedgerHash[:], int64(a.TrustRevision), a.TrustHeadHash[:], int64(a.MinimumFenceContractVersion), p.RegistryRevision, composeRuntimeRole, composeDeletionWorkerRole, p.CenterLaunch, p.ProcessorLaunch, p.RegistryOpened, fenced, allowSource).Scan(&valid)
	if err != nil || !valid {
		return errOrdinaryUpgrade
	}
	return nil
}
