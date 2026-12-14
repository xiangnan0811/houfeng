//go:build linux

package deploy

import (
	"encoding/json"
	"testing"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/store/migrate"
)

func TestRestoreHistoricalCompilerContracts(t *testing.T) {
	roles := platformmigrate.AppRoleSetV2{
		CenterRuntime: composeRuntimeRole, PlatformAdmin: composeAdminRole,
		DeletionWorker: composeDeletionWorkerRole, Migrator: composeMigratorRole,
	}
	c84, err := migrate.CompileAppACLCurrentSourceIdentity(composeDatabaseName, roles)
	if err != nil {
		t.Fatal(err)
	}
	c85, err := migrate.CompileOrdinaryComposeC85SourceIdentity(composeDatabaseName, roles)
	if err != nil {
		t.Fatal(err)
	}
	c85Contract := ordinaryTargetContract{
		Version: 1, NativeProtocolVersion: ordinaryNativeProtocolVersion,
		SchemaVersion: c85.SchemaVersion, CanonicalMigrationSet: c85.CanonicalMigrationSet,
		CanonicalPrivilegeSet: c85.CanonicalPrivilegeSet,
		SourceIdentitySHA256:  ordinaryContractDigest(c85.CanonicalMigrationSet, c85.CanonicalPrivilegeSet),
	}
	c84Contract := ordinaryTargetContract{
		Version: 1, NativeProtocolVersion: ordinaryNativeProtocolVersion,
		SchemaVersion: c84.SchemaVersion, CanonicalMigrationSet: c84.CanonicalMigrationSet,
		CanonicalPrivilegeSet: c84.CanonicalPrivilegeSet,
		SourceIdentitySHA256:  ordinaryContractDigest(c84.CanonicalMigrationSet, c84.CanonicalPrivilegeSet),
	}
	for _, tc := range []struct {
		name     string
		contract ordinaryTargetContract
		version  uint64
	}{
		{"C84", c84Contract, 84}, {"C85", c85Contract, 85},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := json.Marshal(tc.contract)
			if err != nil {
				t.Fatal(err)
			}
			wire = append(wire, '\n')
			if got, err := ValidateRestoreHistoricalContract(wire); err != nil || got != tc.version {
				t.Fatalf("compiler contract version=%d err=%v", got, err)
			}
			tc.contract.CanonicalMigrationSet = append([]byte(nil), tc.contract.CanonicalMigrationSet...)
			tc.contract.CanonicalMigrationSet[0] ^= 1
			tc.contract.SourceIdentitySHA256 = ordinaryContractDigest(tc.contract.CanonicalMigrationSet, tc.contract.CanonicalPrivilegeSet)
			wire, err = json.Marshal(tc.contract)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ValidateRestoreHistoricalContract(append(wire, '\n')); err == nil {
				t.Fatal("different compiler contract accepted")
			}
		})
	}
}
