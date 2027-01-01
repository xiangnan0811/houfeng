package migrate

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/db/migrations"
	"houfeng/internal/center/platformmigrate"
)

const ordinaryComposeC88Migration = "0088_record_trash_policy.sql"

type ordinaryComposeC88MigrationFS struct{}

type ordinaryComposeC88FileInfo struct {
	fs.FileInfo
	size int64
}

func (ordinaryComposeC88FileInfo) Name() string  { return ordinaryComposeC88Migration }
func (i ordinaryComposeC88FileInfo) Size() int64 { return i.size }

func ordinaryComposeC88Bytes() ([]byte, error) {
	var parts [][]byte
	for _, path := range []string{"trash_v2/10_policy.sql", "trash_v2/20_membership.sql"} {
		part, err := fs.ReadFile(migrations.TrashV2FS, path)
		if err != nil {
			return nil, fmt.Errorf("read ordinary C88 fragment %s: %w", path, err)
		}
		parts = append(parts, part)
	}
	return bytes.Join(parts, []byte("\n")), nil
}

func (ordinaryComposeC88MigrationFS) Open(name string) (fs.File, error) {
	if name != ordinaryComposeC88Migration {
		return (ordinaryComposeC87MigrationFS{}).Open(name)
	}
	content, err := ordinaryComposeC88Bytes()
	if err != nil {
		return nil, err
	}
	info, err := fs.Stat(migrations.TrashV2FS, "trash_v2/20_membership.sql")
	if err != nil {
		return nil, err
	}
	return ordinaryComposeC87File{Reader: bytes.NewReader(content), info: ordinaryComposeC88FileInfo{FileInfo: info, size: int64(len(content))}}, nil
}
func (ordinaryComposeC88MigrationFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := (ordinaryComposeC87MigrationFS{}).ReadDir(name)
	if err != nil || name != "." {
		return entries, err
	}
	info, err := fs.Stat(ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Migration)
	if err != nil {
		return nil, err
	}
	entries = append(entries, fs.FileInfoToDirEntry(info))
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}
func isOrdinaryComposeC88(source appACLCurrentSourceContract) bool {
	return len(source.sources.names) > 0 && source.sources.names[len(source.sources.names)-1] == ordinaryComposeC88Migration
}
func ordinaryComposeC88Base(current appACLCurrentSourceContract) (appACLCurrentSourceContract, error) {
	base, err := compileAppACLCurrentSourceContract(ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Fragments())
	if err != nil {
		return appACLCurrentSourceContract{}, err
	}
	if !isOrdinaryComposeC88(current) || len(current.sources.names) != len(base.sources.names)+1 {
		return appACLCurrentSourceContract{}, fmt.Errorf("ordinary C88 requires exact C87 plus its policy suffix")
	}
	prefix, err := appACLCurrentMigrationSubset(current.sources, 0, len(base.sources.names))
	if err != nil || !bytes.Equal(prefix.canonicalSet, base.sources.canonicalSet) {
		return appACLCurrentSourceContract{}, fmt.Errorf("ordinary C88 base differs from exact C87")
	}
	return base, nil
}
func classifyOrdinaryComposeC88ManifestShape(current appACLCurrentSourceContract, transitions []appACLCurrentTransition, applied []MigrationChecksumEntry, manifests []AppACLManifestPersistedV1, head *AppACLManifestHeadV1, migrator, databaseName string, bindings []AppACLRoleBinding) (appACLCurrentManifestShape, error) {
	c87, err := ordinaryComposeC88Base(current)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	c85, err := ordinaryComposeC87Base(c87)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	c84, _, err := ordinaryComposeC85Predecessor(c85)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	if head == nil {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C88 manifest head is null")
	}
	if err := ValidateAppACLManifestChainV1(manifests, *head); err != nil {
		return appACLCurrentManifestShape{}, fmt.Errorf("validate ordinary C88 manifest chain: %w", err)
	}
	latest := manifests[len(manifests)-1]
	if latest.MigratorCatalogRole != migrator {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C88 migrator differs")
	}
	compilePrivileges := func(source appACLCurrentSourceContract) ([]byte, error) {
		contract, err := compileAppACLCurrentCatalogContract(source, databaseName, bindings, migrator)
		if err != nil {
			return nil, err
		}
		return canonicalPrivilegeSetBodyForBindings(contract.RoleBindings, contract.Privileges)
	}
	currentEndpoint := bytes.Equal(latest.CanonicalMigrationSet, current.sources.canonicalSet)
	priorManifests, priorApplied, priorHead := manifests, applied, head
	if currentEndpoint {
		privileges, err := compilePrivileges(current)
		if err != nil {
			return appACLCurrentManifestShape{}, err
		}
		if !bytes.Equal(latest.CanonicalPrivilegeSet, privileges) {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C88 privileges differ")
		}
		if err := compareAppACLCurrentMigrationEntries(current.sources.canonicalSet, applied, "ordinary C88 migration ledger"); err != nil {
			return appACLCurrentManifestShape{}, err
		}
		if len(manifests) == 1 {
			return appACLCurrentManifestShape{kind: appACLCurrentManifestShapeGenesis, latest: latest}, nil
		}
		priorManifests = manifests[:len(manifests)-1]
		prior := priorManifests[len(priorManifests)-1]
		priorHead = &AppACLManifestHeadV1{ManifestRevision: prior.ManifestRevision, ManifestDigest: prior.ManifestDigest}
	}
	prior := priorManifests[len(priorManifests)-1]
	var predecessor appACLCurrentSourceContract
	var profile appACLCurrentProfileID
	switch {
	case bytes.Equal(prior.CanonicalMigrationSet, c87.sources.canonicalSet):
		predecessor, profile = c87, appACLCurrentProfileP87
	case bytes.Equal(prior.CanonicalMigrationSet, c85.sources.canonicalSet):
		predecessor, profile = c85, appACLCurrentProfileP85
	case bytes.Equal(prior.CanonicalMigrationSet, c84.sources.canonicalSet):
		predecessor, profile = c84, appACLCurrentProfileP84
	default:
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C88 requires an exact C84, C85 or C87 predecessor")
	}
	if currentEndpoint {
		priorApplied = make([]MigrationChecksumEntry, 0, len(applied))
		for _, entry := range applied {
			if _, ok := predecessor.sources.sources[entry.Filename]; ok {
				priorApplied = append(priorApplied, entry)
			}
		}
	}
	privileges, err := compilePrivileges(predecessor)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	priorShape, err := classifyAppACLCurrentManifestShape(predecessor, transitions, priorApplied, priorManifests, priorHead, privileges, migrator, databaseName, bindings)
	if err != nil || priorShape.kind == appACLCurrentManifestShapePredecessor {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C88 predecessor history is invalid")
	}
	suffix, err := appACLCurrentMigrationSubset(current.sources, len(predecessor.sources.names), len(current.sources.names))
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	edge := appACLCurrentTransition{profile: profile, predecessor: predecessor, successor: suffix}
	kind := appACLCurrentManifestShapePredecessor
	if currentEndpoint {
		kind = appACLCurrentManifestShapeSuccessor
	}
	return appACLCurrentManifestShape{kind: kind, latest: latest, transition: &edge}, nil
}
func ConvergeOrdinaryComposeC88(ctx context.Context, db *pgxpool.Pool, runtimeRole, adminRole, deletionWorkerRole string, predecessor [32]byte) (AppACLManifestPersistedV1, error) {
	if db == nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("ordinary C88 convergence has no PostgreSQL pool")
	}
	dependencies := defaultAppACLCurrentConvergenceDependencies()
	dependencies.ordinaryC88 = true
	if predecessor != ([32]byte{}) {
		dependencies.ordinaryPredecessor = &predecessor
	}
	return convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, runtimeRole, adminRole, deletionWorkerRole, ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Fragments(), dependencies)
}
func CompileOrdinaryComposeC88SourceIdentity(databaseName string, roles platformmigrate.AppRoleSetV2) (AppACLCurrentSourceIdentity, error) {
	source, err := compileAppACLCurrentSourceContract(ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Fragments())
	if err != nil {
		return AppACLCurrentSourceIdentity{}, err
	}
	return compileAppACLSourceIdentity(databaseName, roles, source)
}
func admitOrdinaryComposeC88(ctx context.Context, db *pgxpool.Pool, subject AppACLSubject) error {
	if db == nil {
		return fmt.Errorf("ordinary C88 admission has no PostgreSQL pool")
	}
	return admitAppACLCurrentWithDependencies(ctx, ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Fragments(), defaultAppACLCurrentAdmissionDependencies(db), subject)
}
func AdmitOrdinaryComposeC88Runtime(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC88(ctx, db, AppACLSubjectCenterRuntime)
}
func AdmitOrdinaryComposeC88DeletionWorker(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC88(ctx, db, AppACLSubjectRecordDeletionWorker)
}
func ProjectOrdinaryComposeC88MembershipV2(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, activation, rotation []byte, predecessor *[32]byte) ([]byte, error) {
	if predecessor != nil && *predecessor == ([32]byte{}) {
		return nil, fmt.Errorf("ordinary C88 projection predecessor is zero")
	}
	return projectComposeMembershipV2(ctx, db, roles, activation, rotation, predecessor, nil, false, false, true, false, false, false, false)
}
func ReadOrdinaryComposeC88SnapshotInTransaction(ctx context.Context, tx pgx.Tx) (OrdinaryComposeAppACLSnapshot, error) {
	if ctx == nil || tx == nil {
		return OrdinaryComposeAppACLSnapshot{}, fmt.Errorf("ordinary C88 snapshot transaction unavailable")
	}
	source, err := compileAppACLCurrentSourceContract(ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Fragments())
	if err != nil {
		return OrdinaryComposeAppACLSnapshot{}, err
	}
	transitions, err := compileAppACLCurrentTransitions(source, appACLCurrentTransitionDefinitions)
	if err != nil {
		return OrdinaryComposeAppACLSnapshot{}, err
	}
	if err := requireOrdinaryComposeC85AuthorityAbsent(ctx, tx, false); err != nil {
		return OrdinaryComposeAppACLSnapshot{}, err
	}
	return readAppACLMaintenanceSnapshotInTransaction(ctx, tx, nil, source, transitions, true)
}
