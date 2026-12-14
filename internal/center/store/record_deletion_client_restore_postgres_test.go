package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// restoreClientDatabaseDump replaces only the caller's quiescent, runner-owned
// database. The pool remains usable by the fixture's existing cleanup callbacks.
func restoreClientDatabaseDump(t *testing.T, ctx context.Context, p recordPlatformPostgresFixture, roundTrip func(*testing.T, context.Context, *os.File) *os.File) uint32 {
	t.Helper()
	config := p.db.Config().Copy()
	run, owner := os.Getenv("HOUFENG_RECORDS_RUN_ID"), os.Getenv("HOUFENG_RECORD_PLATFORM_EPHEMERAL_OWNER")
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" || os.Getenv("HOUFENG_RECORD_PLATFORM_V2_LOCKS") != "" ||
		!regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`).MatchString(run) ||
		!regexp.MustCompile(`^houfeng-record-platform\.[A-Za-z0-9]+$`).MatchString(owner) ||
		!regexp.MustCompile(`^houfeng_delivery_[0-9]+_[0-9]+$`).MatchString(p.databaseName) ||
		config.ConnConfig.Host != "127.0.0.1" || config.ConnConfig.Port == 0 || config.ConnConfig.User != "postgres" ||
		config.ConnConfig.Database != p.databaseName || p.bootstrapOwner != "postgres" {
		t.Fatal("logical restore requires the ordinary owned PostgreSQL fixture")
	}
	base, err := pgxpool.ParseConfig(os.Getenv("HOUFENG_DATABASE_URL"))
	if err != nil || base.ConnConfig.Host != config.ConnConfig.Host || base.ConnConfig.Port != config.ConnConfig.Port ||
		base.ConnConfig.User != config.ConnConfig.User || base.ConnConfig.Password != config.ConnConfig.Password || base.ConnConfig.Database != "postgres" {
		t.Fatal("logical restore fixture endpoint does not match runner APP")
	}
	port := strconv.Itoa(int(config.ConnConfig.Port))
	out, err := exec.CommandContext(ctx, "docker", "ps", "--no-trunc", "--filter", "label=com.houfeng.records.runner=record-platform", "--filter", "label=com.houfeng.records.run="+run, "--filter", "label=com.houfeng.records.owner="+owner, "--format", "{{.ID}}").Output()
	if err != nil {
		t.Fatal("cannot enumerate owned PostgreSQL containers")
	}
	ids := strings.Fields(string(out))
	if len(ids) != 4 {
		t.Fatal("ordinary runner must have four owned containers")
	}
	var containerID string
	for _, id := range ids {
		if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(id) {
			t.Fatal("invalid runner container ID")
		}
		format := `{{json .Id}}|{{json .Config.Labels}}|{{json .HostConfig.NetworkMode}}|{{json .Config.Cmd}}`
		data, err := exec.CommandContext(ctx, "docker", "container", "inspect", "--format", format, id).Output()
		if err != nil {
			t.Fatal("cannot inspect owned PostgreSQL container")
		}
		parts := strings.Split(strings.TrimSpace(string(data)), "|")
		var actual, network string
		var labels map[string]string
		var args []string
		if len(parts) != 4 || json.Unmarshal([]byte(parts[0]), &actual) != nil || json.Unmarshal([]byte(parts[1]), &labels) != nil || json.Unmarshal([]byte(parts[2]), &network) != nil || json.Unmarshal([]byte(parts[3]), &args) != nil ||
			actual != id || network != "host" || labels["com.houfeng.records.runner"] != "record-platform" || labels["com.houfeng.records.run"] != run || labels["com.houfeng.records.owner"] != owner {
			t.Fatal("runner PostgreSQL container identity mismatch")
		}
		hasPort, hasLoopback := false, false
		for _, arg := range args {
			hasPort = hasPort || arg == "port="+port
			hasLoopback = hasLoopback || arg == "listen_addresses=127.0.0.1"
		}
		if hasPort && hasLoopback {
			if containerID != "" {
				t.Fatal("multiple runner containers match APP port")
			}
			containerID = id
		}
	}
	if containerID == "" {
		t.Fatal("runner APP container not found")
	}

	adminConfig := config.ConnConfig.Copy()
	adminConfig.Database = "postgres"
	admin, err := pgx.ConnectConfig(ctx, adminConfig)
	if err != nil {
		t.Fatal("cannot connect to runner APP administration database")
	}
	defer admin.Close(context.Background())
	var system, dbName, dbUser, dbOwner string
	var oldOID uint32
	var projectOK bool
	if err := p.db.QueryRow(ctx, `select (pg_catalog.pg_control_system()).system_identifier::text, current_database(), current_user,
		(select oid from pg_catalog.pg_database where datname=current_database()),
		(select pg_catalog.pg_get_userbyid(datdba) from pg_catalog.pg_database where datname=current_database()),
		exists(select 1 from public.deployment_contract_state where project_id='default')`).Scan(&system, &dbName, &dbUser, &oldOID, &dbOwner, &projectOK); err != nil || dbName != p.databaseName || dbUser != p.bootstrapOwner || dbOwner != p.migrator || !projectOK {
		t.Fatal("logical restore source identity or project mismatch")
	}
	control, err := exec.CommandContext(ctx, "docker", "exec", "--user", "postgres", containerID, "psql", "-p", port, "-U", "postgres", "-d", "postgres", "-Atqc", `select system_identifier::text from pg_catalog.pg_control_system()`).Output()
	if err != nil || strings.TrimSpace(string(control)) != system || !regexp.MustCompile(`^[0-9]+$`).MatchString(system) {
		t.Fatal("logical restore APP PostgreSQL system identifier mismatch")
	}
	var active, prepared, purging bool
	if err := admin.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_stat_activity where datname=$1 and xact_start is not null), exists(select 1 from pg_catalog.pg_prepared_xacts where database=$1)`, p.databaseName).Scan(&active, &prepared); err != nil || active || prepared {
		t.Fatal("logical restore source has active or prepared transactions")
	}
	if err := p.db.QueryRow(ctx, `select exists(select 1 from public.record_purge_operations where deletion_contract_version=2 and operation_state='online_purging')`).Scan(&purging); err != nil || purging {
		t.Fatal("logical restore source has an online purge or cannot be classified")
	}
	archive, err := os.OpenFile(filepath.Join(t.TempDir(), "source.dump"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal("cannot create private logical dump")
	}
	defer archive.Close()
	dump := exec.CommandContext(ctx, "docker", "exec", "--user", "postgres", containerID, "pg_dump", "-p", port, "-U", "postgres", "--format=custom", "--dbname", p.databaseName)
	dump.Stdout = archive
	if err := dump.Run(); err != nil {
		t.Fatal("logical PostgreSQL dump failed")
	}
	if _, err := archive.Seek(0, 0); err != nil {
		t.Fatal("cannot rewind logical dump")
	}
	if roundTrip != nil {
		restored := roundTrip(t, ctx, archive)
		if err := archive.Close(); err != nil {
			restored.Close()
			t.Fatal("cannot close source logical dump")
		}
		archive = restored
		defer archive.Close()
	}
	if err := admin.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_stat_activity where datname=$1 and xact_start is not null), exists(select 1 from pg_catalog.pg_prepared_xacts where database=$1)`, p.databaseName).Scan(&active, &prepared); err != nil || active || prepared {
		t.Fatal("logical restore source has concurrent or prepared transactions after dump")
	}

	var suffix [12]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal("cannot allocate restore source name")
	}
	oldName := "houfeng_restore_" + hex.EncodeToString(suffix[:])
	oldQuoted, originalQuoted := pgx.Identifier{oldName}.Sanitize(), pgx.Identifier{p.databaseName}.Sanitize()
	isolated, renamed := false, false
	// Registered after the fixture role cleanups, so its source is removed first.
	t.Cleanup(func() {
		if !isolated {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conn, err := pgx.ConnectConfig(cleanupCtx, adminConfig.Copy())
		if err != nil {
			t.Error("cannot connect to clean up isolated logical restore source")
			return
		}
		defer conn.Close(cleanupCtx)
		name := p.databaseName
		if renamed {
			name = oldName
		}
		var oid uint32
		var actualOwner string
		if err := conn.QueryRow(cleanupCtx, `select oid, pg_catalog.pg_get_userbyid(datdba) from pg_catalog.pg_database where datname=$1`, name).Scan(&oid, &actualOwner); err != nil || oid != oldOID || actualOwner != p.migrator {
			t.Error("refusing cleanup: isolated source identity changed")
			return
		}
		if !renamed {
			if _, err := conn.Exec(cleanupCtx, `alter database `+originalQuoted+` allow_connections true`); err != nil {
				t.Error("cannot reopen logical restore source")
			}
			return
		}
		var exists bool
		if err := conn.QueryRow(cleanupCtx, `select exists(select 1 from pg_catalog.pg_database where datname=$1)`, p.databaseName).Scan(&exists); err != nil {
			t.Error("cannot inspect logical restore target during cleanup")
			return
		}
		if !exists {
			if _, err := conn.Exec(cleanupCtx, `alter database `+oldQuoted+` rename to `+originalQuoted); err != nil {
				t.Error("cannot restore source name during cleanup")
				return
			}
			if _, err := conn.Exec(cleanupCtx, `alter database `+originalQuoted+` allow_connections true`); err != nil {
				t.Error("cannot reopen restored source during cleanup")
			}
			return
		}
		if _, err := conn.Exec(cleanupCtx, `drop database `+oldQuoted); err != nil {
			t.Error("cannot drop isolated logical restore source")
		}
	})
	if _, err := admin.Exec(ctx, `alter database `+originalQuoted+` allow_connections false`); err != nil {
		t.Fatal("cannot isolate logical restore source")
	}
	isolated = true
	p.db.Reset()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		var sessions int
		if err := admin.QueryRow(ctx, `select count(*) from pg_catalog.pg_stat_activity where datname=$1`, p.databaseName).Scan(&sessions); err != nil {
			t.Fatal("cannot inspect source sessions")
		}
		if sessions == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("context expired waiting for source sessions")
		case <-deadline.C:
			t.Fatal("source sessions did not drain after pool reset")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err := admin.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_prepared_xacts where database=$1)`, p.databaseName).Scan(&prepared); err != nil || prepared {
		t.Fatal("logical restore source acquired a prepared transaction")
	}
	if _, err := admin.Exec(ctx, `alter database `+originalQuoted+` rename to `+oldQuoted); err != nil {
		t.Fatal("cannot rename isolated logical restore source")
	}
	renamed = true
	restore := exec.CommandContext(ctx, "docker", "exec", "-i", "--user", "postgres", containerID, "pg_restore", "-p", port, "-U", "postgres", "--dbname", "postgres", "--create", "--exit-on-error")
	restore.Stdin = archive
	if err := restore.Run(); err != nil {
		t.Fatal("logical PostgreSQL restore failed")
	}
	var newOID uint32
	if err := p.db.QueryRow(ctx, `select current_database(), (select oid from pg_catalog.pg_database where datname=current_database()), (select pg_catalog.pg_get_userbyid(datdba) from pg_catalog.pg_database where datname=current_database())`).Scan(&dbName, &newOID, &dbOwner); err != nil || dbName != p.databaseName || newOID == oldOID || dbOwner != p.migrator {
		t.Fatal("restored PostgreSQL database identity mismatch")
	}
	var sourceOID uint32
	var sourceOwner string
	var sourceConnectable bool
	if err := admin.QueryRow(ctx, `select oid, pg_catalog.pg_get_userbyid(datdba), datallowconn from pg_catalog.pg_database where datname=$1`, oldName).Scan(&sourceOID, &sourceOwner, &sourceConnectable); err != nil || sourceOID != oldOID || sourceOwner != p.migrator || sourceConnectable {
		t.Fatal("isolated logical restore source identity mismatch")
	}
	if _, err := admin.Exec(ctx, `drop database `+oldQuoted); err != nil {
		t.Fatal("cannot drop isolated logical restore source")
	}
	isolated = false
	return newOID
}
