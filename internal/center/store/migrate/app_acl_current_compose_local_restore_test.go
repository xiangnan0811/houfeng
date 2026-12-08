package migrate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"

	"houfeng/db/migrations"
)

func TestAppACLCurrentC82IndependentPredecessor(t *testing.T) {
	for _, item := range []struct {
		name   string
		body   []byte
		length int
		hash   string
	}{
		{"migrations", appACLCurrentC82MigrationGolden, 6035, "9d7102f4e01e2c33652e54002af6ca38fc67658ffb2d3ee68eee59e2107e58e7"},
		{"privileges", appACLCurrentC82PrivilegeGolden, 58304, "cd52d9a60503b5bb6a200af4e7a0365a8fe3f9a891ec4763169a5ced263cc0b1"},
	} {
		if len(item.body) != item.length || fmt.Sprintf("%x", sha256.Sum256(item.body)) != item.hash {
			t.Fatalf("C82 %s evidence changed", item.name)
		}
	}
	source, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	transitions, err := compileAppACLCurrentTransitions(source, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	p82 := transitions[19]
	if p82.profile != appACLCurrentProfileP82 || !bytes.Equal(p82.predecessor.sources.canonicalSet, appACLCurrentC82MigrationGolden) || !bytes.Equal(p82.predecessorPrivilegeBody, appACLCurrentC82PrivilegeGolden) || !reflect.DeepEqual(p82.successor.names, []string{composeLocalRestoreMigration, composeSourceMembershipMigration}) {
		t.Fatal("P82 does not match captured C82 and exact successor")
	}
	body, err := appACLCurrentTransitionPrivilegeBody(source)
	if err != nil || !bytes.Equal(body, appACLCurrentC82PrivilegeGolden) {
		t.Fatalf("C83/C84 changed application privileges: %v", err)
	}
}

func TestPostgresIntegrationAppACLCurrentC82ToC83(t *testing.T) {
	ctx := context.Background()
	profile := appACLCurrentReleasedPostgresProfile(t, agentOnlineUpgradeMigration)
	c83 := appACLCurrentReleasedPostgresProfile(t, composeLocalRestoreMigration)
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	previous, _, input := seedAppACLCurrentReleasedGenesis(t, ctx, fixture, db, profile)
	before := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input)
	file, err := os.Open("testdata/app_acl_current_c82_catalog.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	captured, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(captured) != 466960 || fmt.Sprintf("%x", sha256.Sum256(captured)) != "868c7faa5b3f4c1f63c7511d495d3624e99c0373f1e9c782a8eee3312716084d" {
		t.Fatal("independent C82 catalog evidence changed")
	}
	var catalog AppACLEffectiveCatalogSnapshotR1
	if err := json.Unmarshal(captured, &catalog); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Catalog, catalog) {
		t.Fatal("C82 catalog differs from independently captured PostgreSQL facts")
	}
	runtime := fixture.openRolePool(t, ctx, fixture.runtimeRole)
	worker := fixture.openRolePool(t, ctx, fixture.deletionWorkerRole)
	if err := admitHistoricalC83(ctx, runtime, c83, AppACLSubjectCenterRuntime); !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
		t.Fatalf("C82 runtime admission: %v", err)
	}
	for _, cut := range []string{"ddl", "dcl", "manifest"} {
		fault := errors.New("C83 " + cut)
		deps := defaultAppACLCurrentConvergenceDependencies()
		deps.transitionDefinitions = historicalC83Transitions()
		switch cut {
		case "ddl":
			apply := deps.applyPending
			deps.applyPending = func(ctx context.Context, tx pgx.Tx, sources migrationSourceSnapshot, applied []MigrationChecksumEntry) error {
				if err := apply(ctx, tx, sources, applied); err != nil {
					return err
				}
				return fault
			}
		case "dcl":
			apply := deps.applyDCL
			deps.applyDCL = func(ctx context.Context, tx pgx.Tx, contract appACLEffectiveCatalogContract) error {
				if err := apply(ctx, tx, contract); err != nil {
					return err
				}
				return fault
			}
		case "manifest":
			insert := deps.insertSuccessor
			deps.insertSuccessor = func(ctx context.Context, tx pgx.Tx, previous AppACLManifestPersistedV1, migrationsBody, privilegesBody []byte) (AppACLManifestPersistedV1, error) {
				manifest, err := insert(ctx, tx, previous, migrationsBody, privilegesBody)
				if err != nil {
					return manifest, err
				}
				return manifest, fault
			}
		}
		_, err := convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, c83.fs, c83.fragments, deps)
		if !errors.Is(err, fault) {
			t.Fatalf("%s failure = %v", cut, err)
		}
		if actual := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input); !reflect.DeepEqual(actual, before) {
			t.Fatalf("%s failure changed C82", cut)
		}
	}
	next, err := convergeHistoricalC83(ctx, db, fixture, c83)
	if err != nil {
		t.Fatal(err)
	}
	if next.PreviousManifestDigest != previous.ManifestDigest || next.ManifestRevision != previous.ManifestRevision+1 {
		t.Fatal("C83 did not preserve predecessor history")
	}
	if err := admitHistoricalC83(ctx, runtime, c83, AppACLSubjectCenterRuntime); err != nil {
		t.Fatal(err)
	}
	if err := admitHistoricalC83(ctx, worker, c83, AppACLSubjectRecordDeletionWorker); err != nil {
		t.Fatal(err)
	}
	_, _, currentInput := appACLCurrentReleasedFixtureContract(t, fixture, c83)
	after := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, currentInput)
	assertAppACLCurrentLedgerSuffix(t, before.Ledger, after.Ledger, composeLocalRestoreMigration)
	again, err := convergeHistoricalC83(ctx, db, fixture, c83)
	if err != nil || again.ManifestDigest != next.ManifestDigest || !reflect.DeepEqual(after, readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, currentInput)) {
		t.Fatalf("C83 repeat changed durable state: %v", err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `create or replace function record_platform_internal.local_blob_restore_matches(uuid,uuid,text) returns boolean language sql stable security definer set search_path=pg_catalog as 'select false'`); err != nil {
		t.Fatal(err)
	}
	if err := verifyComposeLocalRestoreCatalog(ctx, tx, fixture.migratorRole); err == nil {
		t.Fatal("catalog accepted changed restore matching logic")
	}
	_ = tx.Rollback(ctx)
	if _, err := db.Exec(ctx, `alter table public.local_blob_restore_provenance disable trigger local_blob_restore_provenance_immutable`); err != nil {
		t.Fatal(err)
	}
	if err := admitHistoricalC83(ctx, runtime, c83, AppACLSubjectCenterRuntime); err == nil {
		t.Fatal("runtime admission accepted disabled provenance trigger")
	}
}

