package migrate

import (
	"bytes"
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"houfeng/db/migrations"
	"houfeng/internal/center/platformmigrate"
)

func TestOrdinaryComposeC85SourceAndManifestShapes(t *testing.T) {
	c84, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	c85, err := compileOrdinaryComposeC85Contract()
	if err != nil {
		t.Fatal(err)
	}
	prior, edge, err := ordinaryComposeC85Predecessor(c85)
	if err != nil || !bytes.Equal(prior.sources.canonicalSet, c84.sources.canonicalSet) || len(edge.successor.names) != 1 || edge.successor.names[0] != ordinaryComposeC85Migration {
		t.Fatalf("ordinary predecessor: %v", err)
	}
	oldPrivileges, err := appACLCurrentTransitionPrivilegeBody(c84)
	if err != nil {
		t.Fatal(err)
	}
	privileges, err := appACLCurrentTransitionPrivilegeBody(c85)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(oldPrivileges, privileges) {
		t.Fatal("ordinary overlay changed canonical grants")
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: appACLCurrentTransitionBindingsV2[0].CatalogRole, PlatformAdmin: appACLCurrentTransitionBindingsV2[1].CatalogRole, DeletionWorker: appACLCurrentTransitionBindingsV2[2].CatalogRole, Migrator: appACLCurrentTransitionMigrator}
	identity, err := CompileOrdinaryComposeC85SourceIdentity(appACLCurrentTransitionDatabase, roles)
	if err != nil {
		t.Fatal(err)
	}
	if identity.SchemaVersion != 85 || !bytes.Equal(identity.CanonicalMigrationSet, c85.sources.canonicalSet) || !bytes.Equal(identity.CanonicalPrivilegeSet, privileges) {
		t.Fatal("ordinary C85 public source identity differs from compiled contract")
	}
	transitions, err := compileAppACLCurrentTransitions(c85, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	old := appACLCurrentShapeManifest(t, 1, [32]byte{}, c84, privileges)
	fresh := appACLCurrentShapeManifest(t, 1, [32]byte{}, c85, privileges)
	next := appACLCurrentShapeManifest(t, 2, old.ManifestDigest, c85, privileges)
	p83 := transitions[len(transitions)-1].predecessor
	earlier := appACLCurrentShapeManifest(t, 1, [32]byte{}, p83, privileges)
	c84AfterC83 := appACLCurrentShapeManifest(t, 2, earlier.ManifestDigest, c84, privileges)
	c85AfterC84 := appACLCurrentShapeManifest(t, 3, c84AfterC83.ManifestDigest, c85, privileges)
	c85AfterC83 := appACLCurrentShapeManifest(t, 2, earlier.ManifestDigest, c85, privileges)
	for _, tc := range []struct {
		name      string
		applied   appACLCurrentSourceContract
		manifests []AppACLManifestPersistedV1
		kind      appACLCurrentManifestShapeKind
	}{
		{"fresh", c85, []AppACLManifestPersistedV1{fresh}, appACLCurrentManifestShapeGenesis},
		{"C84 predecessor", c84, []AppACLManifestPersistedV1{old}, appACLCurrentManifestShapePredecessor},
		{"C84 successor", c85, []AppACLManifestPersistedV1{old, next}, appACLCurrentManifestShapeSuccessor},
		{"C83 then C84 then C85", c85, []AppACLManifestPersistedV1{earlier, c84AfterC83, c85AfterC84}, appACLCurrentManifestShapeSuccessor},
		{"skipped C84", c85, []AppACLManifestPersistedV1{earlier, c85AfterC83}, 0},
		{"wrong earlier predecessor", p83, []AppACLManifestPersistedV1{earlier}, 0},
		{"wrong ledger", c84, []AppACLManifestPersistedV1{old, next}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shape, err := appACLCurrentClassifyShape(t, c85, transitions, appACLCurrentShapeApplied(t, tc.applied), tc.manifests, "houfeng", appACLCurrentTransitionBindingsV2, privileges)
			if tc.kind == 0 {
				if err == nil {
					t.Fatal("accepted invalid ordinary C85 history")
				}
				return
			}
			if err != nil || shape.kind != tc.kind {
				t.Fatalf("shape = %#v: %v", shape, err)
			}
		})
	}
}

