package migrate

import (
	"bytes"
	"io/fs"
	"testing"

	"houfeng/internal/center/platformmigrate"
)

func TestOrdinaryComposeC90SourceIdentity(t *testing.T) {
	c89, err := compileAppACLCurrentSourceContract(ordinaryComposeC89MigrationFS{}, ordinaryComposeC89Fragments())
	if err != nil {
		t.Fatal(err)
	}
	c90, err := compileAppACLCurrentSourceContract(ordinaryComposeC90MigrationFS{}, ordinaryComposeC90Fragments())
	if err != nil {
		t.Fatal(err)
	}
	base, err := ordinaryComposeC90Base(c90)
	if err != nil || !bytes.Equal(base.sources.canonicalSet, c89.sources.canonicalSet) {
		t.Fatalf("C89 source changed: %v", err)
	}
	for _, name := range c89.sources.names {
		old, err := fs.ReadFile(ordinaryComposeC89MigrationFS{}, name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fs.ReadFile(ordinaryComposeC90MigrationFS{}, name)
		if err != nil || !bytes.Equal(old, got) {
			t.Fatalf("historical migration %s changed: %v", name, err)
		}
	}
	oldPrivileges, err := appACLCurrentTransitionPrivilegeBody(c89)
	if err != nil {
		t.Fatal(err)
	}
	privileges, err := appACLCurrentTransitionPrivilegeBody(c90)
	if err != nil || !bytes.Equal(oldPrivileges, privileges) {
		t.Fatalf("C90 changed runtime privileges: %v", err)
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: appACLCurrentTransitionBindingsV2[0].CatalogRole, PlatformAdmin: appACLCurrentTransitionBindingsV2[1].CatalogRole, DeletionWorker: appACLCurrentTransitionBindingsV2[2].CatalogRole, Migrator: appACLCurrentTransitionMigrator}
	identity, err := CompileOrdinaryComposeC90SourceIdentity(appACLCurrentTransitionDatabase, roles)
	if err != nil || identity.SchemaVersion != 90 || !bytes.Equal(identity.CanonicalMigrationSet, c90.sources.canonicalSet) || !bytes.Equal(identity.CanonicalPrivilegeSet, privileges) {
		t.Fatalf("C90 identity differs: %v", err)
	}
	predecessor, err := composeMembershipMigrationText(recordDeletionSuccessorMigration)
	if err != nil {
		t.Fatal(err)
	}
	migration, err := ordinaryComposeC90Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ name, signature string }{
		{"record_platform_internal.record_deletion_issuer_snapshot", "record_platform_internal.record_deletion_issuer_snapshot(text)"},
		{"public.local_portability_purge_prepare", "public.local_portability_purge_prepare(bytea)"},
	} {
		if _, err := ordinaryC90PatchedBody(string(migration), predecessor, f.signature, f.name); err != nil {
			t.Fatal(err)
		}
	}
}