func TestPostgresIntegrationAppACLCurrentC82ToC83CustomBindings(t *testing.T) {
	ctx := context.Background()
	profile := appACLCurrentReleasedPostgresProfile(t, agentOnlineUpgradeMigration)
	c83 := appACLCurrentReleasedPostgresProfile(t, composeLocalRestoreMigration)
	fixture := newExactAppACLCurrentSuccessorPostgresFixtureWithNames(t, ctx, "c83_custom_db", "c83_custom_runtime", "c83_custom_admin", "c83_custom_migrator", "c83_custom_worker")
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	previous, _, _ := seedAppACLCurrentReleasedGenesis(t, ctx, fixture, db, profile)
	next, err := convergeHistoricalC83(ctx, db, fixture, c83)
	if err != nil || next.PreviousManifestDigest != previous.ManifestDigest {
		t.Fatalf("custom C83 convergence: %v", err)
	}
	if err := admitHistoricalC83(ctx, fixture.openRolePool(t, ctx, fixture.runtimeRole), c83, AppACLSubjectCenterRuntime); err != nil {
		t.Fatal(err)
	}
	if err := admitHistoricalC83(ctx, fixture.openRolePool(t, ctx, fixture.deletionWorkerRole), c83, AppACLSubjectRecordDeletionWorker); err != nil {
		t.Fatal(err)
	}
}