func TestPostgresIntegrationOrdinaryComposeC85FreshAndSignedCarry(t *testing.T) {
	for _, carry := range []bool{false, true} {
		name := "fresh"
		if carry {
			name = "signed_C84_carry"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
			db := fixture.openRolePool(t, ctx, fixture.migratorRole)
			roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
			activation, activationBytes, rotationBytes, _ := composeMembershipFixture(t)
			var predecessor [32]byte
			var receipt []byte
			if carry {
				old, err := ConvergeAppACLCurrent(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker)
				if err != nil {
					t.Fatal(err)
				}
				predecessor = old.ManifestDigest
				read, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
				if err != nil {
					t.Fatal(err)
				}
				priorSnapshot, err := ReadOrdinaryComposeC85SnapshotInTransaction(ctx, read)
				if err != nil || !priorSnapshot.LegacyC84 {
					t.Fatalf("C84 snapshot: %v", err)
				}
				if err := read.Commit(ctx); err != nil {
					t.Fatal(err)
				}
				if _, err := ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{}); err == nil {
					t.Fatal("accepted an unpinned C84 predecessor")
				}
				if err := db.QueryRow(ctx, `select public.record_platform_compose_inventory_upgrade($1::bytea,$2::bytea)`, activationBytes, rotationBytes).Scan(&receipt); err != nil {
					t.Fatal(err)
				}
				center, processor := birthLaunchFixturePair(activation.DeploymentID, activation.ActivationBundleDigest, nil)
				revision := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), 0)
				birthLaunchOpen(t, ctx, db, revision)
				if _, err := ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor); err == nil {
					t.Fatal("accepted an open predecessor launch")
				}
				birthLaunchClose(t, ctx, db, revision)
			}
			current, err := ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor)
			if err != nil {
				t.Fatal(err)
			}
			if carry && current.PreviousManifestDigest != predecessor {
				t.Fatal("C85 did not preserve the exact predecessor")
			}
			tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := ReadOrdinaryComposeC85SnapshotInTransaction(ctx, tx)
			if err != nil || snapshot.LegacyC84 || snapshot.Manifest.Head == nil || snapshot.Manifest.Head.ManifestDigest != current.ManifestDigest {
				t.Fatalf("C85 snapshot: %v", err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			var pinned *[32]byte
			if carry {
				pinned = &predecessor
			}
			if carry {
				wrong := predecessor
				wrong[0] ^= 1
				if _, err := ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, activationBytes, rotationBytes, &wrong); err == nil {
					t.Fatal("accepted different predecessor")
				}
				if _, err := ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, activationBytes, rotationBytes, nil); err == nil {
					t.Fatal("accepted unpinned carried projection")
				}
				wrongActivation := append([]byte(nil), activationBytes...)
				wrongActivation[len(wrongActivation)-1] ^= 1
				if _, err := ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, wrongActivation, rotationBytes, pinned); err == nil {
					t.Fatal("accepted different signed activation")
				}
			}
			for range 2 {
				got, err := ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, activationBytes, rotationBytes, pinned)
				if err != nil {
					t.Fatal(err)
				}
				if carry && !bytes.Equal(got, receipt) {
					t.Fatal("signed carry changed the original receipt")
				}
			}
			replay, err := ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor)
			if err != nil || replay.ManifestDigest != current.ManifestDigest {
				t.Fatalf("C85 replay: %v", err)
			}
			count := 1
			if carry {
				count = 2
			}
			assertSingleIntValue(t, ctx, db, `select count(*)::int from public.app_acl_manifest_revisions`, count)
			runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
			worker := fixture.openRolePool(t, ctx, roles.DeletionWorker)
			if err := AdmitOrdinaryComposeC85Runtime(ctx, runtime); err != nil {
				t.Fatalf("runtime: %v", err)
			}
			if err := AdmitOrdinaryComposeC85DeletionWorker(ctx, worker); err != nil {
				t.Fatalf("worker: %v", err)
			}
			for _, role := range []string{roles.CenterRuntime, roles.DeletionWorker, roles.PlatformAdmin} {
				var allowed bool
				if err := db.QueryRow(ctx, `select has_function_privilege($1,'record_platform_internal.c85_retained_local_owner(text)','EXECUTE') or has_function_privilege($1,'record_platform_internal.bind_compose_membership_c85(bytea,bytea,bytea)','EXECUTE') or has_table_privilege($1,'record_platform_internal.compose_membership_c85_binding','SELECT')`, role).Scan(&allowed); err != nil {
					t.Fatal(err)
				}
				if allowed {
					t.Fatalf("C85 added non-owner privileges for %s", role)
				}
			}
		})
	}
}

func TestPostgresIntegrationOrdinaryC85RejectsSourceAdmission(t *testing.T) {
	ctx := context.Background()
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	previous, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `insert into public.source_authority_admission(singleton,deployment_id,witness_domain_id,witness_system_identifier,witness_database_oid,witness_database_name,witness_identity_epoch,generation,mode) values(true,'dp-'||repeat('a',64),'rd-'||repeat('b',64),'1',1,'source_fixture',1,1,'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := ConvergeOrdinaryComposeC85(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, previous.ManifestDigest); err == nil {
		t.Fatal("accepted a source database")
	}
	assertSingleIntValue(t, ctx, db, `select count(*)::int from public.app_acl_manifest_revisions`, 1)
	assertSingleIntValue(t, ctx, db, `select count(*)::int from public.schema_migrations where name='0085_ordinary_compose_retained_attachment_gc.sql'`, 0)
}
