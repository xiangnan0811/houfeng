package migrate

import (
	"context"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/db/migrations"
)

type appACLCurrentRuntimeAdmissionDependencies struct {
	beginTx               appACLRuntimeAdmissionBeginTx
	readManifest          func(context.Context, pgx.Tx) (AppACLManifestRuntimeSnapshotV1, error)
	readCatalog           func(context.Context, pgx.Tx, appACLEffectiveCatalogVerifierInput) (AppACLEffectiveCatalogSnapshotR1, error)
	verifyCatalog         func(AppACLEffectiveCatalogSnapshotR1, appACLEffectiveCatalogVerifierInput) error
	transitionDefinitions []appACLCurrentTransitionDefinition
	verifyRecoveryAnchor  func(context.Context, pgx.Tx, AppACLManifestPersistedV1) error
}

// AdmitAppACLCurrentRuntime admits a direct runtime login only when the
// manifest, ledger, and managed catalog exactly match this development build.
func AdmitAppACLCurrentRuntime(ctx context.Context, db *pgxpool.Pool) error {
	if db == nil {
		return fmt.Errorf("current app ACL runtime admission has no PostgreSQL pool")
	}
	return admitAppACLCurrentRuntimeWithDependencies(
		ctx,
		migrations.FS,
		appACLCurrentMigrationFragments,
		defaultAppACLCurrentAdmissionDependencies(db),
	)
}

// AdmitAppACLCurrentDeletionWorker admits a direct record-deletion worker
// login only when the latest manifest is the exact current v2 contract, its
// mandatory worker binding names session_user=current_user, and the managed
// catalog matches in the same REPEATABLE READ READ ONLY snapshot. It shares
// the runtime admission path; only the expected semantic subject differs.
func AdmitAppACLCurrentDeletionWorker(ctx context.Context, db *pgxpool.Pool) error {
	if db == nil {
		return fmt.Errorf("current app ACL deletion worker admission has no PostgreSQL pool")
	}
	return admitAppACLCurrentWithDependencies(
		ctx,
		migrations.FS,
		appACLCurrentMigrationFragments,
		defaultAppACLCurrentAdmissionDependencies(db),
		AppACLSubjectRecordDeletionWorker,
	)
}

func defaultAppACLCurrentAdmissionDependencies(db *pgxpool.Pool) appACLCurrentRuntimeAdmissionDependencies {
	return appACLCurrentRuntimeAdmissionDependencies{
		beginTx: func(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
			return db.BeginTx(ctx, options)
		},
		readManifest:         readAppACLManifestRuntimeSnapshotInTxV1,
		readCatalog:          readAppACLEffectiveCatalogSnapshotInTx,
		verifyCatalog:        verifyAppACLEffectiveCatalogSnapshot,
		verifyRecoveryAnchor: verifySourceRecoveryRuntimeAnchor,
		transitionDefinitions: cloneAppACLCurrentTransitionDefinitions(
			appACLCurrentTransitionDefinitions,
		),
	}
}

func admitAppACLCurrentRuntimeWithDependencies(
	ctx context.Context,
	migrationFS fs.FS,
	fragments []AppACLCurrentMigrationFragment,
	dependencies appACLCurrentRuntimeAdmissionDependencies,
) error {
	return admitAppACLCurrentWithDependencies(ctx, migrationFS, fragments, dependencies, AppACLSubjectCenterRuntime)
}

