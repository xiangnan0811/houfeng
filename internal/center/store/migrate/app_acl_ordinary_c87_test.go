package migrate

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/platformmigrate"
)

func TestOrdinaryComposeC87SourceAndShape(t *testing.T) {
	c85, err := compileOrdinaryComposeC85Contract()
	if err != nil {
		t.Fatal(err)
	}
	c87, err := compileAppACLCurrentSourceContract(ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Fragments())
	if err != nil {
		t.Fatal(err)
	}
	base, err := ordinaryComposeC87Base(c87)
	if err != nil || !bytes.Equal(base.sources.canonicalSet, c85.sources.canonicalSet) {
		t.Fatalf("C85 base: %v", err)
	}
	payload, err := fs.ReadFile(ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Migration)
	if err != nil {
		t.Fatal(err)
	}
	want, err := ordinaryComposeC87Bytes()
	if err != nil || !bytes.Equal(payload, want) {
		t.Fatalf("combined source differs: %v", err)
	}
	oldPrivileges, err := appACLCurrentTransitionPrivilegeBody(c85)
	if err != nil {
		t.Fatal(err)
	}
	privileges, err := appACLCurrentTransitionPrivilegeBody(c87)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(oldPrivileges, privileges) {
		t.Fatal("C87 worker command missing from privilege contract")
	}
	transitions, err := compileAppACLCurrentTransitions(c87, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	fresh := appACLCurrentShapeManifest(t, 1, [32]byte{}, c87, privileges)
	shape, err := appACLCurrentClassifyShape(t, c87, transitions, appACLCurrentShapeApplied(t, c87), []AppACLManifestPersistedV1{fresh}, "houfeng", appACLCurrentTransitionBindingsV2, privileges)
	if err != nil || shape.kind != appACLCurrentManifestShapeGenesis {
		t.Fatalf("fresh C87 shape: %v", err)
	}
	old := appACLCurrentShapeManifest(t, 1, [32]byte{}, c85, oldPrivileges)
	shape, err = appACLCurrentClassifyShape(t, c87, transitions, appACLCurrentShapeApplied(t, c85), []AppACLManifestPersistedV1{old}, "houfeng", appACLCurrentTransitionBindingsV2, privileges)
	if err != nil || shape.kind != appACLCurrentManifestShapePredecessor {
		t.Fatalf("C85 predecessor shape: %#v: %v", shape, err)
	}
	c84, _, err := ordinaryComposeC85Predecessor(c85)
	if err != nil {
		t.Fatal(err)
	}
	old84 := appACLCurrentShapeManifest(t, 1, [32]byte{}, c84, oldPrivileges)
	carry85 := appACLCurrentShapeManifest(t, 2, old84.ManifestDigest, c85, oldPrivileges)
	from85 := appACLCurrentShapeManifest(t, 2, old.ManifestDigest, c87, privileges)
	direct87 := appACLCurrentShapeManifest(t, 2, old84.ManifestDigest, c87, privileges)
	carried87 := appACLCurrentShapeManifest(t, 3, carry85.ManifestDigest, c87, privileges)
	wrongPrivileges := appACLCurrentShapeManifest(t, 1, [32]byte{}, c85, privileges)
	for _, tc := range []struct {
		name      string
		applied   appACLCurrentSourceContract
		manifests []AppACLManifestPersistedV1
		kind      appACLCurrentManifestShapeKind
	}{
		{"C84 predecessor", c84, []AppACLManifestPersistedV1{old84}, appACLCurrentManifestShapePredecessor},
		{"C85 successor", c87, []AppACLManifestPersistedV1{old, from85}, appACLCurrentManifestShapeSuccessor},
		{"direct C84 successor", c87, []AppACLManifestPersistedV1{old84, direct87}, appACLCurrentManifestShapeSuccessor},
		{"carried C85 successor", c87, []AppACLManifestPersistedV1{old84, carry85, carried87}, appACLCurrentManifestShapeSuccessor},
		{"wrong predecessor privileges", c85, []AppACLManifestPersistedV1{wrongPrivileges}, 0},
		{"missing C85 ledger", c84, []AppACLManifestPersistedV1{old, from85}, 0},
		{"wrong target ledger", c85, []AppACLManifestPersistedV1{old, from85}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := appACLCurrentClassifyShape(t, c87, transitions, appACLCurrentShapeApplied(t, tc.applied), tc.manifests, "houfeng", appACLCurrentTransitionBindingsV2, privileges)
			if tc.kind == 0 {
				if err == nil {
					t.Fatal("accepted invalid C87 history")
				}
				return
			}
			if err != nil || got.kind != tc.kind {
				t.Fatalf("shape = %#v: %v", got, err)
			}
		})
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: appACLCurrentTransitionBindingsV2[0].CatalogRole, PlatformAdmin: appACLCurrentTransitionBindingsV2[1].CatalogRole, DeletionWorker: appACLCurrentTransitionBindingsV2[2].CatalogRole, Migrator: appACLCurrentTransitionMigrator}
	identity, err := CompileOrdinaryComposeC87SourceIdentity(appACLCurrentTransitionDatabase, roles)
	if err != nil || identity.SchemaVersion != 87 || !bytes.Equal(identity.CanonicalMigrationSet, c87.sources.canonicalSet) || !bytes.Equal(identity.CanonicalPrivilegeSet, privileges) {
		t.Fatalf("C87 public source identity differs from compiled contract: %v", err)
	}
}

