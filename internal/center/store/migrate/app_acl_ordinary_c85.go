package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/platformmigrate"
)

// ConvergeOrdinaryComposeC85 selects only the ordinary local Compose overlay.
// A nonzero predecessor pins the immediate C84 manifest on a cold carry.
func ConvergeOrdinaryComposeC85(ctx context.Context, db *pgxpool.Pool, runtimeRole, adminRole, deletionWorkerRole string, predecessor [32]byte) (AppACLManifestPersistedV1, error) {
	if db == nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("ordinary C85 convergence has no PostgreSQL pool")
	}
	dependencies := defaultAppACLCurrentConvergenceDependencies()
	dependencies.ordinaryC85 = true
	if predecessor != ([32]byte{}) {
		dependencies.ordinaryPredecessor = &predecessor
	}
	return convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, runtimeRole, adminRole, deletionWorkerRole, ordinaryComposeC85MigrationFS{}, ordinaryComposeC85Fragments(), dependencies)
}

func admitOrdinaryComposeC85(ctx context.Context, db *pgxpool.Pool, subject AppACLSubject) error {
	if db == nil {
		return fmt.Errorf("ordinary C85 admission has no PostgreSQL pool")
	}
	return admitAppACLCurrentWithDependencies(ctx, ordinaryComposeC85MigrationFS{}, ordinaryComposeC85Fragments(), defaultAppACLCurrentAdmissionDependencies(db), subject)
}

func AdmitOrdinaryComposeC85Runtime(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC85(ctx, db, AppACLSubjectCenterRuntime)
}

func AdmitOrdinaryComposeC85DeletionWorker(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC85(ctx, db, AppACLSubjectRecordDeletionWorker)
}

// ReadOrdinaryComposeC85SnapshotInTransaction accepts only exact C84 or C85
// in the caller's read-only repeatable-read transaction.
func ReadOrdinaryComposeC85SnapshotInTransaction(ctx context.Context, tx pgx.Tx) (OrdinaryComposeAppACLSnapshot, error) {
	if ctx == nil || tx == nil {
		return OrdinaryComposeAppACLSnapshot{}, fmt.Errorf("ordinary C85 snapshot transaction unavailable")
	}
	source, err := compileOrdinaryComposeC85Contract()
	if err != nil {
		return OrdinaryComposeAppACLSnapshot{}, err
	}
	transitions, err := compileAppACLCurrentTransitions(source, appACLCurrentTransitionDefinitions)
	if err != nil {
		return OrdinaryComposeAppACLSnapshot{}, err
	}
	if err := requireOrdinaryComposeC85AuthorityAbsent(ctx, tx, false); err != nil {
		return OrdinaryComposeAppACLSnapshot{}, err
	}
	return readAppACLMaintenanceSnapshotInTransaction(ctx, tx, nil, source, transitions, true)
}

func ProjectOrdinaryComposeC85MembershipV2(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, activation, rotation []byte, predecessor *[32]byte) ([]byte, error) {
	if predecessor != nil && *predecessor == ([32]byte{}) {
		return nil, fmt.Errorf("ordinary C85 projection predecessor is zero")
	}
	return projectComposeMembershipV2(ctx, db, roles, activation, rotation, predecessor, nil, true, false, false, false, false, false, false)
}

// This is called only by the migrator, before convergence, offline inventory,
// and projection. Fresh databases need not have the protected tables yet.
func requireOrdinaryComposeC85AuthorityAbsent(ctx context.Context, tx pgx.Tx, lock bool) error {
	for _, table := range []string{
		"public.source_authority_admission",
		"public.source_application_principals",
		"record_platform_internal.record_birth_lineage",
		"record_platform_internal.record_birth_keys",
		"record_platform_internal.record_birth_bindings",
		"record_platform_internal.record_birth_enabled",
	} {
		var present bool
		if err := tx.QueryRow(ctx, `select pg_catalog.to_regclass($1) is not null`, table).Scan(&present); err != nil {
			return fmt.Errorf("read ordinary C85 authority state: %w", err)
		}
		if !present {
			continue
		}
		if lock {
			if _, err := tx.Exec(ctx, `lock table `+table+` in share row exclusive mode nowait`); err != nil {
				return fmt.Errorf("lock ordinary C85 authority state: %w", err)
			}
		}
		var occupied bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from `+table+`)`).Scan(&occupied); err != nil {
			return fmt.Errorf("read ordinary C85 authority state: %w", err)
		}
		if occupied {
			return fmt.Errorf("ordinary C85 requires absent source and installed birth state")
		}
	}
	return nil
}

func requireOrdinaryComposeC85ClosedPredecessor(ctx context.Context, tx pgx.Tx, predecessor AppACLManifestPersistedV1) error {
	if _, err := tx.Exec(ctx, `lock table record_platform_internal.record_birth_launch_state in exclusive mode nowait`); err != nil {
		return fmt.Errorf("lock ordinary C84 predecessor launch: %w", err)
	}
	var valid bool
	if err := tx.QueryRow(ctx, `select exists (
		select 1 from record_platform_internal.record_birth_launch_state l
		join record_platform_internal.compose_membership_transition t on t.singleton
		where l.singleton and not l.opened and l.revision is not null and l.manifest_digest=$1
		  and t.activation_command is not null and t.rotation_command is not null
		  and t.rotation_receipt=record_platform_internal.record_platform_projection_cas_receipt_v1(t.rotation_command)
		  and record_platform_internal.compose_membership_matches_manifest(t.manifest_digest,t.migration_set_digest,$1,$2)
	)`, predecessor.ManifestDigest[:], predecessor.MigrationSetDigest[:]).Scan(&valid); err != nil {
		return fmt.Errorf("read ordinary C84 predecessor launch: %w", err)
	}
	if !valid {
		return fmt.Errorf("ordinary C85 requires the closed signed C84 predecessor launch")
	}
	return nil
}
