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

const ordinaryComposeC89Migration = "0089_record_trash_policy_opt_in.sql"

type ordinaryComposeC89MigrationFS struct{}

type ordinaryComposeC89FileInfo struct {
	fs.FileInfo
	size int64
}

func (ordinaryComposeC89FileInfo) Name() string  { return ordinaryComposeC89Migration }
func (i ordinaryComposeC89FileInfo) Size() int64 { return i.size }

func ordinaryComposeC89Bytes() ([]byte, error) {
	var parts [][]byte
	for _, path := range []string{"trash_v2/30_policy_opt_in.sql", "trash_v2/40_membership_c89.sql"} {
		part, err := fs.ReadFile(migrations.TrashV2FS, path)
		if err != nil {
			return nil, fmt.Errorf("read ordinary C89 fragment %s: %w", path, err)
		}
		parts = append(parts, part)
	}
	return bytes.Join(parts, []byte("\n")), nil
}

func (ordinaryComposeC89MigrationFS) Open(name string) (fs.File, error) {
	if name != ordinaryComposeC89Migration {
		return (ordinaryComposeC88MigrationFS{}).Open(name)
	}
	content, err := ordinaryComposeC89Bytes()
	if err != nil {
		return nil, err
	}
	info, err := fs.Stat(migrations.TrashV2FS, "trash_v2/40_membership_c89.sql")
	if err != nil {
		return nil, err
	}
	return ordinaryComposeC87File{Reader: bytes.NewReader(content), info: ordinaryComposeC89FileInfo{FileInfo: info, size: int64(len(content))}}, nil
}
func (ordinaryComposeC89MigrationFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := (ordinaryComposeC88MigrationFS{}).ReadDir(name)
	if err != nil || name != "." {
		return entries, err
	}
	info, err := fs.Stat(ordinaryComposeC89MigrationFS{}, ordinaryComposeC89Migration)
	if err != nil {
		return nil, err
	}
	entries = append(entries, fs.FileInfoToDirEntry(info))
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}
func isOrdinaryComposeC89(source appACLCurrentSourceContract) bool {
	return len(source.sources.names) > 0 && source.sources.names[len(source.sources.names)-1] == ordinaryComposeC89Migration
}
func ordinaryComposeC89Base(current appACLCurrentSourceContract) (appACLCurrentSourceContract, error) {
	base, err := compileAppACLCurrentSourceContract(ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Fragments())
	if err != nil {
		return appACLCurrentSourceContract{}, err
	}
	if !isOrdinaryComposeC89(current) || len(current.sources.names) != len(base.sources.names)+1 {
		return appACLCurrentSourceContract{}, fmt.Errorf("ordinary C89 requires exact C88 plus its policy suffix")
	}
	prefix, err := appACLCurrentMigrationSubset(current.sources, 0, len(base.sources.names))
	if err != nil || !bytes.Equal(prefix.canonicalSet, base.sources.canonicalSet) {
		return appACLCurrentSourceContract{}, fmt.Errorf("ordinary C89 base differs from exact C88")
	}
	return base, nil
}
func classifyOrdinaryComposeC89ManifestShape(current appACLCurrentSourceContract, transitions []appACLCurrentTransition, applied []MigrationChecksumEntry, manifests []AppACLManifestPersistedV1, head *AppACLManifestHeadV1, migrator, databaseName string, bindings []AppACLRoleBinding) (appACLCurrentManifestShape, error) {
	c88, err := ordinaryComposeC89Base(current)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	c87, err := ordinaryComposeC88Base(c88)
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
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C89 manifest head is null")
	}
	if err := ValidateAppACLManifestChainV1(manifests, *head); err != nil {
		return appACLCurrentManifestShape{}, fmt.Errorf("validate ordinary C89 manifest chain: %w", err)
	}
	latest := manifests[len(manifests)-1]
	if latest.MigratorCatalogRole != migrator {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C89 migrator differs")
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
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C89 privileges differ")
		}
		if err := compareAppACLCurrentMigrationEntries(current.sources.canonicalSet, applied, "ordinary C89 migration ledger"); err != nil {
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
	case bytes.Equal(prior.CanonicalMigrationSet, c88.sources.canonicalSet):
		predecessor, profile = c88, appACLCurrentProfileP88
	case bytes.Equal(prior.CanonicalMigrationSet, c87.sources.canonicalSet):
		predecessor, profile = c87, appACLCurrentProfileP87
	case bytes.Equal(prior.CanonicalMigrationSet, c85.sources.canonicalSet):
		predecessor, profile = c85, appACLCurrentProfileP85
	case bytes.Equal(prior.CanonicalMigrationSet, c84.sources.canonicalSet):
		predecessor, profile = c84, appACLCurrentProfileP84
	default:
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C89 requires an exact C84, C85, C87 or C88 predecessor")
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
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C89 predecessor history is invalid")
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
func ConvergeOrdinaryComposeC89(ctx context.Context, db *pgxpool.Pool, runtimeRole, adminRole, deletionWorkerRole string, predecessor [32]byte) (AppACLManifestPersistedV1, error) {
	if db == nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("ordinary C89 convergence has no PostgreSQL pool")
	}
	dependencies := defaultAppACLCurrentConvergenceDependencies()
	dependencies.ordinaryC89 = true
	if predecessor != ([32]byte{}) {
		dependencies.ordinaryPredecessor = &predecessor
	}
	return convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, runtimeRole, adminRole, deletionWorkerRole, ordinaryComposeC89MigrationFS{}, ordinaryComposeC89Fragments(), dependencies)
}
func CompileOrdinaryComposeC89SourceIdentity(databaseName string, roles platformmigrate.AppRoleSetV2) (AppACLCurrentSourceIdentity, error) {
	source, err := compileAppACLCurrentSourceContract(ordinaryComposeC89MigrationFS{}, ordinaryComposeC89Fragments())
	if err != nil {
		return AppACLCurrentSourceIdentity{}, err
	}
	return compileAppACLSourceIdentity(databaseName, roles, source)
}
func admitOrdinaryComposeC89(ctx context.Context, db *pgxpool.Pool, subject AppACLSubject) error {
	if db == nil {
		return fmt.Errorf("ordinary C89 admission has no PostgreSQL pool")
	}
	return admitAppACLCurrentWithDependencies(ctx, ordinaryComposeC89MigrationFS{}, ordinaryComposeC89Fragments(), defaultAppACLCurrentAdmissionDependencies(db), subject)
}
func AdmitOrdinaryComposeC89Runtime(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC89(ctx, db, AppACLSubjectCenterRuntime)
}
func AdmitOrdinaryComposeC89DeletionWorker(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC89(ctx, db, AppACLSubjectRecordDeletionWorker)
}
func ProjectOrdinaryComposeC89MembershipV2(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, activation, rotation []byte, predecessor *[32]byte) ([]byte, error) {
	if predecessor != nil && *predecessor == ([32]byte{}) {
		return nil, fmt.Errorf("ordinary C89 projection predecessor is zero")
	}
	return projectComposeMembershipV2(ctx, db, roles, activation, rotation, predecessor, nil, false, false, false, true, false, false, false)
}
func ReadOrdinaryComposeC89SnapshotInTransaction(ctx context.Context, tx pgx.Tx) (OrdinaryComposeAppACLSnapshot, error) {
	if ctx == nil || tx == nil {
		return OrdinaryComposeAppACLSnapshot{}, fmt.Errorf("ordinary C89 snapshot transaction unavailable")
	}
	source, err := compileAppACLCurrentSourceContract(ordinaryComposeC89MigrationFS{}, ordinaryComposeC89Fragments())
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
