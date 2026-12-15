package migrate

const sourceRecoveryManifestMatcherIdentity = "source_compose_recovery_manifest_matches(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)"

func sourceRecoveryAppACLCurrentMigrationFragment() AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{
		Migration: protectedComposeRecoveryMigration,
		Privileges: func(string) []AppACLPrivilege {
			return []AppACLPrivilege{
				{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: "public.source_compose_recovery_admit(uuid)", Privilege: AppACLPrivilegeExecute},
				{Subject: AppACLSubjectRecordDeletionWorker, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: "public.source_compose_recovery_admit(uuid)", Privilege: AppACLPrivilegeExecute},
				{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: "public.source_compose_recovery_boot_matches(text, uuid)", Privilege: AppACLPrivilegeExecute},
				{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: "public.source_compose_recovery_gc_obligation_linked(uuid, uuid, text, text, text)", Privilege: AppACLPrivilegeExecute},
				{Subject: AppACLSubjectPlatformAdmin, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: "public.source_compose_recovery_boot_matches(text, uuid)", Privilege: AppACLPrivilegeExecute},
			}
		},
		AuxiliaryPrivileges: []AppACLCurrentAuxiliaryPrivilege{{CatalogRole: recordsAuthorityCatalogRole, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: "public.source_compose_recovery_status(uuid)", Privilege: AppACLPrivilegeExecute}},
	}
	for _, table := range []string{"source_compose_recovery_anchor", "source_compose_recovery_stage", "source_compose_recovery_receipt", "source_compose_recovery_namespace", "source_compose_recovery_boot", "source_compose_recovery_obligation_map", "source_compose_recovery_gc_handoff"} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: table})
	}
	for _, identity := range []string{
		"source_compose_recovery_bootstrap()",
		"source_compose_recovery_begin(request jsonb)",
		"source_compose_recovery_stage(request jsonb)",
		"source_compose_recovery_activate(rid text)",
		"source_compose_recovery_install_pin(rid text, retirement text, origin_generation bigint, barrier bytea, canonical bytea, terminal_hash bytea, terminal_sequence bigint)",
		"source_compose_recovery_matches()",
		sourceRecoveryManifestMatcherIdentity,
		"source_compose_recovery_read()",
		"source_compose_recovery_physical_matches()",
		"source_compose_recovery_map_obligations(rid text, namespace uuid, previous_incarnation uuid, successor_incarnation uuid, observations jsonb)",
		"source_compose_recovery_rebind_gc(rid text, namespace uuid, previous_incarnation uuid, successor_incarnation uuid, finals jsonb)",
		"source_compose_recovery_obligation_matches(uuid, uuid, text)",
		"source_compose_recovery_obligation_observations(uuid, uuid, text)",
		"source_compose_recovery_open(rid text, revision bigint, live_boot uuid)",
	} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: identity})
		invoker := identity == "source_compose_recovery_begin(request jsonb)" || identity == "source_compose_recovery_map_obligations(rid text, namespace uuid, previous_incarnation uuid, successor_incarnation uuid, observations jsonb)" || identity == "source_compose_recovery_rebind_gc(rid text, namespace uuid, previous_incarnation uuid, successor_incarnation uuid, finals jsonb)"
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: !invoker, Config: []string{"search_path=pg_catalog"}})
	}
	for _, identity := range []string{"source_compose_recovery_admit(uuid)", "source_compose_recovery_status(uuid)", "source_compose_recovery_boot_matches(text, uuid)", "source_compose_recovery_gc_obligation_linked(uuid, uuid, text, text, text)"} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedPublicSchemaR1, ObjectIdentity: identity})
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: appACLManagedPublicSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}})
	}
	for _, function := range []struct{ schema, identity string }{
		{appACLManagedInternalSchemaR1, "compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)"},
		{appACLManagedInternalSchemaR1, "local_blob_restore_matches(uuid, uuid, text)"},
		{appACLManagedInternalSchemaR1, "local_blob_gc_snapshot(text)"},
		{appACLManagedPublicSchemaR1, "record_platform_compose_membership_heartbeat_v2(bytea)"},
	} {
		contract := AppACLCurrentFunctionContract{SchemaName: function.schema, Identity: function.identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	return fragment
}
