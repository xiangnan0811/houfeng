package migrate

import (
	"bytes"
	"io/fs"
	"testing"

	"houfeng/internal/center/platformmigrate"
)

func TestOrdinaryComposeC89SourceIdentity(t *testing.T) {
	c88, err := compileAppACLCurrentSourceContract(ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Fragments())
	if err != nil {
		t.Fatal(err)
	}
	c89, err := compileAppACLCurrentSourceContract(ordinaryComposeC89MigrationFS{}, ordinaryComposeC89Fragments())
	if err != nil {
		t.Fatal(err)
	}
	base, err := ordinaryComposeC89Base(c89)
	if err != nil || !bytes.Equal(base.sources.canonicalSet, c88.sources.canonicalSet) {
		t.Fatalf("C88 source changed: %v", err)
	}
	for _, name := range c88.sources.names {
		old, err := fs.ReadFile(ordinaryComposeC88MigrationFS{}, name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fs.ReadFile(ordinaryComposeC89MigrationFS{}, name)
		if err != nil || !bytes.Equal(old, got) {
			t.Fatalf("historical migration %s changed: %v", name, err)
		}
	}
	oldPrivileges, err := appACLCurrentTransitionPrivilegeBody(c88)
	if err != nil {
		t.Fatal(err)
	}
	privileges, err := appACLCurrentTransitionPrivilegeBody(c89)
	if err != nil || !bytes.Equal(oldPrivileges, privileges) {
		t.Fatalf("C89 changed runtime privileges: %v", err)
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: appACLCurrentTransitionBindingsV2[0].CatalogRole, PlatformAdmin: appACLCurrentTransitionBindingsV2[1].CatalogRole, DeletionWorker: appACLCurrentTransitionBindingsV2[2].CatalogRole, Migrator: appACLCurrentTransitionMigrator}
	identity, err := CompileOrdinaryComposeC89SourceIdentity(appACLCurrentTransitionDatabase, roles)
	if err != nil || identity.SchemaVersion != 89 || !bytes.Equal(identity.CanonicalMigrationSet, c89.sources.canonicalSet) || !bytes.Equal(identity.CanonicalPrivilegeSet, privileges) {
		t.Fatalf("C89 identity differs: %v", err)
	}
}
