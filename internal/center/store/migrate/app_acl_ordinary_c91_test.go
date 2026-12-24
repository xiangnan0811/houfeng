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

// The predecessor bodies were captured independently from pristine 0327556e
// and PostgreSQL 16.12, before C91's compiler was added.
func TestOrdinaryComposeC91IndependentPredecessor(t *testing.T) {
	if _, err := fs.Stat(migrations.FS, ordinaryComposeC91Migration); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("root migration set unexpectedly contains C91: %v", err)
	}
	if _, err := fs.Stat(migrations.SourceRecoveryFS, "source_recovery/"+ordinaryComposeC91Migration); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("source recovery unexpectedly contains C91: %v", err)
	}
	for _, item := range []struct {
		file   string
		size   int
		digest string
	}{
		{"testdata/app_acl_current_c90_migrations.v1.bin", 6519, "6adf0fbbfd0921fdbb1740658fe764a18e21f1e2752dd27e838a8134a1a1262e"},
		{"testdata/app_acl_current_c90_privileges.v1.bin", 58589, "ec54f03b3f2ba9b5083c5c373fc1441d5c30f14a13e8ee13ae27ce22def5d1f6"},
	} {
		captured, err := os.ReadFile(item.file)
		if err != nil || len(captured) != item.size || fmt.Sprintf("%x", sha256.Sum256(captured)) != item.digest {
			t.Fatalf("independent fixture %s differs: %v", item.file, err)
		}
	}
	c90, err := compileAppACLCurrentSourceContract(ordinaryComposeC90MigrationFS{}, ordinaryComposeC90Fragments())
	if err != nil {
		t.Fatal(err)
	}
	c91, err := compileAppACLCurrentSourceContract(ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Fragments())
	if err != nil {
		t.Fatal(err)
	}
	base, err := ordinaryComposeC91Base(c91)
	if err != nil {
		t.Fatal(err)
	}
	capturedMigrations, err := os.ReadFile("testdata/app_acl_current_c90_migrations.v1.bin")
	if err != nil || !bytes.Equal(capturedMigrations, base.sources.canonicalSet) {
		t.Fatalf("C90 migration evidence differs: %v", err)
	}
	capturedPrivileges, err := os.ReadFile("testdata/app_acl_current_c90_privileges.v1.bin")
	if err != nil {
		t.Fatal(err)
	}
	privileges, err := appACLCurrentTransitionPrivilegeBody(base)
	if err != nil || !bytes.Equal(capturedPrivileges, privileges) {
		t.Fatalf("C90 privilege evidence differs: %v", err)
	}
	for _, name := range c90.sources.names {
		old, err := fs.ReadFile(ordinaryComposeC90MigrationFS{}, name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fs.ReadFile(ordinaryComposeC91MigrationFS{}, name)
		if err != nil || !bytes.Equal(old, got) {
			t.Fatalf("historical source %s changed: %v", name, err)
		}
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: appACLCurrentTransitionBindingsV2[0].CatalogRole, PlatformAdmin: appACLCurrentTransitionBindingsV2[1].CatalogRole, DeletionWorker: appACLCurrentTransitionBindingsV2[2].CatalogRole, Migrator: appACLCurrentTransitionMigrator}
	identity, err := CompileOrdinaryComposeC91SourceIdentity(appACLCurrentTransitionDatabase, roles)
	if err != nil || identity.SchemaVersion != 91 || !bytes.Equal(identity.CanonicalMigrationSet, c91.sources.canonicalSet) {
		t.Fatalf("C91 identity differs: %v", err)
	}
}
