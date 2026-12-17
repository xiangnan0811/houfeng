package migrate

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/platformmigrate"
)

func TestPostgresIntegrationOrdinaryComposeC89Genesis(t *testing.T) {
	ctx := context.Background()
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
	manifest, err := ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	_, activation, rotation, _ := composeMembershipFixture(t)
	receipt, err := ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, activation, rotation, nil)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, activation, rotation, nil)
	if err != nil || !bytes.Equal(receipt, replay) {
		t.Fatalf("genesis projection replay: %v", err)
	}
	runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
	worker := fixture.openRolePool(t, ctx, roles.DeletionWorker)
	if err := AdmitOrdinaryComposeC89Runtime(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC89DeletionWorker(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC89DeletionWorker(ctx, runtime); err == nil {
		t.Fatal("runtime admitted as worker")
	}
	for _, tc := range []struct {
		role, function string
		allowed        bool
	}{
		{roles.CenterRuntime, "public.record_trash_policy(jsonb)", true},
		{roles.CenterRuntime, "public.record_deletion_policy_issue(bytea)", true},
		{roles.DeletionWorker, "public.record_trash_policy(jsonb)", false},
		{roles.PlatformAdmin, "public.record_deletion_policy_issue(bytea)", false},
	} {
		var got bool
		if err := db.QueryRow(ctx, `select pg_catalog.has_function_privilege($1,$2,'EXECUTE')`, tc.role, tc.function).Scan(&got); err != nil || got != tc.allowed {
			t.Fatalf("execute %s as %s: %t: %v", tc.function, tc.role, got, err)
		}
	}
	if _, err := runtime.Exec(ctx, `select * from record_platform_internal.record_trash_policy_settings`); err == nil {
		t.Fatal("runtime can read private policy table")
	}
	for _, table := range []string{"record_trash_automation", "record_trash_grace", "compose_membership_c89_binding"} {
		var granted bool
		if err := db.QueryRow(ctx, `select pg_catalog.has_table_privilege($1, 'record_platform_internal.' || $2, 'SELECT')`, roles.CenterRuntime, table).Scan(&granted); err != nil || granted {
			t.Fatalf("runtime has private table access to %s: %v", table, err)
		}
		if err := db.QueryRow(ctx, `select pg_catalog.has_table_privilege($1, 'record_platform_internal.' || $2, 'SELECT')`, roles.DeletionWorker, table).Scan(&granted); err != nil || granted {
			t.Fatalf("worker has private table access to %s: %v", table, err)
		}
	}
	if err := AdmitOrdinaryComposeC88Runtime(ctx, runtime); err == nil {
		t.Fatal("historical C88 runtime admitted C89 database")
	}
	var publicGrant bool
	if err := db.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_proc p join pg_catalog.pg_namespace n on n.oid=p.pronamespace cross join lateral pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) a where n.nspname='public' and p.proname in ('record_trash_policy','record_deletion_policy_issue') and a.grantee=0 and a.privilege_type='EXECUTE')`).Scan(&publicGrant); err != nil || publicGrant {
		t.Fatalf("policy entry points granted to PUBLIC: %t: %v", publicGrant, err)
	}
	child, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Rollback(ctx)
	var definition, body string
	if err := child.QueryRow(ctx, `select pg_get_functiondef(p.oid),p.prosrc from pg_catalog.pg_proc p where p.oid='public.record_trash_policy(jsonb)'::regprocedure`).Scan(&definition, &body); err != nil {
		t.Fatal(err)
	}
	if _, err := child.Exec(ctx, strings.Replace(definition, body, body+"\n-- drift\n", 1)); err != nil {
		t.Fatal(err)
	}
	if err := verifyOrdinaryComposeC89Catalog(ctx, child, roles.Migrator); err == nil {
		t.Fatal("accepted changed policy function")
	}
	if err := child.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	child, err = db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := child.Exec(ctx, `alter table record_platform_internal.record_trash_automation alter column enabled set default true`); err != nil {
		t.Fatal(err)
	}
	if err := verifyOrdinaryComposeC89Catalog(ctx, child, roles.Migrator); err == nil {
		t.Fatal("accepted changed automation default")
	}
	if err := child.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var enabled bool
	if err := db.QueryRow(ctx, `select enabled from record_platform_internal.record_trash_automation where singleton`).Scan(&enabled); err != nil || enabled {
		t.Fatalf("migration activated policy or missed defaults: %v", err)
	}
	again, err := ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil || again.ManifestDigest != manifest.ManifestDigest {
		t.Fatalf("genesis convergence replay: %v", err)
	}
}

func TestPostgresIntegrationOrdinaryComposeC89ColdUpgrade(t *testing.T) {
	for _, start := range []string{"C84", "C85", "C87", "C88"} {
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
			}
			if err != nil {
				t.Fatalf("prepare %s predecessor: %v", start, err)
			}
			if start == "C88" {
				if _, err := db.Exec(ctx, `update record_platform_internal.record_trash_policy_settings set first_enabled_at='2025-01-01 00:00:00+00', first_grace_days=30, first_actor_id='prior-actor' where singleton`); err != nil {
					t.Fatal(err)
				}
			}
			center, processor := birthLaunchFixturePair(activationValue.DeploymentID, activationValue.ActivationBundleDigest, nil)
			revision := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), 0)
			birthLaunchOpen(t, ctx, db, revision)
			if _, err := ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest); err == nil {
				t.Fatal("accepted open predecessor")
			}
			birthLaunchClose(t, ctx, db, revision)
			wrong := predecessor.ManifestDigest
			wrong[0] ^= 1
			if _, err := ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, wrong); err == nil {
				t.Fatal("accepted wrong predecessor pin")
			}
			read, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			defer read.Rollback(ctx)
			snapshot, err := ReadOrdinaryComposeC89SnapshotInTransaction(ctx, read)
			if err != nil || snapshot.LegacyC84 != (start == "C84") || snapshot.LegacyC85 != (start == "C85") || snapshot.LegacyC87 != (start == "C87") || snapshot.LegacyC88 != (start == "C88") {
				t.Fatalf("predecessor snapshot C84=%t C85=%t C87=%t: %v", snapshot.LegacyC84, snapshot.LegacyC85, snapshot.LegacyC87, err)
			}
			if err := read.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			current, err := ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil {
				t.Fatal(err)
			}
			if current.PreviousManifestDigest != predecessor.ManifestDigest {
				t.Fatal("predecessor manifest changed")
			}
			if start == "C88" {
				var enabled, preserved bool
				err := db.QueryRow(ctx, `select a.enabled, s.first_enabled_at='2025-01-01 00:00:00+00'::timestamptz and s.first_grace_days=30 and s.first_actor_id='prior-actor' from record_platform_internal.record_trash_automation a cross join record_platform_internal.record_trash_policy_settings s where a.singleton and s.singleton`).Scan(&enabled, &preserved)
				if err != nil || enabled || !preserved {
					t.Fatalf("C88 activation was not preserved with C89 disabled: %v", err)
				}
			}
			var revisions int
			if err := db.QueryRow(ctx, `select count(*) from public.app_acl_manifest_revisions`).Scan(&revisions); err != nil || revisions != 2 {
				t.Fatalf("upgrade did not append exactly one manifest: count=%d err=%v", revisions, err)
			}
			pending, err := ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || pending.ManifestDigest != current.ManifestDigest {
				t.Fatalf("unprojected convergence recovery: %v", err)
			}
			if _, err := ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, activation, rotation, nil); err == nil {
				t.Fatal("accepted unpinned successor projection")
			}
			if _, err := ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, activation, rotation, &wrong); err == nil {
				t.Fatal("accepted wrong projection pin")
			}
			wrongActivation := append([]byte(nil), activation...)
			wrongActivation[len(wrongActivation)-1] ^= 1
			if _, err := ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, wrongActivation, rotation, &predecessor.ManifestDigest); err == nil {
				t.Fatal("accepted changed signed activation")
			}
			got, err := ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, activation, rotation, &predecessor.ManifestDigest)
			if err != nil || !bytes.Equal(got, receipt) {
				t.Fatalf("C89 projection: %v", err)
			}
			got, err = ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, activation, rotation, &predecessor.ManifestDigest)
			if err != nil || !bytes.Equal(got, receipt) {
				t.Fatalf("C89 projection recovery: %v", err)
			}
			replayed, err := ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || replayed.ManifestDigest != current.ManifestDigest {
				t.Fatalf("C89 convergence replay: %v", err)
			}
		})
	}
}