func admitAppACLCurrentWithDependencies(
	ctx context.Context,
	migrationFS fs.FS,
	fragments []AppACLCurrentMigrationFragment,
	dependencies appACLCurrentRuntimeAdmissionDependencies,
	expectedSubject AppACLSubject,
) error {
	if expectedSubject != AppACLSubjectCenterRuntime && expectedSubject != AppACLSubjectRecordDeletionWorker {
		return fmt.Errorf("current app ACL admission subject %q is not admissible", expectedSubject)
	}
	if migrationFS == nil {
		return fmt.Errorf("current app ACL runtime admission embedded migration filesystem is nil")
	}
	source, err := compileAppACLCurrentSourceContract(migrationFS, fragments)
	if err != nil {
		return fmt.Errorf("compile current app ACL runtime source contract: %w", err)
	}
	if err := dependencies.validate(); err != nil {
		return err
	}
	var transitions []appACLCurrentTransition
	if dependencies.transitionDefinitions != nil {
		transitions, err = compileAppACLCurrentTransitions(source, dependencies.transitionDefinitions)
		if err != nil {
			return fmt.Errorf("compile current app ACL runtime transitions: %w", err)
		}
	}

	tx, err := dependencies.beginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return fmt.Errorf("begin current app ACL runtime admission transaction: %w", err)
	}
	if tx == nil {
		return fmt.Errorf("begin current app ACL runtime admission transaction returned nil transaction")
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	manifestSnapshot, err := dependencies.readManifest(ctx, tx)
	if err != nil {
		return fmt.Errorf("read current app ACL runtime manifest: %w", err)
	}
	var manifest AppACLManifestPersistedV1
	var contract appACLEffectiveCatalogContract
	if dependencies.verifyRecoveryAnchor != nil && sourceRecoveryLedgerPresent(manifestSnapshot.AppliedMigrations) {
		recoverySource, compileErr := compileProtectedComposeRecoveryContract()
		if compileErr != nil {
			return fmt.Errorf("compile source recovery runtime contract: %w", compileErr)
		}
		manifest, contract, err = verifySourceRecoveryManifestShape(manifestSnapshot, source, recoverySource, transitions)
		if err == nil {
			var envelope appACLManifestRuntimeEnvelope
			envelope, err = validateAppACLManifestRuntimeEnvelope(manifestSnapshot)
			if err == nil {
				err = validateAppACLManifestRuntimeRoles(manifestSnapshot, envelope, expectedSubject)
			}
		}
	} else {
		manifest, contract, err = verifyAppACLCurrentManifestRuntimeSnapshot(manifestSnapshot, source, transitions, expectedSubject)
	}
	if err != nil {
		return fmt.Errorf("verify current app ACL runtime manifest: %w", err)
	}
	input, err := newAppACLEffectiveCatalogVerifierInput(contract, manifest.MigratorCatalogRole)
	if err != nil {
		return fmt.Errorf("build current app ACL runtime catalog verifier input: %w", err)
	}
	catalogSnapshot, err := dependencies.readCatalog(ctx, tx, input)
	if err != nil {
		return fmt.Errorf("read current app ACL runtime catalog: %w", err)
	}
	if err := validateAppACLRuntimeAdmissionSnapshotIdentity(manifestSnapshot, catalogSnapshot); err != nil {
		return err
	}
	if err := dependencies.verifyCatalog(catalogSnapshot, input); err != nil {
		return fmt.Errorf("verify current app ACL runtime catalog: %w", err)
	}
	if dependencies.verifyRecoveryAnchor != nil && sourceRecoveryLedgerPresent(manifestSnapshot.AppliedMigrations) {
		if err := dependencies.verifyRecoveryAnchor(ctx, tx, manifest); err != nil {
			return fmt.Errorf("verify source recovery runtime anchor: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit current app ACL runtime admission transaction: %w", err)
	}
	return nil
}

func (dependencies appACLCurrentRuntimeAdmissionDependencies) validate() error {
	checks := []struct {
		name    string
		missing bool
	}{
		{name: "transaction opener", missing: dependencies.beginTx == nil},
		{name: "manifest reader", missing: dependencies.readManifest == nil},
		{name: "catalog reader", missing: dependencies.readCatalog == nil},
		{name: "catalog verifier", missing: dependencies.verifyCatalog == nil},
	}
	for _, check := range checks {
		if check.missing {
			return fmt.Errorf("current app ACL runtime admission %s is nil", check.name)
		}
	}
	return nil
}
