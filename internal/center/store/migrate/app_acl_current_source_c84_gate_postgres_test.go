package migrate

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestSourceC84FreshGateOnlyAppliesToPendingC84(t *testing.T) {
	for _, historical := range []bool{false, true} {
		name := "current"
		if historical {
			name = "historical C83"
		}
		t.Run(name, func(t *testing.T) {
			fsys := appACLCurrentTransitionTestFS(t)
			fragments := appACLCurrentMigrationFragments
			if historical {
				delete(fsys, composeSourceMembershipMigration)
				fragments = nil
				for _, fragment := range appACLCurrentMigrationFragments {
					if fragment.Migration != composeSourceMembershipMigration {
						fragments = append(fragments, fragment)
					}
				}
			}
			stop := errors.New("fresh preflight reached")
			dependencies := appACLCurrentConvergenceTestDependencies()
			dependencies.readSourceAdmission = func(context.Context, pgx.Tx) (bool, error) {
				if historical {
					t.Fatal("historical target inspected the C84 source gate")
				}
				return true, nil
			}
			dependencies.rejectFresh = func(context.Context, pgx.Tx, appACLEffectiveCatalogContract) error { return stop }
			dependencies.ensureLedger = currentUnexpectedEnsureLedger(t, name)
			tx := &recordingAppACLCurrentConvergenceTx{fakeAppACLConvergenceTx: &fakeAppACLConvergenceTx{}}
			_, err := convergeAppACLCurrentWithDependencies(context.Background(), func(context.Context, pgx.TxOptions) (pgx.Tx, error) { return tx, nil },
				"houfeng_center_runtime", "houfeng_platform_admin", appACLCurrentTransitionBindingsV2[2].CatalogRole, fsys, fragments, dependencies)
			if historical {
				if !errors.Is(err, stop) {
					t.Fatalf("historical fresh preflight: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "source admission requires guarded C84 convergence") {
				t.Fatalf("fresh current target accepted a source row: %v", err)
			}
		})
	}
}

func TestPostgresIntegrationSourceC84ConvergenceBoundary(t *testing.T) {
	for _, lastMigration := range []string{agentOnlineUpgradeMigration, composeLocalRestoreMigration} {
		t.Run(lastMigration, func(t *testing.T) {
			ctx := context.Background()
			profile := appACLCurrentReleasedPostgresProfile(t, lastMigration)
			fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
			db := fixture.openRolePool(t, ctx, fixture.migratorRole)
			previous, _, _ := seedAppACLCurrentReleasedGenesis(t, ctx, fixture, db, profile)
			mode := "closed"
			if lastMigration == composeLocalRestoreMigration {
				mode = "active"
			}
			if _, err := db.Exec(ctx, `insert into public.source_authority_admission
				(singleton,deployment_id,witness_domain_id,witness_system_identifier,witness_database_oid,witness_database_name,witness_identity_epoch,generation,mode)
				values(true,'dp-'||repeat('a',64),'rd-'||repeat('b',64),'1',1,'source_fixture',1,1,$1)`, mode); err != nil {
				t.Fatal(err)
			}
			assertUnchanged := func() {
				t.Helper()
				var head []byte
				var c84Applied, c84Table bool
				if err := db.QueryRow(ctx, `select h.manifest_digest,
					exists(select 1 from public.schema_migrations where name=$1),
					pg_catalog.to_regclass('record_platform_internal.compose_source_membership_c84') is not null
					from public.app_acl_manifest_head h where h.singleton`, composeSourceMembershipMigration).Scan(&head, &c84Applied, &c84Table); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(head, previous.ManifestDigest[:]) || c84Applied || c84Table {
					t.Fatal("refused C84 convergence changed the manifest, ledger, or catalog")
				}
			}
			_, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
			if err == nil || !strings.Contains(err.Error(), "source admission requires guarded C84 convergence") {
				t.Fatalf("generic convergence accepted an admitted source: %v", err)
			}
			assertUnchanged()

			wrong := previous.ManifestDigest
			wrong[0] ^= 1
			_, err = ConvergeSourceComposeAppACLCurrentC84(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, wrong)
			if err == nil {
				t.Fatal("source convergence accepted a different predecessor")
			}
			assertUnchanged()

			current, err := ConvergeSourceComposeAppACLCurrentC84(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, previous.ManifestDigest)
			if lastMigration != composeLocalRestoreMigration {
				if err == nil {
					t.Fatal("source convergence accepted a predecessor older than C83")
				}
				assertUnchanged()
				return
			}
			if err != nil || current.PreviousManifestDigest != previous.ManifestDigest {
				t.Fatalf("source C83 to C84 convergence: %v", err)
			}
			replay, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
			if err != nil || replay.ManifestDigest != current.ManifestDigest {
				t.Fatalf("generic current replay: %v", err)
			}
			replay, err = ConvergeSourceComposeAppACLCurrentC84(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, previous.ManifestDigest)
			if err != nil || replay.ManifestDigest != current.ManifestDigest {
				t.Fatalf("source current replay: %v", err)
			}
			if _, err := ConvergeSourceComposeAppACLCurrentC84(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, wrong); err == nil {
				t.Fatal("source replay accepted a different predecessor")
			}
		})
	}
}
