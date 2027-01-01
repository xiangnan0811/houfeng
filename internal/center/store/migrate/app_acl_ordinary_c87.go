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

const ordinaryComposeC87Migration = "0087_record_deletion_s3_v2.sql"

var ordinaryComposeC87Parts = [...]string{
	"s3_v2/10_inventory.sql",
	"s3_v2/15_reference.sql",
	"s3_v2/19_legacy.sql",
	"s3_v2/20_attachments.sql",
	"s3_v2/30_portability.sql",
	"s3_v2/40_command.sql",
	"s3_v2/50_terminal.sql",
	"s3_v2/60_membership.sql",
}

// C87 is a virtual single migration. Its ordered embedded fragments are read
// as one immutable source before convergence and share one ledger checksum.
type ordinaryComposeC87MigrationFS struct{}

type ordinaryComposeC87File struct {
	*bytes.Reader
	info fs.FileInfo
}

func (f ordinaryComposeC87File) Stat() (fs.FileInfo, error) { return f.info, nil }
func (ordinaryComposeC87File) Close() error                 { return nil }

type ordinaryComposeC87FileInfo struct {
	fs.FileInfo
	size int64
}

func (ordinaryComposeC87FileInfo) Name() string  { return ordinaryComposeC87Migration }
func (i ordinaryComposeC87FileInfo) Size() int64 { return i.size }

func ordinaryComposeC87Bytes() ([]byte, error) {
	parts := make([][]byte, 0, len(ordinaryComposeC87Parts))
	for _, path := range ordinaryComposeC87Parts {
		part, err := fs.ReadFile(migrations.S3V2FS, path)
		if err != nil {
			return nil, fmt.Errorf("read ordinary C87 fragment %s: %w", path, err)
		}
		parts = append(parts, part)
	}
	return bytes.Join(parts, []byte("\n")), nil
}

func (ordinaryComposeC87MigrationFS) Open(name string) (fs.File, error) {
	if name != ordinaryComposeC87Migration {
		return (ordinaryComposeC85MigrationFS{}).Open(name)
	}
	content, err := ordinaryComposeC87Bytes()
	if err != nil {
		return nil, err
	}
	info, err := fs.Stat(migrations.OrdinaryComposeFS, ordinaryComposeC85Path)
	if err != nil {
		return nil, err
	}
	return ordinaryComposeC87File{Reader: bytes.NewReader(content), info: ordinaryComposeC87FileInfo{FileInfo: info, size: int64(len(content))}}, nil
}

