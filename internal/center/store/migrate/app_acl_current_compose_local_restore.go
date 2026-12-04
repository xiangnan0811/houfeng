package migrate

const composeLocalRestoreMigration = "0083_compose_local_restore.sql"

func composeLocalRestoreAppACLCurrentMigrationFragment() AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{Migration: composeLocalRestoreMigration, Privileges: func(string) []AppACLPrivilege { return nil }}
	fragment.Objects = append(fragment.Objects,
		AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedPublicSchemaR1, ObjectIdentity: "local_blob_restore_provenance"},
		AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: "compose_membership_c83_binding"},
	)
	for _, identity := range []string{
		"local_blob_restore_matches(uuid, uuid, text)",
		"bind_compose_membership_c83(predecessor_manifest bytea, activation bytea, rotation bytea)",
	} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: identity})
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}})
	}
	for _, identity := range []string{
		"local_blob_gc_prepare(bytea, boolean, bytea)",
		"local_blob_gc_claim(bytea, boolean, bytea)",
		"local_blob_gc_bind_final(bytea, boolean, bytea)",
		"local_blob_gc_snapshot(text)",
		"record_portability_v1_link_guard()",
		"compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)",
	} {
		contract := AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	return fragment
}
