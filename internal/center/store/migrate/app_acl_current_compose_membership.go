package migrate

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/db/migrations"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordplatform"
)

// ProjectComposeMembershipV2 verifies the executable's current APP contract
// and projects the signed Compose successor in the same serializable transaction.
// A returned receipt is usable only because the transaction has committed.
func ProjectComposeMembershipV2(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, activation, rotation []byte) ([]byte, error) {
	return projectComposeMembershipV2(ctx, db, roles, activation, rotation, nil, nil, false, false, false, false, false, false, false)
}

// ProjectOrdinaryComposeMembershipV2 binds an exact C83 predecessor to its
// direct C84 successor before projecting the ordinary Compose inventory.
func ProjectOrdinaryComposeMembershipV2(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, activation, rotation []byte, predecessorManifest [32]byte) ([]byte, error) {
	if predecessorManifest == ([32]byte{}) {
		return nil, fmt.Errorf("ordinary Compose inventory requires a predecessor manifest")
	}
	return projectComposeMembershipV2(ctx, db, roles, activation, rotation, &predecessorManifest, nil, false, false, false, false, false, false, false)
}

// SourceComposeMembershipC84 identifies the sealed source preparation and the
// enrolled witness which authorize one C83 to C84 membership projection.
type SourceComposeMembershipC84 struct {
	Activation, Rotation                    []byte
	RID                                     string
	IntentDigest, PredecessorManifest       [32]byte
	PreparedRevision                        int64
	CenterPredecessor, ProcessorPredecessor []byte
	CenterTarget, ProcessorTarget           []byte
	WitnessID, WitnessSystemIdentifier      string
	WitnessOID                              uint32
	WitnessDatabase                         string
	WitnessEpoch                            int64
	EnrollmentActivation                    [32]byte
}

func ProjectSourceComposeMembershipC84(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, p SourceComposeMembershipC84) ([]byte, error) {
	return projectComposeMembershipV2(ctx, db, roles, p.Activation, p.Rotation, &p.PredecessorManifest, &p, false, false, false, false, false, false, false)
}

