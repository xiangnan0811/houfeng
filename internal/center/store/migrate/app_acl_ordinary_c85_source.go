package migrate

import (
	"fmt"
	"io/fs"
	"sort"

	"houfeng/db/migrations"
	"houfeng/internal/center/platformmigrate"
)

const ordinaryComposeC85Migration = "0085_ordinary_compose_retained_attachment_gc.sql"
const ordinaryComposeC85Path = "ordinary_compose/" + ordinaryComposeC85Migration

type ordinaryComposeC85MigrationFS struct{}

func (ordinaryComposeC85MigrationFS) Open(name string) (fs.File, error) {
	if name == ordinaryComposeC85Migration {
		return migrations.OrdinaryComposeFS.Open(ordinaryComposeC85Path)
	}
	return migrations.FS.Open(name)
}

func (ordinaryComposeC85MigrationFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(migrations.FS, name)
	if err != nil || name != "." {
		return entries, err
	}
	entry, err := fs.Stat(migrations.OrdinaryComposeFS, ordinaryComposeC85Path)
	if err != nil {
		return nil, fmt.Errorf("read ordinary Compose C85 migration: %w", err)
	}
	entries = append(entries, fs.FileInfoToDirEntry(entry))
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func ordinaryComposeC85Fragment() AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{Migration: ordinaryComposeC85Migration, Privileges: func(string) []AppACLPrivilege { return nil }}
	fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: "compose_membership_c85_binding"})
	for _, identity := range []string{
		"c85_local_completed_task_proof(g blob_gc_deletions)",
		"c85_retained_local_owner(id text)",
		"c85_retained_local_successor(id text)",
		"bind_compose_membership_c85(predecessor_manifest bytea, activation bytea, rotation bytea)",
	} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: identity})
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}})
	}
	for _, identity := range []string{
		"local_blob_restore_matches(uuid, uuid, text)",
		"record_deletion_completed_obligation_v2(id text)",
		"compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)",
	} {
		contract := AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	return fragment
}

func ordinaryComposeC85Fragments() []AppACLCurrentMigrationFragment {
	fragments := make([]AppACLCurrentMigrationFragment, 0, len(appACLCurrentMigrationFragments)+1)
	fragments = append(fragments, appACLCurrentMigrationFragments...)
	return append(fragments, ordinaryComposeC85Fragment())
}

func compileOrdinaryComposeC85Contract() (appACLCurrentSourceContract, error) {
	return compileAppACLCurrentSourceContract(ordinaryComposeC85MigrationFS{}, ordinaryComposeC85Fragments())
}

// CompileOrdinaryComposeC85SourceIdentity returns the source and privileges of
// the ordinary local Compose endpoint without changing the root C84 contract.
func CompileOrdinaryComposeC85SourceIdentity(databaseName string, roles platformmigrate.AppRoleSetV2) (AppACLCurrentSourceIdentity, error) {
	source, err := compileOrdinaryComposeC85Contract()
	if err != nil {
		return AppACLCurrentSourceIdentity{}, err
	}
	return compileAppACLSourceIdentity(databaseName, roles, source)
}