func TestPostgresIntegrationOrdinaryComposeC87RejectsUnsignedC85(t *testing.T) {
	ctx := context.Background()
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	c85, err := ConvergeOrdinaryComposeC85(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	for _, predecessor := range [][32]byte{{}, c85.ManifestDigest} {
		if _, err := ConvergeOrdinaryComposeC87(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, predecessor); err == nil {
			t.Fatal("accepted unsigned C85 upgrade")
		}
	}
	assertSingleIntValue(t, ctx, db, `select count(*)::int from public.schema_migrations where name='0087_record_deletion_s3_v2.sql'`, 0)
	worker := fixture.openRolePool(t, ctx, fixture.deletionWorkerRole)
	if err := AdmitOrdinaryComposeC85DeletionWorker(ctx, worker); err != nil {
		t.Fatalf("C85 worker admission changed: %v", err)
	}
}

func TestPostgresIntegrationOrdinaryComposeC87SignedFreshAndDrift(t *testing.T) {
	ctx := context.Background()
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
	manifest, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	replay, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil || replay.ManifestDigest != manifest.ManifestDigest {
		t.Fatalf("fresh convergence replay: %v", err)
	}
	_, activation, rotation, _ := composeMembershipFixture(t)
	receipt, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activation, rotation, nil)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activation, rotation, nil)
	if err != nil || !bytes.Equal(receipt, replayed) {
		t.Fatalf("signed replay: %v", err)
	}
	badRotation := append([]byte(nil), rotation...)
	badRotation[len(badRotation)-1] ^= 1
	if _, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activation, badRotation, nil); err == nil {
		t.Fatal("accepted changed signed rotation")
	}
	if _, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activation, rotation, &manifest.ManifestDigest); err == nil {
		t.Fatal("accepted a predecessor for fresh projection")
	}
	read, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := ReadOrdinaryComposeC87SnapshotInTransaction(ctx, read)
	if err != nil || snapshot.LegacyC84 || snapshot.LegacyC85 || snapshot.Manifest.Head == nil || snapshot.Manifest.Head.ManifestDigest != manifest.ManifestDigest {
		t.Fatalf("snapshot: %v", err)
	}
	if err := read.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
	worker := fixture.openRolePool(t, ctx, roles.DeletionWorker)
	if err := AdmitOrdinaryComposeC87Runtime(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC87DeletionWorker(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC87DeletionWorker(ctx, runtime); err == nil {
		t.Fatal("runtime admitted as deletion worker")
	}
	if err := AdmitOrdinaryComposeC87Runtime(ctx, worker); err == nil {
		t.Fatal("deletion worker admitted as runtime")
	}
	for _, role := range []string{roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker} {
		var command, table bool
		if err := db.QueryRow(ctx, `select has_function_privilege($1,'public.record_s3_purge_v2(bytea)','EXECUTE'),has_table_privilege($1,'record_platform_internal.s3_purge_targets','SELECT')`, role).Scan(&command, &table); err != nil {
			t.Fatal(err)
		}
		if command != (role == roles.DeletionWorker) || table {
			t.Fatalf("unexpected C87 privileges for %s", role)
		}
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, signature := range []string{"record_platform_internal.s3_finish(text,text,boolean)", "record_platform_internal.record_deletion_responsibilities_v2(text,text,text)", "record_platform_internal.record_portability_v1_gc_barrier_impl(text,uuid,uuid,text,text,text,bytea)"} {
		t.Run(signature, func(t *testing.T) {
			child, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer child.Rollback(ctx)
			var definition, body string
			if err := child.QueryRow(ctx, `select pg_get_functiondef(p.oid),p.prosrc from pg_catalog.pg_proc p where p.oid=$1::regprocedure`, signature).Scan(&definition, &body); err != nil {
				t.Fatal(err)
			}
			definition = strings.Replace(definition, body, body+"\n-- drift\n", 1)
			if _, err := child.Exec(ctx, definition); err != nil {
				t.Fatal(err)
			}
			if err := verifyOrdinaryComposeC87Catalog(ctx, child, roles.Migrator); err == nil {
				t.Fatal("accepted changed function body")
			}
		})
	}
	child, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Rollback(ctx)
	if _, err := child.Exec(ctx, `alter table record_platform_internal.s3_purge_targets disable trigger s3_purge_target_immutable`); err != nil {
		t.Fatal(err)
	}
	if err := verifyOrdinaryComposeC87Catalog(ctx, child, roles.Migrator); err == nil {
		t.Fatal("accepted disabled target guard")
	}
	if err := child.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	legacy, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Rollback(ctx)
	if _, err := legacy.Exec(ctx, `alter table public.attachment_uploads disable trigger s3_legacy_capture_upload`); err != nil {
		t.Fatal(err)
	}
	if err := verifyOrdinaryComposeC87Catalog(ctx, legacy, roles.Migrator); err == nil {
		t.Fatal("accepted disabled legacy provenance capture")
	}
	if err := legacy.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	restored, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Rollback(ctx)
	if _, err := restored.Exec(ctx, `alter table record_platform_internal.s3_purge_targets drop constraint s3_purge_targets_object_version_check, add constraint s3_purge_targets_object_version_check check (length(object_version) >= 1 and length(object_version) <= 1024 and object_version <> 'null')`); err != nil {
		t.Fatal(err)
	}
	if err := verifyOrdinaryComposeC87Catalog(ctx, restored, roles.Migrator); err != nil {
		t.Fatalf("rejects PostgreSQL restored check: %v", err)
	}
	if _, err := restored.Exec(ctx, `alter table record_platform_internal.s3_purge_targets drop constraint s3_purge_targets_object_version_check, add constraint s3_purge_targets_object_version_check check (length(object_version) >= 1 and length(object_version) < 1024 and object_version <> 'null')`); err != nil {
		t.Fatal(err)
	}
	if err := verifyOrdinaryComposeC87Catalog(ctx, restored, roles.Migrator); err == nil {
		t.Fatal("accepted changed object version bound")
	}
	if err := restored.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	changed, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer changed.Rollback(ctx)
	if _, err := changed.Exec(ctx, `alter table record_platform_internal.s3_purge_targets drop constraint s3_purge_targets_size_bytes_check, add constraint s3_purge_targets_size_bytes_check check (size_bytes > -1)`); err != nil {
		t.Fatal(err)
	}
	if err := verifyOrdinaryComposeC87Catalog(ctx, changed, roles.Migrator); err == nil {
		t.Fatal("accepted changed target check expression")
	}
}
