package migrate

import (
	"fmt"
	"io/fs"
	"sort"

	"houfeng/db/migrations"
)

const protectedComposeRecoveryMigration = "0085_source_compose_recovery.sql"
const protectedComposeRecoveryMigrationPath = "source_recovery/" + protectedComposeRecoveryMigration

// protectedComposeRecoveryMigrationFS exposes C84 plus the protected Compose
// recovery migration, independently of the source cursor migration.
type protectedComposeRecoveryMigrationFS struct{}

func (protectedComposeRecoveryMigrationFS) Open(name string) (fs.File, error) {
	if name == protectedComposeRecoveryMigration {
		return migrations.SourceRecoveryFS.Open(protectedComposeRecoveryMigrationPath)
	}
	return migrations.FS.Open(name)
}

func (protectedComposeRecoveryMigrationFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(migrations.FS, name)
	if err != nil || name != "." {
		return entries, err
	}
	entry, err := fs.Stat(migrations.SourceRecoveryFS, protectedComposeRecoveryMigrationPath)
	if err != nil {
		return nil, fmt.Errorf("read source recovery migration: %w", err)
	}
	entries = append(entries, fs.FileInfoToDirEntry(entry))
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func compileProtectedComposeRecoveryContract() (appACLCurrentSourceContract, error) {
	fragments := make([]AppACLCurrentMigrationFragment, 0, len(appACLCurrentMigrationFragments)+1)
	fragments = append(fragments, appACLCurrentMigrationFragments...)
	fragments = append(fragments, sourceRecoveryAppACLCurrentMigrationFragment())
	return compileAppACLCurrentSourceContract(protectedComposeRecoveryMigrationFS{}, fragments)
}
