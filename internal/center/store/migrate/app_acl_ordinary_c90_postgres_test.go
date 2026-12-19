package migrate

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"houfeng/internal/center/platformmigrate"
)

func TestPostgresIntegrationOrdinaryComposeC90Genesis(t *testing.T) {
	ctx := context.Background()
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
	manifest, err := ConvergeOrdinaryComposeC90(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	_, activation, rotation, _ := composeMembershipFixture(t)
	receipt, err := ProjectOrdinaryComposeC90MembershipV2(ctx, db, roles, activation, rotation, nil)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := ProjectOrdinaryComposeC90MembershipV2(ctx, db, roles, activation, rotation, nil)
	if err != nil || !bytes.Equal(receipt, replay) {
		t.Fatalf("projection replay: %v", err)
	}
	runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
	worker := fixture.openRolePool(t, ctx, roles.DeletionWorker)
	if err := AdmitOrdinaryComposeC90Runtime(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC90DeletionWorker(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC89Runtime(ctx, runtime); err == nil {
		t.Fatal("C89 runtime admitted C90 database")
	}
	for _, role := range []string{roles.CenterRuntime, roles.DeletionWorker} {
		var granted bool
		if err := db.QueryRow(ctx, `select pg_catalog.has_function_privilege($1,'record_platform_internal.local_pdf_cleanup_eligible(text)','EXECUTE') or pg_catalog.has_table_privilege($1,'record_platform_internal.compose_membership_c90_binding','SELECT')`, role).Scan(&granted); err != nil || granted {
			t.Fatalf("private access for %s: %v", role, err)
		}
	}
	var workerRawSelect bool
	if err := db.QueryRow(ctx, `select pg_catalog.has_table_privilege($1,'public.record_export_jobs','SELECT')`, roles.DeletionWorker).Scan(&workerRawSelect); err != nil || workerRawSelect {
		t.Fatalf("worker raw table access: %v", err)
	}
	for _, signature := range []string{"record_platform_internal.local_pdf_cleanup_eligible(text)", "record_platform_internal.record_deletion_issuer_snapshot(text)", "public.local_portability_purge_prepare(bytea)"} {
		child, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var definition, body string
		if err := child.QueryRow(ctx, `select pg_catalog.pg_get_functiondef(p.oid),p.prosrc from pg_catalog.pg_proc p where p.oid=$1::regprocedure`, signature).Scan(&definition, &body); err != nil {
			t.Fatal(err)
		}
		if _, err := child.Exec(ctx, strings.Replace(definition, body, body+"\n-- drift\n", 1)); err != nil {
			t.Fatal(err)
		}
		if err := verifyOrdinaryComposeC90Catalog(ctx, child, roles.Migrator); err == nil {
			t.Fatalf("accepted drift in %s", signature)
		}
		if err := child.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
	again, err := ConvergeOrdinaryComposeC90(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil || again.ManifestDigest != manifest.ManifestDigest {
		t.Fatalf("genesis replay: %v", err)
	}
}

func TestPostgresIntegrationOrdinaryComposeC90ColdUpgrade(t *testing.T) {
	for _, start := range []string{"C84", "C85", "C87", "C88", "C89"} {
		t.Run(start, func(t *testing.T) {
			ctx := context.Background()
			fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
			db := fixture.openRolePool(t, ctx, fixture.migratorRole)
			roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
			activationValue, activation, rotation, _ := composeMembershipFixture(t)
			var predecessor AppACLManifestPersistedV1
			var receipt []byte
			var err error
			switch start {
			case "C84":
				predecessor, err = ConvergeAppACLCurrent(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker)
				if err == nil {
					receipt, err = ProjectComposeMembershipV2(ctx, db, roles, activation, rotation)
				}
			case "C85":
				predecessor, err = ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C87":
				predecessor, err = ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C88":
				predecessor, err = ConvergeOrdinaryComposeC88(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC88MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C89":
				predecessor, err = ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			}
			if err != nil {
				t.Fatalf("prepare predecessor: %v", err)
			}
			if start == "C89" {
				if _, err := db.Exec(ctx, `update record_platform_internal.record_trash_automation set enabled=true, enabled_at='2025-01-01 00:00:00+00', actor_id='prior-actor' where singleton`); err != nil {
					t.Fatal(err)
				}
			}
			center, processor := birthLaunchFixturePair(activationValue.DeploymentID, activationValue.ActivationBundleDigest, nil)
			revision := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), 0)
			birthLaunchOpen(t, ctx, db, revision)
			if _, err := ConvergeOrdinaryComposeC90(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest); err == nil {
				t.Fatal("accepted open predecessor")
			}
			birthLaunchClose(t, ctx, db, revision)
			wrong := predecessor.ManifestDigest
			wrong[0] ^= 1
			if _, err := ConvergeOrdinaryComposeC90(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, wrong); err == nil {
				t.Fatal("accepted wrong predecessor")
			}
			read, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := ReadOrdinaryComposeC90SnapshotInTransaction(ctx, read)
			if err != nil || snapshot.LegacyC84 != (start == "C84") || snapshot.LegacyC85 != (start == "C85") || snapshot.LegacyC87 != (start == "C87") || snapshot.LegacyC88 != (start == "C88") || snapshot.LegacyC89 != (start == "C89") {
				t.Fatalf("predecessor snapshot: %+v %v", snapshot, err)
			}
			if err := read.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			current, err := ConvergeOrdinaryComposeC90(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || current.PreviousManifestDigest != predecessor.ManifestDigest {
				t.Fatalf("upgrade: %v", err)
			}
			if start == "C89" {
				var preserved bool
				if err := db.QueryRow(ctx, `select enabled and enabled_at='2025-01-01 00:00:00+00'::timestamptz and actor_id='prior-actor' from record_platform_internal.record_trash_automation where singleton`).Scan(&preserved); err != nil || !preserved {
					t.Fatalf("C89 policy changed: %v", err)
				}
			}
			pending, err := ConvergeOrdinaryComposeC90(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || pending.ManifestDigest != current.ManifestDigest {
				t.Fatalf("pending replay: %v", err)
			}
			if _, err := ProjectOrdinaryComposeC90MembershipV2(ctx, db, roles, activation, rotation, nil); err == nil {
				t.Fatal("accepted unpinned projection")
			}
			if _, err := ProjectOrdinaryComposeC90MembershipV2(ctx, db, roles, activation, rotation, &wrong); err == nil {
				t.Fatal("accepted wrong projection pin")
			}
			got, err := ProjectOrdinaryComposeC90MembershipV2(ctx, db, roles, activation, rotation, &predecessor.ManifestDigest)
			if err != nil || !bytes.Equal(got, receipt) {
				t.Fatalf("projection: %v", err)
			}
			got, err = ProjectOrdinaryComposeC90MembershipV2(ctx, db, roles, activation, rotation, &predecessor.ManifestDigest)
			if err != nil || !bytes.Equal(got, receipt) {
				t.Fatalf("projection replay: %v", err)
			}
		})
	}
}
