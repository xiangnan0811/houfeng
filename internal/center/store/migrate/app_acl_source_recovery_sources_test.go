package migrate

import (
	"bytes"
	"io/fs"
	"testing"

	"houfeng/db/migrations"
)

func TestSourceRecoveryMigrationSetIsExplicit(t *testing.T) {
	ordinary, err := snapshotMigrationSources(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := snapshotMigrationSources(protectedComposeRecoveryMigrationFS{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ordinary.names) == 0 || ordinary.names[len(ordinary.names)-1] != composeSourceMembershipMigration {
		t.Fatal("ordinary migrations do not end at C84")
	}
	if len(recovery.names) != len(ordinary.names)+1 || recovery.names[len(recovery.names)-1] != protectedComposeRecoveryMigration {
		t.Fatal("protected recovery migrations do not add exactly C85")
	}
	if _, exists := recovery.sources[sourceRecoveryMigration]; exists {
		t.Fatal("protected recovery unexpectedly includes the source cursor")
	}
	for _, name := range ordinary.names {
		if recovery.sources[name] != ordinary.sources[name] {
			t.Fatalf("recovery source changed ordinary migration %s", name)
		}
	}
	if _, err := fs.ReadFile(migrations.FS, protectedComposeRecoveryMigration); err == nil {
		t.Fatal("source recovery migration is visible to ordinary discovery")
	}
	payload, err := fs.ReadFile(migrations.SourceRecoveryFS, protectedComposeRecoveryMigrationPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(payload, []byte(recovery.sources[protectedComposeRecoveryMigration].sql)) {
		t.Fatal("recovery source differs from embedded SQL")
	}
	if _, _, err := sourceRecoveryMembershipReplacementHashes(); err != nil {
		t.Fatalf("derive recovery membership catalog bodies: %v", err)
	}
	if _, _, err := sourceRecoveryObligationReplacementHashes(); err != nil {
		t.Fatalf("derive recovery obligation catalog bodies: %v", err)
	}
}
