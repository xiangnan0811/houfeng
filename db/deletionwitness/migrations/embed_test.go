package migrations

import "testing"

func TestFSIncludesFullWitnessMigration(t *testing.T) {
	if _, err := FS.ReadFile("0001_create_full_witness.sql"); err != nil {
		t.Fatalf("read embedded full-witness migration: %v", err)
	}
}

func TestFSIncludesSourceRecoveryCutpoint(t *testing.T) {
	if _, err := FS.ReadFile("0004_source_recovery_cutpoint.sql"); err != nil {
		t.Fatalf("read embedded source recovery migration: %v", err)
	}
}
