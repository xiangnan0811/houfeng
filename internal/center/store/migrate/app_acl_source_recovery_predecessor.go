package migrate

import (
	"bytes"
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"houfeng/db/migrations"
)

// VerifySourceRecoveryC84InTransaction verifies the exact C84 manifest,
// migration ledger and managed catalog in the caller's read-only repeatable
// read snapshot. The digest must come from the independently verified source
// capture. The caller owns the transaction and must discard the result if its
// commit fails. This observation does not authorize a recovery mutation.
func VerifySourceRecoveryC84InTransaction(ctx context.Context, tx pgx.Tx, expectedManifest [32]byte, states []AppACLMaintenanceRoleState) (AppACLManifestPersistedV1, error) {
	if ctx == nil || tx == nil || expectedManifest == ([32]byte{}) {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery C84 verification requires a transaction and predecessor manifest")
	}
	current, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("compile source recovery C84 contract: %w", err)
	}
	transitions, err := compileAppACLCurrentTransitions(current, appACLCurrentTransitionDefinitions)
	if err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("compile source recovery C84 transitions: %w", err)
	}
	observed, err := readAppACLMaintenanceSnapshotInTransaction(ctx, tx, states, current, transitions, false)
	if err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("verify source recovery C84 catalog: %w", err)
	}
	snapshot := observed.AppACLMaintenanceSnapshot
	if snapshot.LegacyC80 || len(snapshot.Manifest.Manifests) == 0 {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery requires the current C84 manifest")
	}
	latest := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1]
	if latest.ManifestDigest != expectedManifest || !bytes.Equal(latest.CanonicalMigrationSet, current.sources.canonicalSet) {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery C84 manifest differs from the verified predecessor")
	}
	return latest, nil
}

// VerifySourceRecoveryOriginInTransaction admits only a fresh C83 genesis and
// its source-bound C84 successor, with no legacy ledger-dependent APP facts.
// A zero expectedManifest is used for capture, where the head is measured in
// this snapshot; restore supplies the independently captured head. The caller
// must also verify the source domain and deployment projection and commit the
// read-only repeatable-read transaction before accepting this observation.
func VerifySourceRecoveryOriginInTransaction(ctx context.Context, tx pgx.Tx, expectedManifest [32]byte) (AppACLManifestPersistedV1, error) {
	if ctx == nil || tx == nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery origin requires a transaction")
	}
	current, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("compile source recovery origin contract: %w", err)
	}
	transitions, err := compileAppACLCurrentTransitions(current, appACLCurrentTransitionDefinitions)
	if err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("compile source recovery origin transitions: %w", err)
	}
	observed, err := readAppACLMaintenanceSnapshotInTransaction(ctx, tx, nil, current, transitions, false)
	if err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("verify source recovery origin catalog: %w", err)
	}
	snapshot := observed.AppACLMaintenanceSnapshot
	p83 := appACLCurrentTransitionForProfile(transitions, appACLCurrentProfileP83)
	if snapshot.LegacyC80 || p83 == nil || len(snapshot.Manifest.Manifests) != 2 {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery requires fresh C83 to C84 history")
	}
	first, latest := snapshot.Manifest.Manifests[0], snapshot.Manifest.Manifests[1]
	if first.ManifestRevision != 1 || latest.ManifestRevision != 2 ||
		!bytes.Equal(first.CanonicalMigrationSet, p83.predecessor.sources.canonicalSet) ||
		!bytes.Equal(latest.CanonicalMigrationSet, current.sources.canonicalSet) ||
		latest.PreviousManifestDigest != first.ManifestDigest ||
		(expectedManifest != ([32]byte{}) && latest.ManifestDigest != expectedManifest) {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery origin manifest differs")
	}
	var admitted bool
	err = tx.QueryRow(ctx, `select
		exists (select 1 from record_platform_internal.compose_source_membership_c84 a
			join record_platform_internal.compose_membership_transition t on t.singleton
			where a.singleton and a.predecessor_manifest=$1 and a.current_manifest=$2
			  and t.manifest_digest=$2 and t.migration_set_digest=$3)
		and not exists (select 1 from public.deletion_reservations where deletion_contract_version=1)
		and not exists (select 1 from public.record_purge_operations where deletion_contract_version=1)
		and not exists (select 1 from record_platform_internal.record_deletion_verified_entries)
		and not exists (select 1 from record_platform_internal.record_deletion_recovery_sessions)
		and not exists (select 1 from record_platform_internal.record_deletion_owner_commit_checks)
		and not exists (select 1 from record_platform_internal.record_deletion_effect_scopes where authority_kind in ('online_v1','recovery_v1'))
		and not exists (select 1 from public.deletion_replay_state where applied_ledger_sequence<>0 or applied_ledger_hash<>decode(repeat('00',32),'hex'))
		and not exists (select 1 from public.source_legacy_retirement_bindings)
		and not exists (select 1 from public.source_deletion_tombstones)`, first.ManifestDigest[:], latest.ManifestDigest[:], latest.MigrationSetDigest[:]).Scan(&admitted)
	if err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("read source recovery origin membership and history: %w", err)
	}
	if !admitted {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery origin membership or legacy history differs")
	}
	return latest, nil
}
