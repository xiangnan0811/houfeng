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
	"github.com/jackc/pgx/v5/pgxpool"
	"houfeng/internal/center/platformmigrate"
)

func TestPostgresIntegrationOrdinaryComposeC92Genesis(t *testing.T) {
	ctx := context.Background()
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	roles := c92Roles(fixture)
	manifest, err := ConvergeOrdinaryComposeC92(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	_, activation, rotation, _ := composeMembershipFixture(t)
	receipt, err := ProjectOrdinaryComposeC92MembershipV2(ctx, db, roles, activation, rotation, nil)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := ProjectOrdinaryComposeC92MembershipV2(ctx, db, roles, activation, rotation, nil)
	if err != nil || !bytes.Equal(receipt, replayed) {
		t.Fatalf("genesis projection replay: %v", err)
	}
	for _, role := range []string{roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker} {
		var granted bool
		if err := db.QueryRow(ctx, `select pg_catalog.has_table_privilege($1,'record_platform_internal.compose_membership_c92_binding','SELECT') or pg_catalog.has_function_privilege($1,'record_platform_internal.bind_compose_membership_c92(bytea,bytea,bytea)','EXECUTE')`, role).Scan(&granted); err != nil || granted {
			t.Fatalf("C92 binding access for %s: %t, %v", role, granted, err)
		}
	}
	runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
	worker := fixture.openRolePool(t, ctx, roles.DeletionWorker)
	if err := AdmitOrdinaryComposeC92Runtime(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC92DeletionWorker(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC91Runtime(ctx, runtime); err == nil {
		t.Fatal("C91 admitted C92")
	}
	assertC92Columns(t, ctx, db)
	for _, tc := range []struct {
		role, privilege string
		want            bool
	}{
		{roles.CenterRuntime, "SELECT", true}, {roles.CenterRuntime, "INSERT", true},
		{roles.CenterRuntime, "DELETE", true}, {roles.CenterRuntime, "UPDATE", false},
		{roles.PlatformAdmin, "SELECT", false}, {roles.DeletionWorker, "SELECT", false},
	} {
		var got bool
		if err := db.QueryRow(ctx, `select pg_catalog.has_table_privilege($1,'public.host_samples',$2)`, tc.role, tc.privilege).Scan(&got); err != nil || got != tc.want {
			t.Fatalf("%s %s: %t, %v", tc.role, tc.privilege, got, err)
		}
	}
	for _, q := range []string{
		`alter table public.host_samples alter column disk_await_ms set default 0`,
		`alter table public.host_samples alter column disk_queue_depth set not null`,
		`alter table public.host_samples alter column io_psi_some_pct type numeric`,
		`alter table public.host_samples drop column io_psi_full_pct`,
	} {
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
		if err := verifyOrdinaryComposeC92Catalog(ctx, tx, roles.Migrator); err == nil {
			t.Fatalf("accepted catalog drift: %s", q)
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
	again, err := ConvergeOrdinaryComposeC92(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil || again.ManifestDigest != manifest.ManifestDigest {
		t.Fatalf("genesis replay: %v", err)
	}
}

func TestPostgresIntegrationOrdinaryComposeC92ColdUpgrade(t *testing.T) {
	for _, start := range []string{"C84", "C85", "C87", "C88", "C89", "C90", "C91", "C90-C91", "custom-C91"} {
		t.Run(start, func(t *testing.T) {
			ctx := context.Background()
			var fixture exactAppACLCurrentSuccessorPostgresFixture
			if start == "custom-C91" {
				fixture = newExactAppACLCurrentSuccessorPostgresFixtureWithNames(t, ctx, "c92_custom_db", "c92_custom_runtime", "c92_custom_admin", "c92_custom_migrator", "c92_custom_worker")
			} else {
				fixture = newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
			}
			db := fixture.openRolePool(t, ctx, fixture.migratorRole)
			roles := c92Roles(fixture)
			activationValue, activation, rotation, _ := composeMembershipFixture(t)
			var predecessor AppACLManifestPersistedV1
			var receipt []byte
			var err error
			switch start {
			case "C84":
				predecessor, err = ConvergeAppACLCurrent(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker)
				if err == nil {
					receipt, err = ProjectComposeMembershipV2(ctx, db, roles, activation, rotation)
				}
			case "C85":
				predecessor, err = ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C87":
				predecessor, err = ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C88":
				predecessor, err = ConvergeOrdinaryComposeC88(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC88MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C89":
				predecessor, err = ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C90", "C90-C91":
				predecessor, err = ConvergeOrdinaryComposeC90(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC90MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C91", "custom-C91":
				predecessor, err = ConvergeOrdinaryComposeC91(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil && start == "C91" {
					assertC91CatalogCapture(t, ctx, db, fixture)
				}
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC91MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			}
			if err != nil {
				t.Fatalf("predecessor: %v", err)
			}
			center, processor := birthLaunchFixturePair(activationValue.DeploymentID, activationValue.ActivationBundleDigest, nil)
			revision := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), 0)
			birthLaunchOpen(t, ctx, db, revision)
			if _, err := ConvergeOrdinaryComposeC92(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest); err == nil {
				t.Fatal("accepted open predecessor")
			}
			birthLaunchClose(t, ctx, db, revision)
			if start == "C90-C91" {
				c90 := predecessor.ManifestDigest
				predecessor, err = ConvergeOrdinaryComposeC91(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, c90)
				if err != nil {
					t.Fatalf("C90 to C91: %v", err)
				}
				receipt, err = ProjectOrdinaryComposeC91MembershipV2(ctx, db, roles, activation, rotation, &c90)
				if err != nil {
					t.Fatalf("C91 projection: %v", err)
				}
				// A completed C91 deployment publishes its own launch before the
				// next controller closes it. The stale C90 launch cannot authorize C92.
				if _, err := ConvergeOrdinaryComposeC92(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest); err == nil {
					t.Fatal("accepted stale C90 launch for C91 predecessor")
				}
				revision = birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), revision)
				birthLaunchOpen(t, ctx, db, revision)
				birthLaunchClose(t, ctx, db, revision)
			}
			wrong := predecessor.ManifestDigest
			wrong[0] ^= 1
			if _, err := ConvergeOrdinaryComposeC92(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, wrong); err == nil {
				t.Fatal("accepted wrong predecessor")
			}
			if start == "C91" {
				runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
				if err := AdmitOrdinaryComposeC92Runtime(ctx, runtime); err == nil {
					t.Fatal("C92 admitted C91 predecessor")
				}
				c92RollbackCases(t, ctx, db, fixture, roles, predecessor)
				var checksum string
				if err := db.QueryRow(ctx, `select checksum from public.schema_migrations where name=$1`, ordinaryComposeC91Migration).Scan(&checksum); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(ctx, `update public.schema_migrations set checksum=repeat('0',64) where name=$1`, ordinaryComposeC91Migration); err != nil {
					t.Fatal(err)
				}
				if _, err := ConvergeOrdinaryComposeC92(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest); err == nil {
					t.Fatal("accepted drifted predecessor ledger")
				}
				if _, err := db.Exec(ctx, `update public.schema_migrations set checksum=$1 where name=$2`, checksum, ordinaryComposeC91Migration); err != nil {
					t.Fatal(err)
				}
			}
			seedAppACLCurrentP68LegacyCPURows(t, ctx, db)
			if start == "C91" || start == "custom-C91" || start == "C90-C91" {
				if _, err := db.Exec(ctx, `insert into public.telemetry_windows values ('mi_p68_legacy','host','2024-08-11T01:00:00Z',300,'{"legacy":1}')`); err != nil {
					t.Fatal(err)
				}
			}
			beforeLedger := c92Ledger(t, ctx, db)
			beforeCount := len(beforeLedger)
			var beforeManifests int
			if err := db.QueryRow(ctx, `select count(*) from public.app_acl_manifest_revisions`).Scan(&beforeManifests); err != nil {
				t.Fatal(err)
			}
			read, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := ReadOrdinaryComposeC92SnapshotInTransaction(ctx, read)
			if err != nil || snapshot.LegacyC84 != (start == "C84") || snapshot.LegacyC85 != (start == "C85") || snapshot.LegacyC87 != (start == "C87") || snapshot.LegacyC88 != (start == "C88") || snapshot.LegacyC89 != (start == "C89") || snapshot.LegacyC90 != (start == "C90") || snapshot.LegacyC91 != (start == "C91" || start == "custom-C91" || start == "C90-C91") {
				t.Fatalf("snapshot: %+v %v", snapshot, err)
			}
			if err := read.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			current, err := ConvergeOrdinaryComposeC92(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || current.PreviousManifestDigest != predecessor.ManifestDigest {
				t.Fatalf("upgrade: %v", err)
			}
			if _, err := ProjectOrdinaryComposeC92MembershipV2(ctx, db, roles, activation, rotation, &wrong); err == nil {
				t.Fatal("accepted wrong projection pin")
			}
			got, err := ProjectOrdinaryComposeC92MembershipV2(ctx, db, roles, activation, rotation, &predecessor.ManifestDigest)
			if err != nil || !bytes.Equal(got, receipt) {
				t.Fatalf("projection: %v", err)
			}
			got, err = ProjectOrdinaryComposeC92MembershipV2(ctx, db, roles, activation, rotation, &predecessor.ManifestDigest)
			if err != nil || !bytes.Equal(got, receipt) {
				t.Fatalf("projection replay: %v", err)
			}
			runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
			if err := AdmitOrdinaryComposeC92Runtime(ctx, runtime); err != nil {
				t.Fatal(err)
			}
			if err := AdmitOrdinaryComposeC91Runtime(ctx, runtime); err == nil {
				t.Fatal("C91 admitted C92 successor")
			}
			assertC92Columns(t, ctx, db)
			var allNull bool
			if err := db.QueryRow(ctx, `select disk_await_ms is null and disk_queue_depth is null and io_psi_some_pct is null and io_psi_full_pct is null from public.host_samples where sync_batch_id='p68-legacy-host'`).Scan(&allNull); err != nil || !allNull {
				t.Fatalf("old sample nulls: %v", err)
			}
			if start == "C91" || start == "custom-C91" || start == "C90-C91" {
				var preserved bool
				if err := db.QueryRow(ctx, `select payload = '{"legacy":1}'::jsonb from public.telemetry_windows where monitoring_instance_id='mi_p68_legacy'`).Scan(&preserved); err != nil || !preserved {
					t.Fatalf("old window: %v", err)
				}
			}
			if _, err := runtime.Exec(ctx, `insert into public.host_samples (monitoring_instance_id, observed_at, received_at, agent_version, fingerprint, cpu_usage_pct, load_1, load_5, load_15, mem_used_pct, mem_available_bytes, mem_total_bytes, swap_used_pct, disk_used_pct, disk_total_bytes, inode_used_pct, net_in_bytes_per_sec, net_out_bytes_per_sec, network_rates_valid, cpu_iowait_pct, cpu_steal_pct, disk_read_bytes_per_sec, disk_write_bytes_per_sec, disk_busy_pct, uptime_seconds, sync_batch_id, disk_await_ms, disk_queue_depth, io_psi_some_pct, io_psi_full_pct) values ('mi_p68_legacy',now(),now(),'v1','fp',0,0,0,0,0,0,0,0,0,0,0,0,0,true,0,0,0,0,0,0,'c92-mixed',0,1.25,null,100)`); err != nil {
				t.Fatal(err)
			}
			var mixed bool
			if err := db.QueryRow(ctx, `select disk_await_ms=0 and disk_queue_depth=1.25 and io_psi_some_pct is null and io_psi_full_pct=100 from public.host_samples where sync_batch_id='c92-mixed'`).Scan(&mixed); err != nil || !mixed {
				t.Fatalf("mixed sample: %v", err)
			}
			var afterCount int
			if err := db.QueryRow(ctx, `select count(*) from public.schema_migrations`).Scan(&afterCount); err != nil {
				t.Fatal(err)
			}
			added := map[string]int{"C84": 7, "C85": 6, "C87": 5, "C88": 4, "C89": 3, "C90": 2, "C91": 1, "custom-C91": 1, "C90-C91": 1}[start]
			if afterCount != beforeCount+added {
				t.Fatalf("ledger grew by %d, want %d", afterCount-beforeCount, added)
			}
			afterLedger := c92Ledger(t, ctx, db)
			for name, checksum := range beforeLedger {
				if afterLedger[name] != checksum {
					t.Fatalf("changed predecessor ledger entry %s", name)
				}
			}
			source, err := compileAppACLCurrentSourceContract(ordinaryComposeC92MigrationFS{}, ordinaryComposeC92Fragments())
			if err != nil {
				t.Fatal(err)
			}
			if len(afterLedger) != len(source.sources.names) {
				t.Fatal("upgraded ledger has unexpected length")
			}
			for _, name := range source.sources.names {
				if _, ok := afterLedger[name]; !ok {
					t.Fatalf("upgraded ledger missing %s", name)
				}
			}
			for name := range afterLedger {
				if len(name) >= 4 && name[:4] == "0086" {
					t.Fatalf("unexpected migration %s", name)
				}
			}
			var afterManifests int
			if err := db.QueryRow(ctx, `select count(*) from public.app_acl_manifest_revisions`).Scan(&afterManifests); err != nil || afterManifests != beforeManifests+1 {
				t.Fatalf("manifest count: %d -> %d: %v", beforeManifests, afterManifests, err)
			}
			again, err := ConvergeOrdinaryComposeC92(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || again.ManifestDigest != current.ManifestDigest {
				t.Fatalf("upgrade replay: %v", err)
			}
			if got := c92Ledger(t, ctx, db); !reflect.DeepEqual(got, afterLedger) {
				t.Fatal("replay changed migration ledger")
			}
			if err := db.QueryRow(ctx, `select count(*) from public.app_acl_manifest_revisions`).Scan(&afterManifests); err != nil || afterManifests != beforeManifests+1 {
				t.Fatalf("replay changed manifest count: %d, %v", afterManifests, err)
			}
		})
	}
}

func c92Ledger(t *testing.T, ctx context.Context, db *pgxpool.Pool) map[string]string {
	t.Helper()
	rows, err := db.Query(ctx, `select name, checksum from public.schema_migrations`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	entries := make(map[string]string)
	for rows.Next() {
		var name, checksum string
		if err := rows.Scan(&name, &checksum); err != nil {
			t.Fatal(err)
		}
		entries[name] = checksum
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return entries
}

func c92Roles(f exactAppACLCurrentSuccessorPostgresFixture) platformmigrate.AppRoleSetV2 {
	return platformmigrate.AppRoleSetV2{CenterRuntime: f.runtimeRole, PlatformAdmin: f.adminRole, DeletionWorker: f.deletionWorkerRole, Migrator: f.migratorRole}
}

func assertC92Columns(t *testing.T, ctx context.Context, db *pgxpool.Pool) {
	t.Helper()
	var count int
	if err := db.QueryRow(ctx, `select count(*) from pg_catalog.pg_attribute a where a.attrelid='public.host_samples'::regclass and a.attname = any(array['disk_await_ms','disk_queue_depth','io_psi_some_pct','io_psi_full_pct']) and a.atttypid='double precision'::regtype and not a.attnotnull and not a.atthasdef and a.attgenerated='' and a.attidentity='' and not a.attisdropped`).Scan(&count); err != nil || count != 4 {
		t.Fatalf("C92 column definitions: %d, %v", count, err)
	}
}

func assertC91CatalogCapture(t *testing.T, ctx context.Context, db *pgxpool.Pool, fixture exactAppACLCurrentSuccessorPostgresFixture) {
	t.Helper()
	_, _, input := appACLCurrentPostgresContract(t, fixture.asConvergenceFixture(), ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Fragments())
	actual := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input)
	file, err := os.Open("testdata/app_acl_current_c91_catalog.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	captured, err := io.ReadAll(compressed)
	if err != nil || len(captured) != 502866 || fmt.Sprintf("%x", sha256.Sum256(captured)) != "5fec8d77163b804eb73538049d859e94c23dec59e9490e4eff14473bc54c04d8" {
		t.Fatalf("independent C91 catalog fixture differs: %v", err)
	}
	var oracle AppACLEffectiveCatalogSnapshotR1
	if err := json.Unmarshal(captured, &oracle); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual.Catalog, oracle) {
		t.Fatal("C91 catalog differs from independent PostgreSQL capture")
	}
}

func c92RollbackCases(t *testing.T, ctx context.Context, db *pgxpool.Pool, fixture exactAppACLCurrentSuccessorPostgresFixture, roles platformmigrate.AppRoleSetV2, predecessor AppACLManifestPersistedV1) {
	t.Helper()
	_, _, input := appACLCurrentPostgresContract(t, fixture.asConvergenceFixture(), ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Fragments())
	before := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input)
	for _, cut := range []string{"ddl", "dcl", "manifest"} {
		fault := errors.New("after " + cut)
		deps := defaultAppACLCurrentConvergenceDependencies()
		deps.ordinaryC92 = true
		deps.ordinaryPredecessor = &predecessor.ManifestDigest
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
		_, err := convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, ordinaryComposeC92MigrationFS{}, ordinaryComposeC92Fragments(), deps)
		if !errors.Is(err, fault) {
			t.Fatalf("%s failure: %v", cut, err)
		}
		if actual := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input); !reflect.DeepEqual(actual, before) {
			t.Fatalf("%s changed predecessor", cut)
		}
		var absent bool
		if err := db.QueryRow(ctx, `select not exists (select 1 from pg_catalog.pg_attribute where attrelid='public.host_samples'::regclass and attname in ('disk_await_ms','disk_queue_depth','io_psi_some_pct','io_psi_full_pct') and not attisdropped)`).Scan(&absent); err != nil || !absent {
			t.Fatalf("%s left C92 columns: %v", cut, err)
		}
	}
}
