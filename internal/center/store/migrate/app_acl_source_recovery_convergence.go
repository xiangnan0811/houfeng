package migrate

import (
	"bytes"
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/db/migrations"
)

// ConvergeSourceRecoveryC85 installs the source-only recovery edge over the
// independently captured C84 manifest. The caller holds the recovery fence
// and supplies the digest from its verified final capture. The pool must use
// the isolated target's direct PostgreSQL bootstrap login; the C84 manifest
// supplies the existing migrator and application role bindings.
func ConvergeSourceRecoveryC85(ctx context.Context, db *pgxpool.Pool, expectedC84Manifest [32]byte) (AppACLManifestPersistedV1, error) {
	if ctx == nil || db == nil || expectedC84Manifest == ([32]byte{}) {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery C85 convergence requires a pool and verified C84 manifest")
	}
	predecessor, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	transitions, err := compileAppACLCurrentTransitions(predecessor, appACLCurrentTransitionDefinitions)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	successor, err := compileProtectedComposeRecoveryContract()
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	var result AppACLManifestPersistedV1
	err = retryAppACLConvergence(ctx, func() error {
		tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		result, err = convergeSourceRecoveryC85InTx(ctx, tx, expectedC84Manifest, predecessor, successor, transitions)
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	})
	if err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("converge source recovery C85: %w", err)
	}
	return result, nil
}

func convergeSourceRecoveryC85InTx(ctx context.Context, tx pgx.Tx, expected [32]byte, predecessor, successor appACLCurrentSourceContract, transitions []appACLCurrentTransition) (AppACLManifestPersistedV1, error) {
	if _, err := tx.Exec(ctx, appACLConvergenceHardenedSearchPathSQL); err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, appACLSchemaAdvisoryLockV1); err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	if err := lockAppACLConvergenceLedgerInTx(ctx, tx); err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	if _, err := readAppACLManifestHeadForUpdateV1(ctx, tx); err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	snapshot, err := readAppACLManifestRuntimeSnapshotInTxV1(ctx, tx)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	envelope, err := validateAppACLManifestRuntimeEnvelope(snapshot)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	var bootstrap bool
	if err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_roles where oid=10 and rolname=session_user and current_user=session_user and rolsuper and rolcanlogin)`).Scan(&bootstrap); err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	if !bootstrap {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery requires the direct PostgreSQL bootstrap login")
	}
	if bytes.Equal(envelope.Latest.CanonicalMigrationSet, successor.sources.canonicalSet) {
		latest, contract, err := verifySourceRecoveryManifestShape(snapshot, predecessor, successor, transitions)
		if err != nil {
			return AppACLManifestPersistedV1{}, err
		}
		if latest.PreviousManifestDigest != expected {
			return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery C85 predecessor differs from verified capture")
		}
		if err := verifySourceRecoveryConvergenceCatalog(ctx, tx, successor, contract, latest.MigratorCatalogRole); err != nil {
			return AppACLManifestPersistedV1{}, err
		}
		return latest, nil
	}
	if envelope.Latest.ManifestDigest != expected || envelope.Version != AppACLPrivilegeSetV2 {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery requires the verified C84 head")
	}
	priorContract, err := compileAppACLCurrentCatalogContract(predecessor, snapshot.DatabaseName, envelope.PrivilegeSet.RoleBindings, envelope.Latest.MigratorCatalogRole)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	priorPrivileges, err := canonicalPrivilegeSetBodyForBindings(priorContract.RoleBindings, priorContract.Privileges)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	shape, err := classifyAppACLCurrentManifestShape(predecessor, transitions, snapshot.AppliedMigrations, snapshot.Manifests, snapshot.Head, priorPrivileges, envelope.Latest.MigratorCatalogRole, snapshot.DatabaseName, envelope.PrivilegeSet.RoleBindings)
	if err != nil || shape.kind == appACLCurrentManifestShapePredecessor {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery requires exact C84 manifest and ledger: %v", err)
	}
	if err := verifySourceRecoveryConvergenceCatalog(ctx, tx, predecessor, priorContract, envelope.Latest.MigratorCatalogRole); err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("verify source recovery predecessor catalog: %w", err)
	}
	var sourceClosed bool
	if err := tx.QueryRow(ctx, `select exists(select 1 from public.source_authority_admission s
		join record_platform_internal.compose_source_membership_c84 c using(singleton)
		where s.singleton and s.mode='closed' and s.generation=1 and s.recovery_id is null
		  and c.current_manifest=$1 and c.source_admission=(to_jsonb(s)||'{"mode":"active"}'::jsonb))`, expected[:]).Scan(&sourceClosed); err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("read source recovery predecessor admission: %w", err)
	}
	if !sourceClosed {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery requires the exact closed C84 source predecessor")
	}
	contract, err := compileAppACLCurrentCatalogContract(successor, snapshot.DatabaseName, envelope.PrivilegeSet.RoleBindings, envelope.Latest.MigratorCatalogRole)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	privileges, err := canonicalPrivilegeSetBodyForBindings(contract.RoleBindings, contract.Privileges)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	if err := applyPendingMigrationSourcesInTx(ctx, tx, successor.sources, snapshot.AppliedMigrations); err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	if err := applyAppACLConvergenceDCLForContractInTx(ctx, tx, contract); err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	if _, err := tx.Exec(ctx, `grant execute on function record_platform_internal.source_compose_recovery_matches(), record_platform_internal.source_compose_recovery_manifest_matches(bytea,bytea,bytea,bytea) to `+pgx.Identifier{envelope.Latest.MigratorCatalogRole}.Sanitize()); err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("grant source recovery matcher to manifest migrator: %w", err)
	}
	if err := verifySourceRecoveryConvergenceCatalog(ctx, tx, successor, contract, envelope.Latest.MigratorCatalogRole); err != nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("verify source recovery successor catalog: %w", err)
	}
	inserted, err := insertAppACLManifestSuccessorV1(ctx, tx, envelope.Latest, successor.sources.canonicalSet, privileges)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	snapshot, err = readAppACLManifestRuntimeSnapshotInTxV1(ctx, tx)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	latest, _, err := verifySourceRecoveryManifestShape(snapshot, predecessor, successor, transitions)
	if err != nil {
		return AppACLManifestPersistedV1{}, err
	}
	if latest.ManifestDigest != inserted.ManifestDigest || latest.PreviousManifestDigest != expected {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery successor readback differs")
	}
	return latest, nil
}

func verifySourceRecoveryConvergenceCatalog(ctx context.Context, tx pgx.Tx, source appACLCurrentSourceContract, contract appACLEffectiveCatalogContract, owner string) error {
	input, err := newAppACLEffectiveCatalogVerifierInput(contract, owner)
	if err != nil {
		return err
	}
	if err := rejectMisplacedAppACLManagedObjectForContractInTx(ctx, tx, contract); err != nil {
		return err
	}
	if err := rejectNonPublicAppACLLegacyLedgerForContractInTx(ctx, tx, source.sources, contract, owner); err != nil {
		return err
	}
	catalog, err := readAppACLEffectiveCatalogSnapshotInTx(ctx, tx, input)
	if err != nil {
		return err
	}
	return verifyAppACLEffectiveCatalogSnapshot(catalog, input)
}
