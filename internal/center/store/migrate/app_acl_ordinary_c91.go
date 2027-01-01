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

const ordinaryComposeC91Migration = "0091_telemetry_windows.sql"

type ordinaryComposeC91MigrationFS struct{}

type ordinaryComposeC91FileInfo struct {
	fs.FileInfo
	size int64
}

func (ordinaryComposeC91FileInfo) Name() string  { return ordinaryComposeC91Migration }
func (i ordinaryComposeC91FileInfo) Size() int64 { return i.size }

func ordinaryComposeC91Bytes() ([]byte, error) {
	var parts [][]byte
	for _, part := range []struct {
		source fs.FS
		path   string
	}{
		{migrations.OrdinaryComposeFS, "ordinary_compose/0091_telemetry_windows.sql"},
		{migrations.TrashV2FS, "trash_v2/70_membership_c91.sql"},
	} {
		content, err := fs.ReadFile(part.source, part.path)
		if err != nil {
			return nil, fmt.Errorf("read ordinary C91 fragment %s: %w", part.path, err)
		}
		parts = append(parts, content)
	}
	return bytes.Join(parts, []byte("\n")), nil
}

func (ordinaryComposeC91MigrationFS) Open(name string) (fs.File, error) {
	if name != ordinaryComposeC91Migration {
		return (ordinaryComposeC90MigrationFS{}).Open(name)
	}
	content, err := ordinaryComposeC91Bytes()
	if err != nil {
		return nil, err
	}
	info, err := fs.Stat(migrations.TrashV2FS, "trash_v2/70_membership_c91.sql")
	if err != nil {
		return nil, err
	}
	return ordinaryComposeC87File{Reader: bytes.NewReader(content), info: ordinaryComposeC91FileInfo{FileInfo: info, size: int64(len(content))}}, nil
}
func (ordinaryComposeC91MigrationFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := (ordinaryComposeC90MigrationFS{}).ReadDir(name)
	if err != nil || name != "." {
		return entries, err
	}
	info, err := fs.Stat(ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Migration)
	if err != nil {
		return nil, err
	}
	entries = append(entries, fs.FileInfoToDirEntry(info))
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}
func isOrdinaryComposeC91(source appACLCurrentSourceContract) bool {
	return len(source.sources.names) > 0 && source.sources.names[len(source.sources.names)-1] == ordinaryComposeC91Migration
}
func ordinaryComposeC91Base(current appACLCurrentSourceContract) (appACLCurrentSourceContract, error) {
	base, err := compileAppACLCurrentSourceContract(ordinaryComposeC90MigrationFS{}, ordinaryComposeC90Fragments())
	if err != nil {
		return appACLCurrentSourceContract{}, err
	}
	if !isOrdinaryComposeC91(current) || len(current.sources.names) != len(base.sources.names)+1 {
		return appACLCurrentSourceContract{}, fmt.Errorf("ordinary C91 requires exact C90 plus its telemetry suffix")
	}
	prefix, err := appACLCurrentMigrationSubset(current.sources, 0, len(base.sources.names))
	if err != nil || !bytes.Equal(prefix.canonicalSet, base.sources.canonicalSet) {
		return appACLCurrentSourceContract{}, fmt.Errorf("ordinary C91 base differs from exact C90")
	}
	return base, nil
}
func classifyOrdinaryComposeC91ManifestShape(current appACLCurrentSourceContract, transitions []appACLCurrentTransition, applied []MigrationChecksumEntry, manifests []AppACLManifestPersistedV1, head *AppACLManifestHeadV1, migrator, databaseName string, bindings []AppACLRoleBinding) (appACLCurrentManifestShape, error) {
	c90, err := ordinaryComposeC91Base(current)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	c89, err := ordinaryComposeC90Base(c90)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	c88, err := ordinaryComposeC89Base(c89)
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
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C91 manifest head is null")
	}
	if err := ValidateAppACLManifestChainV1(manifests, *head); err != nil {
		return appACLCurrentManifestShape{}, fmt.Errorf("validate ordinary C91 manifest chain: %w", err)
	}
	latest := manifests[len(manifests)-1]
	if latest.MigratorCatalogRole != migrator {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C91 migrator differs")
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
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C91 privileges differ")
		}
		if err := compareAppACLCurrentMigrationEntries(current.sources.canonicalSet, applied, "ordinary C91 migration ledger"); err != nil {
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
	case bytes.Equal(prior.CanonicalMigrationSet, c90.sources.canonicalSet):
		predecessor, profile = c90, appACLCurrentProfileP90
	case bytes.Equal(prior.CanonicalMigrationSet, c89.sources.canonicalSet):
		predecessor, profile = c89, appACLCurrentProfileP89
	case bytes.Equal(prior.CanonicalMigrationSet, c88.sources.canonicalSet):
		predecessor, profile = c88, appACLCurrentProfileP88
	case bytes.Equal(prior.CanonicalMigrationSet, c87.sources.canonicalSet):
		predecessor, profile = c87, appACLCurrentProfileP87
	case bytes.Equal(prior.CanonicalMigrationSet, c85.sources.canonicalSet):
		predecessor, profile = c85, appACLCurrentProfileP85
	case bytes.Equal(prior.CanonicalMigrationSet, c84.sources.canonicalSet):
		predecessor, profile = c84, appACLCurrentProfileP84
	default:
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C91 requires an exact C84, C85, C87, C88, C89 or C90 predecessor")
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
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C91 predecessor history is invalid")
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
func ordinaryC91TransitionSuffix(transition appACLCurrentTransition) bool {
	switch transition.profile {
	case appACLCurrentProfileP90:
		return equalAppACLCurrentMigrationNames(transition.successor.names, []string{ordinaryComposeC91Migration})
	case appACLCurrentProfileP89:
		return equalAppACLCurrentMigrationNames(transition.successor.names, []string{ordinaryComposeC90Migration, ordinaryComposeC91Migration})
	case appACLCurrentProfileP88:
		return equalAppACLCurrentMigrationNames(transition.successor.names, []string{ordinaryComposeC89Migration, ordinaryComposeC90Migration, ordinaryComposeC91Migration})
	case appACLCurrentProfileP87:
		return equalAppACLCurrentMigrationNames(transition.successor.names, []string{ordinaryComposeC88Migration, ordinaryComposeC89Migration, ordinaryComposeC90Migration, ordinaryComposeC91Migration})
	case appACLCurrentProfileP85:
		return equalAppACLCurrentMigrationNames(transition.successor.names, []string{ordinaryComposeC87Migration, ordinaryComposeC88Migration, ordinaryComposeC89Migration, ordinaryComposeC90Migration, ordinaryComposeC91Migration})
	case appACLCurrentProfileP84:
		return equalAppACLCurrentMigrationNames(transition.successor.names, []string{ordinaryComposeC85Migration, ordinaryComposeC87Migration, ordinaryComposeC88Migration, ordinaryComposeC89Migration, ordinaryComposeC90Migration, ordinaryComposeC91Migration})
	}
	return false
}

func ConvergeOrdinaryComposeC91(ctx context.Context, db *pgxpool.Pool, runtimeRole, adminRole, deletionWorkerRole string, predecessor [32]byte) (AppACLManifestPersistedV1, error) {
	if db == nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("ordinary C91 convergence has no PostgreSQL pool")
	}
	dependencies := defaultAppACLCurrentConvergenceDependencies()
	dependencies.ordinaryC91 = true
	if predecessor != ([32]byte{}) {
		dependencies.ordinaryPredecessor = &predecessor
	}
	return convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, runtimeRole, adminRole, deletionWorkerRole, ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Fragments(), dependencies)
}
func CompileOrdinaryComposeC91SourceIdentity(databaseName string, roles platformmigrate.AppRoleSetV2) (AppACLCurrentSourceIdentity, error) {
	source, err := compileAppACLCurrentSourceContract(ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Fragments())
	if err != nil {
		return AppACLCurrentSourceIdentity{}, err
	}
	return compileAppACLSourceIdentity(databaseName, roles, source)
}
func admitOrdinaryComposeC91(ctx context.Context, db *pgxpool.Pool, subject AppACLSubject) error {
	if db == nil {
		return fmt.Errorf("ordinary C91 admission has no PostgreSQL pool")
	}
	return admitAppACLCurrentWithDependencies(ctx, ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Fragments(), defaultAppACLCurrentAdmissionDependencies(db), subject)
}
func AdmitOrdinaryComposeC91Runtime(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC91(ctx, db, AppACLSubjectCenterRuntime)
}
func AdmitOrdinaryComposeC91DeletionWorker(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC91(ctx, db, AppACLSubjectRecordDeletionWorker)
}
func ProjectOrdinaryComposeC91MembershipV2(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, activation, rotation []byte, predecessor *[32]byte) ([]byte, error) {
	if predecessor != nil && *predecessor == ([32]byte{}) {
		return nil, fmt.Errorf("ordinary C91 projection predecessor is zero")
	}
	return projectComposeMembershipV2(ctx, db, roles, activation, rotation, predecessor, nil, false, false, false, false, false, true, false)
}
func ReadOrdinaryComposeC91SnapshotInTransaction(ctx context.Context, tx pgx.Tx) (OrdinaryComposeAppACLSnapshot, error) {
	if ctx == nil || tx == nil {
		return OrdinaryComposeAppACLSnapshot{}, fmt.Errorf("ordinary C91 snapshot transaction unavailable")
	}
	source, err := compileAppACLCurrentSourceContract(ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Fragments())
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
