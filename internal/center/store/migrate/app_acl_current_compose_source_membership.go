package migrate

const composeSourceMembershipMigration = "0084_compose_source_membership.sql"

func composeSourceMembershipAppACLCurrentMigrationFragment() AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{Migration: composeSourceMembershipMigration, Privileges: func(string) []AppACLPrivilege { return nil }}
	for _, table := range []string{"compose_source_membership_c84", "compose_membership_c84_binding"} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: table})
	}
	for _, identity := range []string{
		"bind_compose_membership_c84(predecessor_manifest bytea, activation bytea, rotation bytea)",
		"project_source_compose_membership_c84(activation bytea, rotation bytea, rid text, intent_digest bytea, old_manifest_digest bytea, prepared_revision bigint, center_predecessor bytea, processor_predecessor bytea, witness_id text, witness_system text, witness_oid oid, witness_database text, witness_epoch bigint, enrollment_activation bytea, center_target bytea, processor_target bytea)",
	} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: identity})
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}})
	}
	for _, function := range []struct{ schema, identity string }{
		{appACLManagedInternalSchemaR1, "compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)"},
		{appACLManagedPublicSchemaR1, "record_platform_compose_membership_heartbeat_v2(bytea)"},
	} {
		contract := AppACLCurrentFunctionContract{SchemaName: function.schema, Identity: function.identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	return fragment
}