func (ordinaryComposeC87MigrationFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := (ordinaryComposeC85MigrationFS{}).ReadDir(name)
	if err != nil || name != "." {
		return entries, err
	}
	info, err := fs.Stat(ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Migration)
	if err != nil {
		return nil, err
	}
	entries = append(entries, fs.FileInfoToDirEntry(info))
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func isOrdinaryComposeC87(source appACLCurrentSourceContract) bool {
	return len(source.sources.names) > 0 && source.sources.names[len(source.sources.names)-1] == ordinaryComposeC87Migration
}

func ordinaryComposeC87Base(current appACLCurrentSourceContract) (appACLCurrentSourceContract, error) {
	base, err := compileOrdinaryComposeC85Contract()
	if err != nil {
		return appACLCurrentSourceContract{}, err
	}
	if !isOrdinaryComposeC87(current) || len(current.sources.names) != len(base.sources.names)+1 {
		return appACLCurrentSourceContract{}, fmt.Errorf("ordinary C87 requires exact C85 plus its single S3 suffix")
	}
	prefix, err := appACLCurrentMigrationSubset(current.sources, 0, len(base.sources.names))
	if err != nil || !bytes.Equal(prefix.canonicalSet, base.sources.canonicalSet) {
		return appACLCurrentSourceContract{}, fmt.Errorf("ordinary C87 base differs from exact C85")
	}
	return base, nil
}

func classifyOrdinaryComposeC87ManifestShape(current appACLCurrentSourceContract, transitions []appACLCurrentTransition, applied []MigrationChecksumEntry, manifests []AppACLManifestPersistedV1, head *AppACLManifestHeadV1, migrator, databaseName string, bindings []AppACLRoleBinding) (appACLCurrentManifestShape, error) {
	c85, err := ordinaryComposeC87Base(current)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	c84, _, err := ordinaryComposeC85Predecessor(c85)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	if head == nil {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C87 manifest head is null")
	}
	if err := ValidateAppACLManifestChainV1(manifests, *head); err != nil {
		return appACLCurrentManifestShape{}, fmt.Errorf("validate ordinary C87 manifest chain: %w", err)
	}
	latest := manifests[len(manifests)-1]
	if latest.MigratorCatalogRole != migrator {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C87 migrator differs")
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
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C87 privileges differ")
		}
		if err := compareAppACLCurrentMigrationEntries(current.sources.canonicalSet, applied, "ordinary C87 migration ledger"); err != nil {
			return appACLCurrentManifestShape{}, err
		}
		if len(manifests) == 1 {
			return appACLCurrentManifestShape{kind: appACLCurrentManifestShapeGenesis, latest: latest}, nil
		}
		priorManifests = manifests[:len(manifests)-1]
		prior := priorManifests[len(priorManifests)-1]
		priorHead = &AppACLManifestHeadV1{ManifestRevision: prior.ManifestRevision, ManifestDigest: prior.ManifestDigest}
		priorApplied = make([]MigrationChecksumEntry, 0, len(applied)-1)
		for _, entry := range applied {
			if entry.Filename != ordinaryComposeC87Migration {
				priorApplied = append(priorApplied, entry)
			}
		}
	}
	prior := priorManifests[len(priorManifests)-1]
	var predecessor appACLCurrentSourceContract
	var profile appACLCurrentProfileID
	switch {
	case bytes.Equal(prior.CanonicalMigrationSet, c85.sources.canonicalSet):
		predecessor, profile = c85, appACLCurrentProfileP85
	case bytes.Equal(prior.CanonicalMigrationSet, c84.sources.canonicalSet):
		predecessor, profile = c84, appACLCurrentProfileP84
		if currentEndpoint {
			filtered := make([]MigrationChecksumEntry, 0, len(priorApplied)-1)
			for _, entry := range priorApplied {
				if entry.Filename != ordinaryComposeC85Migration {
					filtered = append(filtered, entry)
				}
			}
			priorApplied = filtered
		}
	default:
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C87 requires an exact C84 or C85 predecessor")
	}
	privileges, err := compilePrivileges(predecessor)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	priorShape, err := classifyAppACLCurrentManifestShape(predecessor, transitions, priorApplied, priorManifests, priorHead, privileges, migrator, databaseName, bindings)
	if err != nil || priorShape.kind == appACLCurrentManifestShapePredecessor {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C87 predecessor history is invalid")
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

// ConvergeOrdinaryComposeC87 admits fresh databases and pinned ordinary cold successors.
func ConvergeOrdinaryComposeC87(ctx context.Context, db *pgxpool.Pool, runtimeRole, adminRole, deletionWorkerRole string, predecessor [32]byte) (AppACLManifestPersistedV1, error) {
	if db == nil {
		return AppACLManifestPersistedV1{}, fmt.Errorf("ordinary C87 convergence has no PostgreSQL pool")
	}
	dependencies := defaultAppACLCurrentConvergenceDependencies()
	dependencies.ordinaryC87 = true
	if predecessor != ([32]byte{}) {
		dependencies.ordinaryPredecessor = &predecessor
	}
	return convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, runtimeRole, adminRole, deletionWorkerRole, ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Fragments(), dependencies)
}

// CompileOrdinaryComposeC87SourceIdentity returns the exact ordinary C87 source and privileges.
func CompileOrdinaryComposeC87SourceIdentity(databaseName string, roles platformmigrate.AppRoleSetV2) (AppACLCurrentSourceIdentity, error) {
	source, err := compileAppACLCurrentSourceContract(ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Fragments())
	if err != nil {
		return AppACLCurrentSourceIdentity{}, err
	}
	return compileAppACLSourceIdentity(databaseName, roles, source)
}

// A committed successor may be replayed before projection, while the signed
// predecessor remains closed, or after the successor binding is published.
func requireOrdinaryComposeC87ReplayLaunch(ctx context.Context, tx pgx.Tx, predecessor, current AppACLManifestPersistedV1) error {
	var valid bool
	if err := tx.QueryRow(ctx, `select exists (
		select 1 from record_platform_internal.record_birth_launch_state l
		join record_platform_internal.compose_membership_transition t on t.singleton
		where l.singleton and l.revision is not null
		  and t.activation_command is not null and t.rotation_command is not null
		  and t.rotation_receipt=record_platform_internal.record_platform_projection_cas_receipt_v1(t.rotation_command)
		  and record_platform_internal.compose_membership_matches_manifest(t.manifest_digest,t.migration_set_digest,$1,$2)
		  and ((not l.opened and l.manifest_digest=$1) or
		       (l.manifest_digest=$3 and record_platform_internal.compose_membership_matches_manifest(t.manifest_digest,t.migration_set_digest,$3,$4)))
	)`, predecessor.ManifestDigest[:], predecessor.MigrationSetDigest[:], current.ManifestDigest[:], current.MigrationSetDigest[:]).Scan(&valid); err != nil {
		return fmt.Errorf("read ordinary C87 replay launch: %w", err)
	}
	if !valid {
		return fmt.Errorf("ordinary C87 replay requires the signed closed predecessor or bound successor launch")
	}
	return nil
}

func admitOrdinaryComposeC87(ctx context.Context, db *pgxpool.Pool, subject AppACLSubject) error {
	if db == nil {
		return fmt.Errorf("ordinary C87 admission has no PostgreSQL pool")
	}
	return admitAppACLCurrentWithDependencies(ctx, ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Fragments(), defaultAppACLCurrentAdmissionDependencies(db), subject)
}

func AdmitOrdinaryComposeC87Runtime(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC87(ctx, db, AppACLSubjectCenterRuntime)
}
func AdmitOrdinaryComposeC87DeletionWorker(ctx context.Context, db *pgxpool.Pool) error {
	return admitOrdinaryComposeC87(ctx, db, AppACLSubjectRecordDeletionWorker)
}
func ProjectOrdinaryComposeC87MembershipV2(ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, activation, rotation []byte, predecessor *[32]byte) ([]byte, error) {
	if predecessor != nil && *predecessor == ([32]byte{}) {
		return nil, fmt.Errorf("ordinary C87 projection predecessor is zero")
	}
	return projectComposeMembershipV2(ctx, db, roles, activation, rotation, predecessor, nil, false, true, false, false, false, false, false)
}
func ReadOrdinaryComposeC87SnapshotInTransaction(ctx context.Context, tx pgx.Tx) (OrdinaryComposeAppACLSnapshot, error) {
	if ctx == nil || tx == nil {
		return OrdinaryComposeAppACLSnapshot{}, fmt.Errorf("ordinary C87 snapshot transaction unavailable")
	}
	source, err := compileAppACLCurrentSourceContract(ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Fragments())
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
