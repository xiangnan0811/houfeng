package migrate

import (
	"context"
	"io/fs"
	"strings"
	"testing"
)

func TestOrdinaryComposeC85ExpectedCatalogHashes(t *testing.T) {
	c81, err := composeMembershipMigrationText(recordDeletionSuccessorMigration)
	if err != nil {
		t.Fatal(err)
	}
	c83, err := composeMembershipMigrationText(composeLocalRestoreMigration)
	if err != nil {
		t.Fatal(err)
	}
	c85Bytes, err := fs.ReadFile(ordinaryComposeC85MigrationFS{}, ordinaryComposeC85Migration)
	if err != nil {
		t.Fatal(err)
	}
	c85 := string(c85Bytes)
	original, err := ordinaryComposeC85CatalogHashesFromSQL(c81, c83, c85)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"compose_membership_matches_manifest", "local_blob_restore_matches",
		"c85_local_completed_task_proof", "c85_retained_local_owner", "c85_retained_local_successor",
	} {
		t.Run(name, func(t *testing.T) {
			body, err := composeMembershipSQLBody(c85, "record_platform_internal."+name)
			if err != nil {
				t.Fatal(err)
			}
			changed := strings.Replace(c85, body, body+"\n-- changed body\n", 1)
			actual, err := ordinaryComposeC85CatalogHashesFromSQL(c81, c83, changed)
			if err != nil || actual == original {
				t.Fatalf("body drift did not change expected fingerprints: %v", err)
			}
		})
	}
	driftedC81 := strings.Replace(c81, "and exists(select 1 from public.blob_gc_deletions gc where gc.namespace_id=w.namespace_id and gc.incarnation_id=w.incarnation_id", "and false", 1)
	if _, err := ordinaryComposeC85CatalogHashesFromSQL(driftedC81, c83, c85); err == nil {
		t.Fatal("accepted a changed completed-obligation predecessor anchor")
	}
	driftedC83 := strings.ReplaceAll(c83, "compose_membership_c83_binding", "changed_binding")
	if _, err := ordinaryComposeC85CatalogHashesFromSQL(c81, driftedC83, c85); err == nil {
		t.Fatal("accepted a changed binder predecessor anchor")
	}
}

func TestPostgresIntegrationOrdinaryComposeC85CatalogDrift(t *testing.T) {
	ctx := context.Background()
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	if _, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	migration, err := fs.ReadFile(ordinaryComposeC85MigrationFS{}, ordinaryComposeC85Migration)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	input := appACLEffectiveCatalogVerifierInput{MigratorRole: fixture.migratorRole}
	for _, name := range []string{"compose_membership_c82_binding", "compose_membership_c83_binding", "compose_source_membership_c84", "compose_membership_c85_binding"} {
		input.Contract.ManagedObjects = append(input.Contract.ManagedObjects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: name})
	}
	if err := verifyRecordDeletionAuthorityCatalog(ctx, tx, input); err != nil {
		t.Fatalf("unchanged C85 catalog rejected: %v", err)
	}
	for _, signature := range []string{
		"record_platform_internal.compose_membership_matches_manifest(bytea,bytea,bytea,bytea)",
		"record_platform_internal.local_blob_restore_matches(uuid,uuid,text)",
		"record_platform_internal.record_deletion_completed_obligation_v2(text)",
		"record_platform_internal.c85_local_completed_task_proof(public.blob_gc_deletions)",
		"record_platform_internal.c85_retained_local_owner(text)",
		"record_platform_internal.c85_retained_local_successor(text)",
		"record_platform_internal.bind_compose_membership_c85(bytea,bytea,bytea)",
	} {
		t.Run(signature, func(t *testing.T) {
			child, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer child.Rollback(ctx)
			var definition, body string
			if err := child.QueryRow(ctx, `select pg_get_functiondef(p.oid), p.prosrc from pg_proc p where p.oid=$1::regprocedure`, signature).Scan(&definition, &body); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(definition, body) {
				t.Fatal("function definition omitted body")
			}
			definition = strings.Replace(definition, body, body+"\n-- fingerprint drift\n", 1)
			if _, err := child.Exec(ctx, definition); err != nil {
				t.Fatal(err)
			}
			if err := verifyRecordDeletionAuthorityCatalog(ctx, child, input); err == nil {
				t.Fatal("catalog accepted a changed function body")
			}
		})
	}
	for _, statement := range []string{
		`alter table record_platform_internal.compose_membership_c85_binding disable trigger compose_membership_c85_binding_immutable`,
		`alter table record_platform_internal.compose_membership_c85_binding drop constraint compose_membership_c85_binding_current_manifest_check`,
	} {
		t.Run(statement, func(t *testing.T) {
			child, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer child.Rollback(ctx)
			if _, err := child.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
			if err := verifyRecordDeletionAuthorityCatalog(ctx, child, input); err == nil {
				t.Fatal("catalog accepted changed binding protection")
			}
		})
	}
}