func projectComposeMembershipV2(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, activation, rotation []byte, predecessorManifest *[32]byte, sourceProjection *SourceComposeMembershipC84, ordinaryC85, ordinaryC87, ordinaryC88, ordinaryC89, ordinaryC90, ordinaryC91, ordinaryC92 bool) ([]byte, error) {
	if db == nil {
		return nil, fmt.Errorf("Compose inventory has no PostgreSQL pool")
	}
	if err := roles.Validate(); err != nil {
		return nil, fmt.Errorf("invalid Compose inventory roles: %w", err)
	}
	migrationFS := fs.FS(migrations.FS)
	fragments := appACLCurrentMigrationFragments
	if ordinaryC92 {
		migrationFS = ordinaryComposeC92MigrationFS{}
		fragments = ordinaryComposeC92Fragments()
	} else if ordinaryC91 {
		migrationFS = ordinaryComposeC91MigrationFS{}
		fragments = ordinaryComposeC91Fragments()
	} else if ordinaryC90 {
		migrationFS = ordinaryComposeC90MigrationFS{}
		fragments = ordinaryComposeC90Fragments()
	} else if ordinaryC85 {
		migrationFS = ordinaryComposeC85MigrationFS{}
		fragments = ordinaryComposeC85Fragments()
	} else if ordinaryC87 {
		migrationFS = ordinaryComposeC87MigrationFS{}
		fragments = ordinaryComposeC87Fragments()
	} else if ordinaryC88 {
		migrationFS = ordinaryComposeC88MigrationFS{}
		fragments = ordinaryComposeC88Fragments()
	} else if ordinaryC89 {
		migrationFS = ordinaryComposeC89MigrationFS{}
		fragments = ordinaryComposeC89Fragments()
	}
	source, err := compileAppACLCurrentSourceContract(migrationFS, fragments)
	if err != nil {
		return nil, fmt.Errorf("compile Compose inventory source: %w", err)
	}
	transitions, err := compileAppACLCurrentTransitions(source, appACLCurrentTransitionDefinitions)
	if err != nil {
		return nil, fmt.Errorf("compile Compose inventory transitions: %w", err)
	}
	var receipt []byte
	err = retryAppACLConvergence(ctx, func() error {
		tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
		if err != nil {
			return fmt.Errorf("begin Compose inventory transaction: %w", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, appACLConvergenceHardenedSearchPathSQL); err != nil {
			return fmt.Errorf("set Compose inventory search path: %w", err)
		}
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, appACLSchemaAdvisoryLockV1); err != nil {
			return fmt.Errorf("lock Compose inventory schema: %w", err)
		}
		if ordinaryC85 || ordinaryC87 || ordinaryC88 || ordinaryC89 || ordinaryC90 || ordinaryC91 || ordinaryC92 {
			if err := requireOrdinaryComposeC85AuthorityAbsent(ctx, tx, true); err != nil {
				return err
			}
		}
		if err := lockAppACLConvergenceLedgerInTx(ctx, tx); err != nil {
			return fmt.Errorf("lock Compose inventory migration ledger: %w", err)
		}
		if _, err := readAppACLManifestHeadForUpdateV1(ctx, tx); err != nil {
			return fmt.Errorf("lock Compose inventory manifest: %w", err)
		}
		snapshot, err := readAppACLManifestRuntimeSnapshotInTxV1(ctx, tx)
		if err != nil {
			return err
		}
		if snapshot.SessionUser != roles.Migrator || snapshot.CurrentUser != roles.Migrator {
			return fmt.Errorf("Compose inventory requires direct migrator login")
		}
		envelope, err := validateAppACLManifestRuntimeEnvelope(snapshot)
		if err != nil {
			return err
		}
		if envelope.Latest.MigratorCatalogRole != roles.Migrator || envelope.Version != AppACLPrivilegeSetV2 {
			return fmt.Errorf("Compose inventory manifest migrator or privilege version mismatch")
		}
		bindings := []AppACLRoleBinding{
			{Subject: AppACLSubjectCenterRuntime, CatalogRole: roles.CenterRuntime},
			{Subject: AppACLSubjectPlatformAdmin, CatalogRole: roles.PlatformAdmin},
			{Subject: AppACLSubjectRecordDeletionWorker, CatalogRole: roles.DeletionWorker},
		}
		contract, err := compileAppACLCurrentCatalogContract(source, snapshot.DatabaseName, bindings, roles.Migrator)
		if err != nil {
			return fmt.Errorf("compile Compose inventory catalog: %w", err)
		}
		privileges, err := canonicalPrivilegeSetBodyForBindings(contract.RoleBindings, contract.Privileges)
		if err != nil {
			return fmt.Errorf("compile Compose inventory privileges: %w", err)
		}
		shape, err := classifyAppACLCurrentManifestShape(source, transitions, snapshot.AppliedMigrations, snapshot.Manifests, snapshot.Head, privileges, roles.Migrator, snapshot.DatabaseName, contract.RoleBindings)
		if err != nil {
			return fmt.Errorf("verify Compose inventory manifest: %w", err)
		}
		if shape.kind == appACLCurrentManifestShapePredecessor {
			return fmt.Errorf("Compose inventory requires current successor manifest")
		}
		if ordinaryC92 {
			if predecessorManifest == nil {
				if shape.kind != appACLCurrentManifestShapeGenesis {
					return fmt.Errorf("ordinary C92 projection requires its predecessor manifest")
				}
			} else if *predecessorManifest == ([32]byte{}) || shape.kind != appACLCurrentManifestShapeSuccessor ||
				shape.transition == nil || len(snapshot.Manifests) < 2 ||
				snapshot.Manifests[len(snapshot.Manifests)-2].ManifestDigest != *predecessorManifest ||
				shape.latest.PreviousManifestDigest != *predecessorManifest ||
				!ordinaryC92TransitionSuffix(*shape.transition) {
				return fmt.Errorf("ordinary C92 projection requires an exact ordinary predecessor edge")
			}
		} else if ordinaryC91 {
			if predecessorManifest == nil {
				if shape.kind != appACLCurrentManifestShapeGenesis {
					return fmt.Errorf("ordinary C91 projection requires its predecessor manifest")
				}
			} else if *predecessorManifest == ([32]byte{}) || shape.kind != appACLCurrentManifestShapeSuccessor ||
				shape.transition == nil || len(snapshot.Manifests) < 2 ||
				snapshot.Manifests[len(snapshot.Manifests)-2].ManifestDigest != *predecessorManifest ||
				shape.latest.PreviousManifestDigest != *predecessorManifest ||
				!ordinaryC91TransitionSuffix(*shape.transition) {
				return fmt.Errorf("ordinary C91 projection requires an exact ordinary predecessor edge")
			}
		} else if ordinaryC90 {
			if predecessorManifest == nil {
				if shape.kind != appACLCurrentManifestShapeGenesis {
					return fmt.Errorf("ordinary C90 projection requires its predecessor manifest")
				}
			} else if *predecessorManifest == ([32]byte{}) || shape.kind != appACLCurrentManifestShapeSuccessor ||
				shape.transition == nil || len(snapshot.Manifests) < 2 ||
				snapshot.Manifests[len(snapshot.Manifests)-2].ManifestDigest != *predecessorManifest ||
				shape.latest.PreviousManifestDigest != *predecessorManifest ||
				!(equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC90Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC89Migration, ordinaryComposeC90Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC88Migration, ordinaryComposeC89Migration, ordinaryComposeC90Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC87Migration, ordinaryComposeC88Migration, ordinaryComposeC89Migration, ordinaryComposeC90Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC85Migration, ordinaryComposeC87Migration, ordinaryComposeC88Migration, ordinaryComposeC89Migration, ordinaryComposeC90Migration})) {
				return fmt.Errorf("ordinary C90 projection requires the exact C84, C85, C87, C88 or C89 manifest edge")
			}
		} else if ordinaryC89 {
			if predecessorManifest == nil {
				if shape.kind != appACLCurrentManifestShapeGenesis {
					return fmt.Errorf("ordinary C89 projection requires its predecessor manifest")
				}
			} else if *predecessorManifest == ([32]byte{}) || shape.kind != appACLCurrentManifestShapeSuccessor ||
				shape.transition == nil || len(snapshot.Manifests) < 2 ||
				snapshot.Manifests[len(snapshot.Manifests)-2].ManifestDigest != *predecessorManifest ||
				shape.latest.PreviousManifestDigest != *predecessorManifest ||
				!(equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC89Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC88Migration, ordinaryComposeC89Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC87Migration, ordinaryComposeC88Migration, ordinaryComposeC89Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC85Migration, ordinaryComposeC87Migration, ordinaryComposeC88Migration, ordinaryComposeC89Migration})) {
				return fmt.Errorf("ordinary C89 projection requires the exact C84, C85, C87 or C88 manifest edge")
			}
		} else if ordinaryC88 {
			if predecessorManifest == nil {
				if shape.kind != appACLCurrentManifestShapeGenesis {
					return fmt.Errorf("ordinary C88 projection requires its predecessor manifest")
				}
			} else if *predecessorManifest == ([32]byte{}) || shape.kind != appACLCurrentManifestShapeSuccessor ||
				shape.transition == nil || len(snapshot.Manifests) < 2 ||
				snapshot.Manifests[len(snapshot.Manifests)-2].ManifestDigest != *predecessorManifest ||
				shape.latest.PreviousManifestDigest != *predecessorManifest ||
				!(equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC88Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC87Migration, ordinaryComposeC88Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC85Migration, ordinaryComposeC87Migration, ordinaryComposeC88Migration})) {
				return fmt.Errorf("ordinary C88 projection requires the exact C84, C85 or C87 manifest edge")
			}
		} else if ordinaryC87 {
			if predecessorManifest == nil {
				if shape.kind != appACLCurrentManifestShapeGenesis {
					return fmt.Errorf("ordinary C87 projection requires its predecessor manifest")
				}
			} else if *predecessorManifest == ([32]byte{}) || shape.kind != appACLCurrentManifestShapeSuccessor ||
				shape.transition == nil || len(snapshot.Manifests) < 2 ||
				snapshot.Manifests[len(snapshot.Manifests)-2].ManifestDigest != *predecessorManifest ||
				shape.latest.PreviousManifestDigest != *predecessorManifest ||
				!(equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC87Migration}) ||
					equalAppACLCurrentMigrationNames(shape.transition.successor.names, []string{ordinaryComposeC85Migration, ordinaryComposeC87Migration})) {
				return fmt.Errorf("ordinary C87 projection requires the exact C84 or C85 manifest edge")
			}
		} else if ordinaryC85 {
			if predecessorManifest == nil {
				if shape.kind != appACLCurrentManifestShapeGenesis {
					return fmt.Errorf("ordinary C85 projection requires its predecessor manifest")
				}
			} else if shape.kind != appACLCurrentManifestShapeSuccessor || shape.transition == nil ||
				shape.transition.profile != appACLCurrentProfileP84 || len(snapshot.Manifests) < 2 ||
				snapshot.Manifests[len(snapshot.Manifests)-2].ManifestDigest != *predecessorManifest ||
				shape.latest.PreviousManifestDigest != *predecessorManifest {
				return fmt.Errorf("ordinary C85 projection requires the exact C84 manifest edge")
			}
		} else if predecessorManifest != nil {
			if shape.kind != appACLCurrentManifestShapeSuccessor || shape.transition == nil ||
				shape.transition.profile != appACLCurrentProfileP83 ||
				len(shape.transition.successor.names) != 1 || shape.transition.successor.names[0] != composeSourceMembershipMigration ||
				len(snapshot.Manifests) < 2 || snapshot.Manifests[len(snapshot.Manifests)-2].ManifestDigest != *predecessorManifest ||
				shape.latest.PreviousManifestDigest != *predecessorManifest {
				return fmt.Errorf("Compose inventory requires the exact C83 to C84 manifest edge")
			}
		}
		input, err := newAppACLEffectiveCatalogVerifierInput(contract, roles.Migrator)
		if err != nil {
			return err
		}
		catalog, err := readAppACLEffectiveCatalogSnapshotInTx(ctx, tx, input)
		if err != nil {
			return fmt.Errorf("read Compose inventory catalog: %w", err)
		}
		if err := verifyAppACLEffectiveCatalogSnapshot(catalog, input); err != nil {
			return fmt.Errorf("verify Compose inventory catalog: %w", err)
		}
		var tentative []byte
		if sourceProjection != nil {
			p := sourceProjection
			if err := tx.QueryRow(ctx, `select record_platform_internal.project_source_compose_membership_c84($1::bytea,$2::bytea,$3::text,$4::bytea,$5::bytea,$6::bigint,$7::bytea,$8::bytea,$9::text,$10::text,$11::oid,$12::text,$13::bigint,$14::bytea,$15::bytea,$16::bytea)`, activation, rotation, p.RID, p.IntentDigest[:], p.PredecessorManifest[:], p.PreparedRevision, p.CenterPredecessor, p.ProcessorPredecessor, p.WitnessID, p.WitnessSystemIdentifier, p.WitnessOID, p.WitnessDatabase, p.WitnessEpoch, p.EnrollmentActivation[:], p.CenterTarget, p.ProcessorTarget).Scan(&tentative); err != nil {
				return fmt.Errorf("project source Compose inventory: %w", err)
			}
		} else {
			if predecessorManifest != nil {
				binder := `select record_platform_internal.bind_compose_membership_c84($1::bytea,$2::bytea,$3::bytea)`
				if ordinaryC92 {
					binder = `select record_platform_internal.bind_compose_membership_c92($1::bytea,$2::bytea,$3::bytea)`
				} else if ordinaryC91 {
					binder = `select record_platform_internal.bind_compose_membership_c91($1::bytea,$2::bytea,$3::bytea)`
				} else if ordinaryC90 {
					binder = `select record_platform_internal.bind_compose_membership_c90($1::bytea,$2::bytea,$3::bytea)`
				} else if ordinaryC85 {
					binder = `select record_platform_internal.bind_compose_membership_c85($1::bytea,$2::bytea,$3::bytea)`
				} else if ordinaryC87 {
					binder = `select record_platform_internal.bind_compose_membership_c87($1::bytea,$2::bytea,$3::bytea)`
				} else if ordinaryC88 {
					binder = `select record_platform_internal.bind_compose_membership_c88($1::bytea,$2::bytea,$3::bytea)`
				} else if ordinaryC89 {
					binder = `select record_platform_internal.bind_compose_membership_c89($1::bytea,$2::bytea,$3::bytea)`
				}
				if _, err := tx.Exec(ctx, binder, predecessorManifest[:], activation, rotation); err != nil {
					return fmt.Errorf("bind ordinary Compose inventory: %w", err)
				}
			}
			if err := tx.QueryRow(ctx, `select public.record_platform_compose_inventory_upgrade($1::bytea,$2::bytea)`, activation, rotation).Scan(&tentative); err != nil {
				return fmt.Errorf("project Compose inventory: %w", err)
			}
		}
		expectedReceipt := recordplatform.ProjectionCASReceiptDigestV1(rotation)
		if !bytes.Equal(tentative, expectedReceipt[:]) {
			return fmt.Errorf("Compose inventory returned invalid receipt")
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit Compose inventory transaction: %w", err)
		}
		receipt = tentative
		return nil
	})
	if err != nil {
		return nil, err
	}
	return receipt, nil
}
