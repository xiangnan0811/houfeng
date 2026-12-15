package migrate

import "fmt"

func sourceRecoveryContractPresent(contract appACLEffectiveCatalogContract) bool {
	for _, object := range contract.ManagedObjects {
		if object.ObjectClass == AppACLObjectClassTable && object.SchemaName == appACLManagedInternalSchemaR1 && object.ObjectIdentity == "source_compose_recovery_anchor" {
			return true
		}
	}
	return false
}

var sourceRecoveryManagedObjects = func() map[AppACLManagedObjectR1]struct{} {
	objects := sourceRecoveryAppACLCurrentMigrationFragment().Objects
	result := make(map[AppACLManagedObjectR1]struct{}, len(objects))
	for _, object := range objects {
		result[object] = struct{}{}
	}
	return result
}()

func sourceRecoveryManagedObject(object AppACLManagedObjectR1) bool {
	_, ok := sourceRecoveryManagedObjects[object]
	return ok
}

func sourceRecoveryExpectedFunctionOwners(functions []appACLEffectiveCatalogFunctionContract, bootstrap string) []appACLEffectiveCatalogFunctionContract {
	result := append([]appACLEffectiveCatalogFunctionContract(nil), functions...)
	for i := range result {
		object := AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: result[i].SchemaName, ObjectIdentity: result[i].Identity}
		if sourceRecoveryManagedObject(object) {
			result[i].OwnerRole = bootstrap
		}
	}
	return result
}

// Only these bootstrap-owned functions are granted to the existing
// migrator. Check each exact grant before ordinary closed-world ACL checking.
func sourceRecoveryRemoveMigratorGrant(privileges []AppACLEffectiveCatalogPrivilegeObservationR1, migrator string) ([]AppACLEffectiveCatalogPrivilegeObservationR1, error) {
	identities := []string{
		"record_platform_internal.source_compose_recovery_matches()",
		appACLManagedInternalSchemaR1 + "." + sourceRecoveryManifestMatcherIdentity,
		"record_platform_internal.source_compose_recovery_obligation_matches(uuid, uuid, text)",
		"record_platform_internal.source_compose_recovery_obligation_observations(uuid, uuid, text)",
	}
	wanted := make(map[AppACLEffectiveCatalogPrivilegeObservationR1]bool, len(identities))
	for _, identity := range identities {
		wanted[AppACLEffectiveCatalogPrivilegeObservationR1{Grantee: migrator, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: identity, Privilege: AppACLPrivilegeExecute}] = false
	}
	result := make([]AppACLEffectiveCatalogPrivilegeObservationR1, 0, len(privileges))
	for _, privilege := range privileges {
		if found, expected := wanted[privilege]; expected {
			if found {
				return nil, fmt.Errorf("source recovery migrator grant %s is duplicated", privilege.ObjectIdentity)
			}
			wanted[privilege] = true
			continue
		}
		result = append(result, privilege)
	}
	for privilege, found := range wanted {
		if !found {
			return nil, fmt.Errorf("source recovery migrator grant %s is missing", privilege.ObjectIdentity)
		}
	}
	return result, nil
}
