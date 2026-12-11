package migrate

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/db/migrations"
)

const sourceRecoveryMigration = "0086_record_deletion_source_cursor.sql"
const sourceRecoveryPath = "source_recovery/" + sourceRecoveryMigration

type sourceRecoveryMigrationFS struct{}

func (sourceRecoveryMigrationFS) Open(name string) (fs.File, error) {
	if name == sourceRecoveryMigration {
		return migrations.SourceRecoveryFS.Open(sourceRecoveryPath)
	}
	return migrations.FS.Open(name)
}

func (sourceRecoveryMigrationFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(migrations.FS, name)
	if err != nil || name != "." {
		return entries, err
	}
	entry, err := fs.Stat(migrations.SourceRecoveryFS, sourceRecoveryPath)
	if err != nil {
		return nil, fmt.Errorf("read source recovery migration: %w", err)
	}
	entries = append(entries, fs.FileInfoToDirEntry(entry))
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func sourceRecoveryFragments() []AppACLCurrentMigrationFragment {
	fragments := make([]AppACLCurrentMigrationFragment, 0, len(appACLCurrentMigrationFragments)+1)
	fragments = append(fragments, appACLCurrentMigrationFragments...)
	function := AppACLCurrentFunctionContract{SchemaName: appACLManagedPublicSchemaR1, Identity: "record_deletion_replay_v1(bytea)", Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
	return append(fragments, AppACLCurrentMigrationFragment{
		Migration:            sourceRecoveryMigration,
		Privileges:           func(string) []AppACLPrivilege { return nil },
		FunctionReplacements: []AppACLCurrentFunctionReplacement{{Before: function, After: function}},
	})
}

func compileSourceRecoveryContract() (appACLCurrentSourceContract, error) {
	return compileAppACLCurrentSourceContract(sourceRecoveryMigrationFS{}, sourceRecoveryFragments())
}

// IsSourceRecoveryMigrationSet identifies the exact embedded source-only set.
func IsSourceRecoveryMigrationSet(body []byte) bool {
	source, err := compileSourceRecoveryContract()
	return err == nil && bytes.Equal(body, source.sources.canonicalSet)
}

// sourceRecoveryRoot proves that this overlay contains the unchanged root
// source and exactly the source-only suffix, never the ordinary C85 overlay.
func sourceRecoveryRoot(current appACLCurrentSourceContract) (appACLCurrentSourceContract, error) {
	root, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		return appACLCurrentSourceContract{}, err
	}
	if len(current.sources.names) != len(root.sources.names)+1 || current.sources.names[len(current.sources.names)-1] != sourceRecoveryMigration {
		return appACLCurrentSourceContract{}, fmt.Errorf("source recovery requires exact root source and one suffix")
	}
	prefix, err := appACLCurrentMigrationSubset(current.sources, 0, len(root.sources.names))
	if err != nil || !bytes.Equal(prefix.canonicalSet, root.sources.canonicalSet) {
		return appACLCurrentSourceContract{}, fmt.Errorf("source recovery root source differs")
	}
	expected, err := compileSourceRecoveryContract()
	if err != nil || !bytes.Equal(current.sources.canonicalSet, expected.sources.canonicalSet) {
		return appACLCurrentSourceContract{}, fmt.Errorf("source recovery migration source differs")
	}
	return root, nil
}

// ConvergeSourceRecoveryAppACLCurrent is used by the guarded source migrator.
// It admits only an exact P80 predecessor or its exact recovery successor.
func ConvergeSourceRecoveryAppACLCurrent(ctx context.Context, db *pgxpool.Pool, runtimeRole, adminRole, deletionWorkerRole string) (AppACLManifestPersistedV1, error) {
	if db == nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("source recovery convergence has no PostgreSQL pool")
	}
	dependencies := defaultAppACLCurrentConvergenceDependencies()
	dependencies.sourceRecovery = true
	return convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, runtimeRole, adminRole, deletionWorkerRole, sourceRecoveryMigrationFS{}, sourceRecoveryFragments(), dependencies)
}

