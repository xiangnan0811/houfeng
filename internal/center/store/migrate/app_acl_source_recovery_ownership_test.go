package migrate

import "testing"

func TestSourceRecoveryCatalogRequiresNarrowMigratorGrants(t *testing.T) {
	migrator := "recovery_migrator"
	grant := func(identity string) AppACLEffectiveCatalogPrivilegeObservationR1 {
		return AppACLEffectiveCatalogPrivilegeObservationR1{Grantee: migrator, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: identity, Privilege: AppACLPrivilegeExecute}
	}
	grants := []AppACLEffectiveCatalogPrivilegeObservationR1{
		grant("record_platform_internal.source_compose_recovery_matches()"),
		grant("record_platform_internal.source_compose_recovery_manifest_matches(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)"),
		grant("record_platform_internal.source_compose_recovery_obligation_matches(uuid, uuid, text)"),
		grant("record_platform_internal.source_compose_recovery_obligation_observations(uuid, uuid, text)"),
	}
	if remaining, err := sourceRecoveryRemoveMigratorGrant(grants, migrator); err != nil || len(remaining) != 0 {
		t.Fatalf("exact grants rejected: remaining=%v error=%v", remaining, err)
	}
	for i := range grants {
		missing := append([]AppACLEffectiveCatalogPrivilegeObservationR1(nil), grants[:i]...)
		missing = append(missing, grants[i+1:]...)
		if _, err := sourceRecoveryRemoveMigratorGrant(missing, migrator); err == nil {
			t.Fatalf("missing migrator grant %s was accepted", grants[i].ObjectIdentity)
		}
		withOption := append([]AppACLEffectiveCatalogPrivilegeObservationR1(nil), grants...)
		withOption[i].GrantOption = true
		if _, err := sourceRecoveryRemoveMigratorGrant(withOption, migrator); err == nil {
			t.Fatalf("grant option for %s was accepted", grants[i].ObjectIdentity)
		}
	}
}
