package migrate

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"testing"

	"houfeng/db/migrations"
	"houfeng/internal/center/platformmigrate"
)

// Captured independently from C91 on PostgreSQL 16.12 before C92 was added.
func TestOrdinaryComposeC92IndependentPredecessor(t *testing.T) {
	if _, err := fs.Stat(migrations.FS, ordinaryComposeC92Migration); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("root migration set unexpectedly contains C92: %v", err)
	}
	if _, err := fs.Stat(migrations.SourceRecoveryFS, "source_recovery/"+ordinaryComposeC92Migration); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("source recovery unexpectedly contains C92: %v", err)
	}
	for _, item := range []struct {
		file   string
		size   int
		digest string
	}{
		{"testdata/app_acl_current_c91_migrations.v1.bin", 6581, "6ae1988a035e79b2b5a97f2a646fcb712bd6b6eecf34b19729abcd3a1ae5cf5f"},
		{"testdata/app_acl_current_c91_privileges.v1.bin", 58881, "09ec4e0ec3a43ac834810243d7f988754fafeb189f7610508af014090c82df66"},
	} {
		captured, err := os.ReadFile(item.file)
		if err != nil || len(captured) != item.size || fmt.Sprintf("%x", sha256.Sum256(captured)) != item.digest {
			t.Fatalf("independent fixture %s differs: %v", item.file, err)
		}
	}
	c91, err := compileAppACLCurrentSourceContract(ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Fragments())
	if err != nil {
		t.Fatal(err)
	}
	c92, err := compileAppACLCurrentSourceContract(ordinaryComposeC92MigrationFS{}, ordinaryComposeC92Fragments())
	if err != nil {
		t.Fatal(err)
	}
	base, err := ordinaryComposeC92Base(c92)
	if err != nil {
		t.Fatal(err)
	}
	captured, err := os.ReadFile("testdata/app_acl_current_c91_migrations.v1.bin")
	if err != nil || !bytes.Equal(captured, base.sources.canonicalSet) {
		t.Fatalf("C91 migration evidence differs: %v", err)
	}
	captured, err = os.ReadFile("testdata/app_acl_current_c91_privileges.v1.bin")
	if err != nil {
		t.Fatal(err)
	}
	privileges, err := appACLCurrentTransitionPrivilegeBody(base)
	if err != nil || !bytes.Equal(captured, privileges) {
		t.Fatalf("C91 privilege evidence differs: %v", err)
	}
	currentPrivileges, err := appACLCurrentTransitionPrivilegeBody(c92)
	if err != nil || !bytes.Equal(captured, currentPrivileges) {
		t.Fatalf("C92 changed privileges: %v", err)
	}
	if len(c92.sources.names) != len(c91.sources.names)+1 || c92.sources.names[len(c92.sources.names)-1] != ordinaryComposeC92Migration {
		t.Fatal("C92 is not exactly C91 plus one source")
	}
	for _, name := range c92.sources.names {
		if len(name) >= 4 && name[:4] == "0086" {
			t.Fatalf("unexpected 0086 source: %s", name)
		}
	}
	for _, name := range c91.sources.names {
		old, err := fs.ReadFile(ordinaryComposeC91MigrationFS{}, name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fs.ReadFile(ordinaryComposeC92MigrationFS{}, name)
		if err != nil || !bytes.Equal(old, got) {
			t.Fatalf("historical source %s changed: %v", name, err)
		}
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: appACLCurrentTransitionBindingsV2[0].CatalogRole, PlatformAdmin: appACLCurrentTransitionBindingsV2[1].CatalogRole, DeletionWorker: appACLCurrentTransitionBindingsV2[2].CatalogRole, Migrator: appACLCurrentTransitionMigrator}
	identity, err := CompileOrdinaryComposeC92SourceIdentity(appACLCurrentTransitionDatabase, roles)
	if err != nil || identity.SchemaVersion != 92 || !bytes.Equal(identity.CanonicalMigrationSet, c92.sources.canonicalSet) {
		t.Fatalf("C92 identity differs: %v", err)
	}
}