func classifySourceRecoveryManifestShape(current appACLCurrentSourceContract, transitions []appACLCurrentTransition, applied []MigrationChecksumEntry, manifests []AppACLManifestPersistedV1, head *AppACLManifestHeadV1, compiledPrivileges []byte, migratorRole, databaseName string, roleBindings []AppACLRoleBinding) (appACLCurrentManifestShape, error) {
	root, err := sourceRecoveryRoot(current)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	p80 := appACLCurrentTransitionForProfile(transitions, appACLCurrentProfileP80)
	if p80 == nil || head == nil || len(manifests) == 0 || ValidateAppACLManifestChainV1(manifests, *head) != nil {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("source recovery requires a valid P80 history")
	}
	latest := manifests[len(manifests)-1]
	atRecovery := bytes.Equal(latest.CanonicalMigrationSet, current.sources.canonicalSet)
	priorManifests, priorHead, priorApplied := manifests, head, applied
	if atRecovery {
		if len(manifests) < 2 || len(applied) < len(p80.predecessor.sources.names) || !bytes.Equal(latest.CanonicalPrivilegeSet, compiledPrivileges) || latest.MigratorCatalogRole != migratorRole {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("source recovery successor differs")
		}
		if err := compareAppACLCurrentMigrationEntries(current.sources.canonicalSet, applied, "source recovery migration ledger"); err != nil {
			return appACLCurrentManifestShape{}, err
		}
		priorManifests = manifests[:len(manifests)-1]
		previous := priorManifests[len(priorManifests)-1]
		priorHead = &AppACLManifestHeadV1{ManifestRevision: previous.ManifestRevision, ManifestDigest: previous.ManifestDigest}
		priorApplied = applied[:len(p80.predecessor.sources.names)]
	}
	prior, err := classifyAppACLCurrentManifestShape(root, transitions, priorApplied, priorManifests, priorHead, compiledPrivileges, migratorRole, databaseName, roleBindings)
	if err != nil || prior.kind != appACLCurrentManifestShapePredecessor || prior.transition == nil || prior.transition.profile != appACLCurrentProfileP80 {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("source recovery requires the exact P80 predecessor")
	}
	edge := *prior.transition
	edge.successor, err = appACLCurrentMigrationSubset(current.sources, len(edge.predecessor.sources.names), len(current.sources.names))
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	if atRecovery {
		return appACLCurrentManifestShape{kind: appACLCurrentManifestShapeSuccessor, latest: latest, transition: &edge}, nil
	}
	return appACLCurrentManifestShape{kind: appACLCurrentManifestShapePredecessor, latest: latest, transition: &edge}, nil
}

func sourceRecoveryReplayBody(sql string) (string, error) {
	const name = "public.record_deletion_replay_v1"
	if strings.Count(sql, "function "+name+"(") != 1 {
		return "", fmt.Errorf("source recovery replay declaration is ambiguous")
	}
	return composeMembershipSQLBody(sql, name)
}

func verifySourceRecoveryReplayBody(ctx context.Context, tx pgx.Tx) error {
	sql, err := migrations.SourceRecoveryFS.ReadFile(sourceRecoveryPath)
	if err != nil {
		return err
	}
	body, err := sourceRecoveryReplayBody(string(sql))
	if err != nil {
		return err
	}
	var matches bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from pg_catalog.pg_proc p
		join pg_catalog.pg_namespace n on n.oid=p.pronamespace
		where n.nspname='public' and p.proname='record_deletion_replay_v1'
		and p.proargtypes='17'::oidvector and p.pronargs=1
		and pg_catalog.encode(pg_catalog.sha256(pg_catalog.convert_to(p.prosrc,'UTF8')),'hex')=$1)`, composeMembershipBodyHash(body)).Scan(&matches); err != nil {
		return fmt.Errorf("read source recovery replay body: %w", err)
	}
	if !matches {
		return fmt.Errorf("source recovery replay body differs from embedded migration")
	}
	return nil
}
