package migrate

const agentOnlineUpgradeMigration = "0082_agent_online_upgrade.sql"

func agentOnlineUpgradeAppACLCurrentMigrationFragment() AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{Migration: agentOnlineUpgradeMigration}
	for _, table := range []string{"agent_upgrade_hosts", "agent_upgrade_batches", "agent_upgrade_targets", "agent_upgrade_attempts", "agent_upgrade_audit", "agent_upgrade_action_receipts"} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedPublicSchemaR1, ObjectIdentity: table})
	}
	fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassSequence, SchemaName: appACLManagedPublicSchemaR1, ObjectIdentity: "agent_upgrade_audit_id_seq"})
	fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: "compose_membership_c82_binding"})
	for _, identity := range []string{
		"bind_compose_membership_c82(predecessor_manifest bytea, activation bytea, rotation bytea)",
		"compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)",
	} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: identity})
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}})
	}
	for _, identity := range []string{"record_platform_compose_inventory_upgrade(bytea, bytea)", "record_platform_compose_membership_heartbeat_v2(bytea)"} {
		contract := AppACLCurrentFunctionContract{SchemaName: appACLManagedPublicSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	fragment.Privileges = func(string) []AppACLPrivilege {
		var privileges []AppACLPrivilege
		for _, table := range []string{"agent_upgrade_hosts", "agent_upgrade_batches", "agent_upgrade_targets", "agent_upgrade_attempts", "agent_upgrade_audit", "agent_upgrade_action_receipts"} {
			kinds := []AppACLPrivilegeKind{AppACLPrivilegeSelect, AppACLPrivilegeInsert}
			if table != "agent_upgrade_audit" && table != "agent_upgrade_action_receipts" {
				kinds = append(kinds, AppACLPrivilegeUpdate)
			}
			for _, kind := range kinds {
				privileges = append(privileges, AppACLPrivilege{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedPublicSchemaR1, ObjectIdentity: table, Privilege: kind})
			}
		}
		return privileges
	}
	return fragment
}
