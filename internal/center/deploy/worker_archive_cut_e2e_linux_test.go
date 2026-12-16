//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

type workerArchiveLogs struct {
	lines chan string
}

// The network-isolated nested daemon sends container logs over loopback UDP.
// Keep only complete classifier messages; all other container output is discarded.
func workerArchiveListen(t *testing.T) *workerArchiveLogs {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 15146})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if got := strings.TrimSpace(string(coldCommand(t, context.Background(), "/usr/bin/docker", "info", "--format", "{{.LoggingDriver}}"))); got != "syslog" {
		t.Fatal("nested daemon is not configured for fixture syslog")
	}
	logs := &workerArchiveLogs{lines: make(chan string, 32)}
	pattern := regexp.MustCompile(`^<\d+>[^\r\n]* hf-[0-9a-f]{12}(\[[0-9]+\])?: [^\r\n]* ERROR record platform admin command failed error="(restore has unsupported responsibilities: writes=[0-9]+ publications=[0-9]+ deletions=[0-9]+)"$`)
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, _, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			match := pattern.FindStringSubmatch(strings.TrimSuffix(string(buf[:n]), "\n"))
			if len(match) == 3 {
				select {
				case logs.lines <- match[2]:
				default:
				}
			}
		}
	}()
	return logs
}

func (l *workerArchiveLogs) drain() {
	for {
		select {
		case <-l.lines:
		default:
			return
		}
	}
}

const workerArchiveMarker = "houfeng_fixture_archive_cut_rollback"

type workerArchiveCut struct {
	f                                                        *ordinaryColdFixture
	logs                                                     *workerArchiveLogs
	label                                                    string
	killLock                                                 *pgxpool.Conn
	killInstalled                                            bool
	killExpiry, killSince                                    time.Time
	killLinks, killOwner                                     string
	killLogical, killReserved                                int64
	db, image, parent, attachment                            string
	content                                                  []byte
	key, version, deletion, dispatch, reservation, inventory string
	device, inode                                            uint64
	otherKey, otherVersion                                   string
	otherDevice, otherInode                                  uint64
	otherSize                                                int64
	size, quota, generation, operationGeneration, fence      int64
	totalSize                                                int64
	before, terminal, settlement                             string
	backup, archive, identityPath                            string
	args                                                     []string
	secrets                                                  []string
	classifierPool                                           *pgxpool.Pool
	finishLock                                               *pgxpool.Conn
	finishInstalled                                          bool
}

func newWorkerArchiveCut(t *testing.T, f *ordinaryColdFixture, db, subject, image, id, label string, logs *workerArchiveLogs) *workerArchiveCut {
	t.Helper()
	_, attachment, content := recoveryCreateRecord(t, f, subject, "# Archive survivor\n"+id, "archive-survivor-"+id, true)
	parent := filepath.Join(f.work, label)
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	c := &workerArchiveCut{f: f, db: db, image: image, parent: parent, attachment: attachment, content: content, logs: logs, label: label}
	env, err := os.ReadFile(filepath.Join(f.work, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(env), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok && (strings.Contains(key, "PASSWORD") || strings.Contains(key, "HMAC_KEY")) && value != "" {
			c.secrets = append(c.secrets, value)
		}
	}
	c.secrets = append(c.secrets, string(content), f.password)
	return c
}

func (c *workerArchiveCut) sql(t *testing.T, query string) string {
	t.Helper()
	return strings.TrimSpace(string(recoveryFixtureSQL(t, c.f.ctx, c.db, query)))
}

// Open the classifier connection before installing fixture DDL, so the first
// snapshot sees the same catalog as the real backup.
func (c *workerArchiveCut) openClassifier(t *testing.T) {
	t.Helper()
	env, err := os.ReadFile(filepath.Join(c.f.work, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	password := ""
	for _, line := range strings.Split(string(env), "\n") {
		if value, ok := strings.CutPrefix(line, "POSTGRES_BOOTSTRAP_PASSWORD="); ok {
			password = value
		}
	}
	address := strings.TrimSpace(string(coldCommand(t, c.f.ctx, "/usr/bin/docker", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", c.db)))
	if password == "" || net.ParseIP(address) == nil {
		t.Fatal("fixture database connection unavailable")
	}
	endpoint := &url.URL{Scheme: "postgres", User: url.UserPassword("postgres", password), Host: net.JoinHostPort(address, "5432"), Path: "/houfeng", RawQuery: "sslmode=disable"}
	c.classifierPool, err = pgxpool.New(c.f.ctx, endpoint.String())
	if err != nil {
		t.Fatal("open classifier fixture database")
	}
	pool := c.classifierPool
	t.Cleanup(func() {
		if c.classifierPool == pool {
			c.closeClassifier()
		}
	})
}

func (c *workerArchiveCut) closeClassifier() {
	if c.classifierPool == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if c.finishLock != nil {
		_, _ = c.finishLock.Exec(ctx, `select pg_advisory_unlock(1213154899,987654321)`)
		c.finishLock.Release()
		c.finishLock = nil
	}
	if c.finishInstalled {
		_, _ = c.classifierPool.Exec(ctx, `drop trigger if exists houfeng_fixture_finish_cut on public.record_purge_operations; drop function if exists public.houfeng_fixture_finish_cut()`)
		c.finishInstalled = false
	}
	c.classifierPool.Close()
	c.classifierPool = nil
}

// The finish barrier holds the actual worker's finish transaction open without
// changing its persisted state. Install it only after the refused backup.
func (c *workerArchiveCut) installFinishBarrier(t *testing.T, operation string) {
	t.Helper()
	var err error
	c.finishLock, err = c.classifierPool.Acquire(c.f.ctx)
	if err != nil {
		t.Fatal("acquire classifier fixture connection")
	}
	if _, err = c.finishLock.Exec(c.f.ctx, `select pg_advisory_lock(1213154899,987654321)`); err != nil {
		c.finishLock.Release()
		c.finishLock = nil
		t.Fatal("acquire finish barrier")
	}
	c.finishInstalled = true
	ddl := fmt.Sprintf(`create function public.houfeng_fixture_finish_cut() returns trigger language plpgsql as $fixture$ begin if old.operation_id='%s' and old.operation_state='online_purging' and new.operation_state='online_purged' then perform pg_advisory_xact_lock(1213154899,987654321); end if; return new; end $fixture$; create trigger houfeng_fixture_finish_cut before update on public.record_purge_operations for each row execute function public.houfeng_fixture_finish_cut()`, operation)
	if _, err = c.classifierPool.Exec(c.f.ctx, ddl); err != nil {
		t.Fatal("install finish barrier")
	}
}

func (c *workerArchiveCut) assertClassifier(t *testing.T, operation, phase string) {
	t.Helper()
	tx, err := c.classifierPool.BeginTx(c.f.ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal("begin classifier snapshot")
	}
	defer tx.Rollback(context.Background())
	var n attachments.LocalNamespace
	if err := tx.QueryRow(c.f.ctx, `select namespace_id::text,current_incarnation_id::text from public.local_blob_namespaces`).Scan(&n.NamespaceID, &n.IncarnationID); err != nil {
		t.Fatal("load classifier namespace")
	}
	var valid bool
	switch phase {
	case "post-issue":
		err = tx.QueryRow(c.f.ctx, `select exists(select 1 from public.record_purge_operations where operation_id=$1 and deletion_contract_version=2 and operation_state='online_purging') and not exists(select 1 from public.attachment_purge_preparations where operation_id=$1)`, operation).Scan(&valid)
	case "pre-finish":
		err = tx.QueryRow(c.f.ctx, `select exists(select 1 from public.record_purge_operations where operation_id=$1 and deletion_contract_version=2 and operation_state='online_purging') and exists(select 1 from public.record_core_purge_receipts where operation_id=$1) and exists(select 1 from public.attachment_purge_receipts where operation_id=$1) and exists(select 1 from public.blob_gc_deletions where operation_id=$1 and deletion_state='completed' and receipt_digest is not null) and not exists(select 1 from public.blob_gc_deletions where operation_id=$1 and deletion_state<>'completed') and not exists(select 1 from public.record_write_obligations where operation_id=$1 and cleanup_completed_at is null) and not exists(select 1 from public.blob_gc_deletions g join public.local_blob_gc_obligations l on l.deletion_id=g.deletion_id and l.seal_obligation join public.record_write_obligations w using(obligation_id) where g.operation_id=$1 and (w.cleanup_outcome,w.cleanup_receipt) is distinct from (g.physical_delete_result,g.receipt_digest))`, operation).Scan(&valid)
	case "terminal":
		err = tx.QueryRow(c.f.ctx, `select exists(select 1 from public.record_purge_operations where operation_id=$1 and deletion_contract_version=2 and operation_state='online_purged')`, operation).Scan(&valid)
	default:
		t.Fatal("invalid classifier fixture phase")
	}
	if err != nil || !valid {
		t.Fatalf("classifier fixture did not reach %s", phase)
	}
	err = composeRestoreClassify(c.f.ctx, tx, n)
	if phase == "terminal" {
		if err != nil {
			t.Fatalf("terminal operation rejected: %v", err)
		}
	} else if err == nil || err.Error() != "restore has unfinished V2 purge operations" {
		t.Fatalf("%s: unexpected classifier result: %v", phase, err)
	}
	t.Logf("verified %s classifier snapshot", phase)
}

func (c *workerArchiveCut) assertBeforeFinish(t *testing.T, operation string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) && c.f.ctx.Err() == nil {
		var blocked bool
		err := c.classifierPool.QueryRow(c.f.ctx, `select exists(select 1 from pg_locks where locktype='advisory' and classid=1213154899 and objid=987654321 and not granted)`).Scan(&blocked)
		if err != nil {
			t.Fatal("inspect finish barrier")
		}
		if blocked {
			c.assertClassifier(t, operation, "pre-finish")
			if _, err := c.finishLock.Exec(c.f.ctx, `select pg_advisory_unlock(1213154899,987654321)`); err != nil {
				t.Fatal("release finish barrier")
			}
			c.finishLock.Release()
			c.finishLock = nil
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("worker did not reach finish barrier")
}

func (c *workerArchiveCut) install(t *testing.T, operation string, keys []string, injectFailure bool) {
	t.Helper()
	ordered := append([]string(nil), keys...)
	ordered = append(ordered[:0], keys[0])
	for _, key := range keys[1:] {
		if key != ordered[len(ordered)-1] {
			ordered = append(ordered, key)
		}
	}
	sort.Strings(ordered)
	if len(ordered) < 1 || len(ordered) > 2 {
		t.Fatal("archive cut requires one or two physical blob keys")
	}
	c.key = ordered[0]
	for _, key := range ordered {
		info, err := os.Stat(filepath.Join(c.f.work, "data/attachments", key))
		if err != nil {
			t.Fatal(err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatal("missing blob inode")
		}
		var initial struct {
			Version   string `json:"version"`
			Size      int64  `json:"size"`
			Quota     int64  `json:"quota"`
			Exclusive bool   `json:"exclusive"`
		}
		query := fmt.Sprintf(`select json_build_object('version',b.object_version,'size',b.size_bytes,'quota',q.physical_bytes,'exclusive', (select count(*) from public.record_attachments where blob_key=b.blob_key or preview_blob_key=b.blob_key)=1) from public.blob_objects b cross join public.attachment_quota_accounts q where b.blob_key='%s' and q.project_id='default'`, key)
		if err := json.Unmarshal([]byte(c.sql(t, query)), &initial); err != nil || initial.Version == "" || initial.Size != info.Size() || !initial.Exclusive {
			t.Fatal("missing exclusive blob identity")
		}
		c.totalSize += info.Size()
		if key == c.key {
			c.device, c.inode, c.size, c.version, c.quota = uint64(stat.Dev), stat.Ino, info.Size(), initial.Version, initial.Quota
		} else {
			c.otherKey, c.otherVersion = key, initial.Version
			c.otherDevice, c.otherInode, c.otherSize = uint64(stat.Dev), stat.Ino, info.Size()
		}
	}
	if !injectFailure {
		return
	}
	// This trigger is installed only after the genuine issuer has committed, while
	// the deletion-worker effect gate is exclusively held by the fixture.
	ddl := fmt.Sprintf(`create function public.houfeng_fixture_archive_cut() returns trigger language plpgsql as $fixture$ begin if old.operation_id='%s' and old.blob_key='%s' and old.local_contract_version=2 and old.deletion_state='claimed' and new.deletion_state='completed' then raise exception '%s'; end if; return new; end $fixture$; create trigger houfeng_fixture_archive_cut before update on public.blob_gc_deletions for each row execute function public.houfeng_fixture_archive_cut()`, operation, c.key, workerArchiveMarker)
	c.sql(t, ddl)
	t.Cleanup(func() { // Drop on early failures too; the normal path drops it before capture.
		cmd := exec.CommandContext(context.Background(), "/usr/bin/docker", "exec", "--user", "postgres", c.db, "psql", "-X", "-qAt", "-U", "postgres", "-d", "houfeng", "-c", "drop trigger if exists houfeng_fixture_archive_cut on public.blob_gc_deletions; drop function if exists public.houfeng_fixture_archive_cut()")
		_ = cmd.Run()
	})
}

func (c *workerArchiveCut) snapshot(t *testing.T, operation string) string {
	t.Helper()
	q := fmt.Sprintf(`select md5(concat_ws('|', (select to_jsonb(p)::text from public.record_purge_operations p where operation_id='%s'), (select to_jsonb(r)::text from public.deletion_reservations r join public.record_purge_operations p using(reservation_id) where p.operation_id='%s'), (select coalesce(jsonb_agg(to_jsonb(f) order by f.object_id),'[]')::text from public.deletion_fence_leases f join public.deletion_reservations r on (r.project_id,r.object_kind,r.object_id)=(f.project_id,f.object_kind,f.object_id) join public.record_purge_operations p using(reservation_id) where p.operation_id='%s'), (select coalesce(jsonb_agg(to_jsonb(g) order by g.deletion_id),'[]')::text from public.blob_gc_deletions g where operation_id='%s'), (select coalesce(jsonb_agg(to_jsonb(w) order by w.obligation_id),'[]')::text from public.record_write_obligations w where operation_id='%s'), (select coalesce(jsonb_agg(to_jsonb(b) order by b.blob_key),'[]')::text from public.blob_objects b where exists(select 1 from public.blob_gc_deletions g where g.operation_id='%s' and g.blob_key=b.blob_key and g.namespace_id=b.namespace_id)), (select to_jsonb(q)::text from public.attachment_quota_accounts q where project_id='default')))`, operation, operation, operation, operation, operation, operation)
	return c.sql(t, q) + "|" + workerSnapshot(t, c.f.ctx, c.db, operation)
}

func (c *workerArchiveCut) redact(data []byte) []byte {
	for _, secret := range c.secrets {
		if secret != "" {
			data = bytes.ReplaceAll(data, []byte(secret), []byte("[redacted]"))
		}
	}
	return data
}

func (c *workerArchiveCut) refuse(t *testing.T, operation string, keys, workerIdentity []string, inspect func(string) []string) {
	t.Helper()
	var cut struct {
		Deletion            string `json:"deletion"`
		Dispatch            string `json:"dispatch"`
		Version             string `json:"version"`
		Inventory           string `json:"inventory"`
		Generation          int64  `json:"generation"`
		OperationGeneration int64  `json:"operation_generation"`
		Reservation         string `json:"reservation"`
		Fence               int64  `json:"fence"`
		Device              uint64 `json:"device"`
		Inode               uint64 `json:"inode"`
		Valid               bool   `json:"valid"`
		Lease               bool   `json:"lease"`
	}
	query := fmt.Sprintf(`select json_build_object('deletion',g.deletion_id,'dispatch',g.cleanup_dispatch_id,'version',g.object_version,'inventory',encode(g.inventory_digest,'hex'),'generation',g.owner_generation,'operation_generation',p.owner_generation,'reservation',p.reservation_id,'fence',r.fence_epoch,'device',g.final_device,'inode',g.final_inode,'lease',p.owner_expires_at>clock_timestamp()+interval '30 seconds','valid',g.deletion_state='claimed' and g.local_contract_version=2 and g.final_identity_bound and g.final_was_present and g.receipt_digest is null and g.completed_at is null and g.physical_delete_result is null and exists(select 1 from public.blob_objects b where b.blob_key=g.blob_key and b.object_version=g.object_version) and exists(select 1 from public.local_blob_gc_obligations l where l.deletion_id=g.deletion_id and l.seal_obligation) and not exists(select 1 from public.local_blob_gc_obligations l join public.record_write_obligations w using(obligation_id) where l.deletion_id=g.deletion_id and l.seal_obligation and (w.cleanup_receipt is not null or w.cleanup_completed_at is not null or w.quota_settled_at is not null))) from public.blob_gc_deletions g join public.record_purge_operations p on p.operation_id=g.operation_id join public.deletion_reservations r on r.reservation_id=p.reservation_id where g.operation_id='%s' and g.blob_key='%s'`, operation, c.key)
	deadline := time.Now().Add(3 * time.Minute)
	var dbLog []byte
	for time.Now().Before(deadline) && c.f.ctx.Err() == nil {
		raw := c.sql(t, query)
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &cut)
		}
		if _, err := os.Lstat(filepath.Join(c.f.work, "data/attachments", c.key)); os.IsNotExist(err) && cut.Valid {
			dbLog = coldCommand(t, c.f.ctx, "/usr/bin/docker", "logs", c.db)
			if bytes.Contains(dbLog, []byte(workerArchiveMarker)) {
				break
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	if bytes.Contains(dbLog, []byte(workerArchiveMarker)) {
		coldWrite(t, filepath.Join("/root/fixture-evidence", "archive-cut-postgres.log"), []byte(workerArchiveMarker+"\n"), 0600)
	}
	if !bytes.Contains(dbLog, []byte(workerArchiveMarker)) || !cut.Valid || !cut.Lease || cut.Version != c.version || cut.Device != c.device || cut.Inode != c.inode || len(cut.Inventory) != 64 || cut.Dispatch == "" || cut.Deletion == "" {
		t.Fatal("worker did not reach the bound post-unlink rollback")
	}
	t.Log("verified post-unlink rollback with unsettled V2 cleanup")
	c.deletion, c.dispatch, c.generation, c.operationGeneration, c.reservation, c.fence, c.inventory = cut.Deletion, cut.Dispatch, cut.Generation, cut.OperationGeneration, cut.Reservation, cut.Fence, cut.Inventory
	if c.sql(t, `select physical_bytes from public.attachment_quota_accounts where project_id='default'`) != fmt.Sprint(c.quota) {
		t.Fatal("physical quota changed before settlement")
	}
	c.sql(t, `drop trigger houfeng_fixture_archive_cut on public.blob_gc_deletions; drop function public.houfeng_fixture_archive_cut()`)
	if c.sql(t, `select (not exists(select 1 from pg_trigger where tgname in ('houfeng_fixture_archive_cut','houfeng_fixture_finish_cut')) and not exists(select 1 from pg_proc where proname in ('houfeng_fixture_archive_cut','houfeng_fixture_finish_cut')))::text`) != "true" {
		t.Fatal("fixture DDL remained installed before refused backup")
	}
	guard, err := os.OpenFile(filepath.Join(c.f.work, "data/attachments/.locks", strings.TrimPrefix(c.key, "sha256/")+".lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(guard.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		guard.Close()
		t.Fatal("worker retained blob key lock")
	}
	_ = unix.Flock(int(guard.Fd()), unix.LOCK_UN)
	_ = guard.Close()
	if strings.Join(inspect("houfeng-record-deletion-worker"), "|") != strings.Join(workerIdentity, "|") {
		t.Fatal("worker restarted before archive")
	}
	c.before = c.snapshot(t, operation)
	c.capture(t, operation)
	if c.snapshot(t, operation) != c.before {
		t.Fatal("refused archive changed operation effects")
	}
	if _, err := os.Lstat(filepath.Join(c.f.work, "data/attachments", c.key)); !os.IsNotExist(err) {
		t.Fatal("interrupted blob reappeared")
	}
	if c.otherKey != "" {
		other, err := os.Stat(filepath.Join(c.f.work, "data/attachments", c.otherKey))
		if err != nil {
			t.Fatal("second exclusive blob disappeared during refusal")
		}
		otherStat, ok := other.Sys().(*syscall.Stat_t)
		if !ok || uint64(otherStat.Dev) != c.otherDevice || otherStat.Ino != c.otherInode || other.Size() != c.otherSize {
			t.Fatal("second exclusive blob identity changed during refusal")
		}
		if c.sql(t, fmt.Sprintf(`select count(*) from public.blob_objects where blob_key='%s' and object_version='%s'`, c.otherKey, c.otherVersion)) != "1" {
			t.Fatal("second exclusive blob metadata changed during refusal")
		}
	}
	if c.sql(t, fmt.Sprintf(`select (owner_expires_at>clock_timestamp())::text from public.record_purge_operations where operation_id='%s'`, operation)) != "true" {
		t.Fatal("worker operation expired during archive refusal")
	}
	if strings.Join(inspect("houfeng-record-deletion-worker"), "|") != strings.Join(workerIdentity, "|") {
		t.Fatal("worker restarted during archive refusal")
	}
}

func (c *workerArchiveCut) capture(t *testing.T, operation string) {
	t.Helper()
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	c.secrets = append(c.secrets, identity.String())
	c.identityPath, c.archive = filepath.Join(c.parent, "identity"), filepath.Join(c.parent, "archive.age")
	coldWrite(t, c.identityPath, []byte(identity.String()+"\n"), 0600)
	agentDir := filepath.Join(c.parent, "agents")
	if err := os.Mkdir(agentDir, 0700); err != nil {
		t.Fatal(err)
	}
	c.backup = recoveryExtractCLI(t, c.f.ctx, c.image, c.parent, "houfeng-backup")
	c.args = []string{"create", "--project-directory", c.f.work, "--project-name", c.f.project, "--agent-state-directory", agentDir, "--archive", c.archive, "--recipient", identity.Recipient().String()}
	if c.logs == nil {
		t.Fatal("archive syslog receiver unavailable")
	}
	c.logs.drain()
	dir := filepath.Join(c.f.work, "maintenance/backup")
	effect, err := os.Open(filepath.Join(dir, "effects"))
	if err != nil {
		t.Fatal(err)
	}
	defer effect.Close()
	intent, err := os.Open(filepath.Join(dir, "intent"))
	if err != nil {
		t.Fatal(err)
	}
	defer intent.Close()
	if err := unix.Flock(int(effect.Fd()), unix.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	defer unix.Flock(int(effect.Fd()), unix.LOCK_UN)
	ctx, cancel := context.WithCancel(c.f.ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.backup, c.args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finished := false
	defer func() {
		if !finished {
			cancel()
			<-done
		}
	}()
	deadline := time.Now().Add(45 * time.Second)
	for {
		err := unix.Flock(int(intent.Fd()), unix.LOCK_SH|unix.LOCK_NB)
		if errors.Is(err, unix.EWOULDBLOCK) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = unix.Flock(int(intent.Fd()), unix.LOCK_UN)
		select {
		case err := <-done:
			finished = true
			coldWrite(t, filepath.Join("/root/fixture-evidence", c.label+"-create.log"), c.redact(output.Bytes()), 0600)
			coldWrite(t, filepath.Join("/root/fixture-evidence", c.label+"-create-status.log"), c.redact([]byte(fmt.Sprintf("backup exited before write cut: %v\n", err))), 0600)
			t.Fatalf("backup exited before write cut: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("backup did not close write gate")
		}
		time.Sleep(20 * time.Millisecond)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	fresh := *c.f
	client := *c.f.client
	client.Jar = jar
	fresh.client = &client
	if body := fresh.requestHTTP(t, http.StatusServiceUnavailable, "POST", "/api/auth/login", map[string]any{"username": "coldfixture", "password": c.f.password}, nil); !bytes.Equal(body, []byte("backup in progress\n")) {
		t.Fatal("fresh login did not receive the backup write fence response")
	}
	c.f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	if !bytes.Equal(c.f.requestHTTP(t, 200, "GET", "/api/attachments/"+c.attachment+"/content", nil, nil), c.content) {
		t.Fatal("survivor unreadable during cut")
	}
	c.f.requestHTTP(t, 503, "POST", "/api/vps", map[string]any{"display_name": "archive cut write", "lifecycle_status": "active"}, nil)
	if err := unix.Flock(int(effect.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	err = <-done
	finished = true
	fresh.login(t)
	coldWrite(t, filepath.Join("/root/fixture-evidence", c.label+"-create.log"), c.redact(output.Bytes()), 0600)
	if _, ok := err.(*exec.ExitError); !ok || !bytes.Contains(output.Bytes(), []byte("backup snapshot readback")) || bytes.Contains(output.Bytes(), []byte("backup_created")) {
		t.Fatal("backup did not refuse at snapshot readback")
	}
	// Every unfinished cleanup and write must belong to the one issued operation.
	var counts struct {
		Writes, Publications, Deletions int64
		ForeignWrites, ForeignDeletions int64
	}
	q := fmt.Sprintf(`select json_build_object('Writes',(select count(*) from public.record_write_obligations where operation_id='%s' and cleanup_completed_at is null),'Publications',(select count(*) from public.blob_publication_intents where publication_state<>'completed'),'Deletions',(select count(*) from public.blob_gc_deletions where operation_id='%s' and deletion_state<>'completed'),'ForeignWrites',(select count(*) from public.record_write_obligations where operation_id is not null and operation_id<>'%s' and cleanup_completed_at is null),'ForeignDeletions',(select count(*) from public.blob_gc_deletions where deletion_state<>'completed' and operation_id is distinct from '%s'))`, operation, operation, operation, operation)
	if err := json.Unmarshal([]byte(c.sql(t, q)), &counts); err != nil || counts.Publications != 0 || counts.Deletions == 0 || counts.ForeignWrites != 0 || counts.ForeignDeletions != 0 {
		t.Fatal("unattributed snapshot responsibilities")
	}
	want := fmt.Sprintf("restore has unsupported responsibilities: writes=%d publications=0 deletions=%d", counts.Writes, counts.Deletions)
	select {
	case verifier := <-c.logs.lines:
		if verifier != want {
			t.Fatal("snapshot verifier classifier counts differ from database")
		}
		coldWrite(t, filepath.Join("/root/fixture-evidence", c.label+"-verifier.log"), []byte(verifier+"\n"), 0600)
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot verifier classifier was not observed through syslog")
	}
	for _, secret := range c.secrets {
		if secret != "" && bytes.Contains(c.redact(output.Bytes()), []byte(secret)) {
			t.Fatal("private archive log contains fixture credentials or payload")
		}
	}
	entries, err := os.ReadDir(c.parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == "archive.age" || strings.HasPrefix(entry.Name(), ".houfeng-recovery-") || strings.HasPrefix(entry.Name(), ".houfeng-bundle-") {
			t.Fatalf("failed archive left %s", entry.Name())
		}
	}
	t.Log("verified archive refusal, classifier counts, and thawed login")
}

// settlementProof checks the same sealed takeover evidence in each database,
// and fingerprints the actual links and obligations for comparison.
func (c *workerArchiveCut) settlementProof(t *testing.T, db, operation string) string {
	t.Helper()
	// Operation completion clears its lease. The sealed cleanup command
	// retains the operation generation that authorized physical settlement.
	q := fmt.Sprintf(`select (
		g.deletion_id='%s' and g.operation_id='%s' and g.deletion_state='completed'
		and g.physical_delete_result='already_absent' and g.owner_generation=%d+1
		and g.cleanup_dispatch_id::text<>'%s' and g.object_version='%s'
		and g.final_identity_bound and g.final_was_present and g.final_device=%d and g.final_inode=%d
		and (convert_from(g.completion_command,'UTF8')::jsonb->>'operation_generation')::bigint=%d+1
		and p.operation_state='online_purged' and p.owner_generation=0
		and p.reservation_id='%s' and r.fence_epoch=%d
		and exists(select 1 from public.local_blob_gc_obligations l
			join public.record_write_obligations w using(obligation_id)
			where l.deletion_id=g.deletion_id and l.seal_obligation)
		and not exists(select 1 from public.local_blob_gc_obligations l
			left join public.record_write_obligations w using(obligation_id)
			where l.deletion_id=g.deletion_id and l.seal_obligation
			and (w.obligation_id is null or (w.cleanup_outcome,w.cleanup_receipt) is distinct from (g.physical_delete_result,g.receipt_digest)
				or record_platform_internal.record_deletion_completed_obligation_v2(w.obligation_id) is not true)))::text
		from public.blob_gc_deletions g
		join public.record_purge_operations p on p.operation_id=g.operation_id
		join public.deletion_reservations r on r.reservation_id=p.reservation_id
		where g.deletion_id='%s'`, c.deletion, operation, c.generation, c.dispatch, c.version, c.device, c.inode,
		c.operationGeneration, c.reservation, c.fence, c.deletion)
	sql := func(query string) string {
		return strings.TrimSpace(string(recoveryFixtureSQL(t, c.f.ctx, db, query)))
	}
	if sql(q) != "true" {
		t.Fatal("same-operation takeover did not preserve binding and settle obligations")
	}
	if sql(fmt.Sprintf(`select (encode(g.inventory_digest,'hex')='%s' and not exists(select 1 from public.local_blob_gc_obligations l left join public.record_write_obligations w using(obligation_id) where l.deletion_id=g.deletion_id and l.seal_obligation and (w.obligation_id is null or w.cleanup_completed_at is null or w.quota_settled_at is null)))::text from public.blob_gc_deletions g where g.deletion_id='%s'`, c.inventory, c.deletion)) != "true" {
		t.Fatal("settled inventory or obligation timestamps changed")
	}
	if sql(`select physical_bytes from public.attachment_quota_accounts where project_id='default'`) != fmt.Sprint(c.quota-c.totalSize) {
		t.Fatal("physical quota was not settled exactly once")
	}
	if c.label == "worker-kill" && sql(`select logical_bytes,reserved_bytes from public.attachment_quota_accounts where project_id='default'`) != fmt.Sprintf("%d|%d", c.killLogical, c.killReserved) {
		t.Fatal("logical or reserved quota changed after the crash cut")
	}
	proof := sql(fmt.Sprintf(`select md5(jsonb_agg(jsonb_build_array(to_jsonb(l),to_jsonb(w)) order by l.obligation_id)::text) from public.local_blob_gc_obligations l join public.record_write_obligations w using(obligation_id) where l.deletion_id='%s' and l.seal_obligation`, c.deletion))
	if len(proof) != 32 {
		t.Fatal("sealed settlement evidence is missing")
	}
	return proof
}

func (c *workerArchiveCut) settled(t *testing.T, operation string, keys, workerIdentity []string, inspect func(string) []string) {
	t.Helper()
	c.settlement = c.settlementProof(t, c.db, operation)
	if strings.Join(inspect("houfeng-record-deletion-worker"), "|") != strings.Join(workerIdentity, "|") {
		t.Fatal("worker restarted during takeover")
	}
	c.terminal = c.snapshot(t, operation)
	c.successCLI(t, c.label+"-retry-create", "backup_created", c.args...)
	c.successCLI(t, c.label+"-retry-verify", "backup_verified", "verify", "--project-directory", c.f.work, "--archive", c.archive, "--identity-file", c.identityPath)
	if c.snapshot(t, operation) != c.terminal {
		t.Fatal("archive retry changed terminal operation")
	}
	t.Log("verified retry archive creation and verification after settlement")
}

func (c *workerArchiveCut) successCLI(t *testing.T, label, expected string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(c.f.ctx, c.backup, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	out, err := cmd.CombinedOutput()
	redacted := c.redact(out)
	coldWrite(t, filepath.Join("/root/fixture-evidence", label+".log"), redacted, 0600)
	var report struct {
		Stage string `json:"stage"`
	}
	if err != nil || json.Unmarshal(out, &report) != nil || report.Stage != expected {
		t.Fatalf("%s failed or omitted the report (private evidence)", label)
	}
	for _, secret := range c.secrets {
		if secret != "" && bytes.Contains(redacted, []byte(secret)) {
			t.Fatal("private retry log contains fixture credentials or payload")
		}
	}
}

// assertMaterial checks the purged record and the independent surviving object
// against the same terminal quota on both sides of the archive boundary.
func (c *workerArchiveCut) assertMaterial(t *testing.T, f *ordinaryColdFixture, db, record, quota string, keys []string) {
	t.Helper()
	recoveryAssertPurgedRecordAbsent(t, f.ctx, db, record)
	for _, key := range keys {
		if strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, fmt.Sprintf("select count(*) from public.blob_objects where blob_key='%s'", key)))) != "0" {
			t.Fatal("exclusive blob metadata remains")
		}
		if _, err := os.Lstat(filepath.Join(f.work, "data/attachments", key)); !os.IsNotExist(err) {
			t.Fatal("exclusive blob bytes remain")
		}
	}
	if got := strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, `select logical_bytes,reserved_bytes,physical_bytes,quota_version from public.attachment_quota_accounts where project_id='default'`))); got != quota {
		t.Fatal("terminal attachment quota changed")
	}
	key := fmt.Sprintf("sha256/%x", sha256.Sum256(c.content))
	if disk, err := os.ReadFile(filepath.Join(f.work, "data/attachments", key)); err != nil || !bytes.Equal(disk, c.content) {
		t.Fatal("survivor bytes missing from disk")
	}
}

// Restore exactly the successful retry archive after the source has passed its
// replay and worker restart assertions.
func (c *workerArchiveCut) restore(t *testing.T, state workerE2EState, workerPassword, snapshot string, keys []string, id string) {
	t.Helper()
	ctx := c.f.ctx
	if c.snapshot(t, state.Operation) != c.terminal {
		t.Fatal("worker restart changed the archived terminal state")
	}
	quota := c.sql(t, `select logical_bytes,reserved_bytes,physical_bytes,quota_version from public.attachment_quota_accounts where project_id='default'`)
	if quota == "" {
		t.Fatal("terminal attachment quota missing")
	}
	c.assertMaterial(t, c.f, c.db, state.Record, quota, keys)
	if !bytes.Equal(c.f.requestHTTP(t, 200, "GET", "/api/attachments/"+c.attachment+"/content", nil, nil), c.content) {
		t.Fatal("source survivor is unreadable")
	}
	sourceSystem := recoverySystemID(t, ctx, c.db)
	parent := "/fixture-restores/houfeng-worker-" + id
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "target"), project: "hfworkert" + id, operation: "workert" + id, overlay: c.f.overlay}
	target.proxyNetwork = target.project + "-proxy"
	proxyName := c.f.project + "-proxy-client"
	proxyConnected := false
	t.Cleanup(func() {
		if proxyConnected {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(cleanupCtx, "/usr/bin/docker", "network", "disconnect", target.proxyNetwork, proxyName)
			if err := cmd.Run(); err != nil {
				t.Errorf("disconnect owned proxy from restore network: %v", err)
			}
		}
		target.cleanup(t)
		if err := os.RemoveAll(parent); err != nil {
			t.Errorf("remove owned restore fixture: %v", err)
		}
	})
	coldCommand(t, ctx, "/usr/bin/docker", "network", "create", "--label", "com.houfeng.fixture="+target.project, target.proxyNetwork)
	restore := recoveryExtractCLI(t, ctx, c.image, c.parent, "houfeng-restore")
	args := []string{"--project-directory", target.work, "--project-name", target.project, "--archive", c.archive, "--identity-file", c.identityPath}
	recoveryCLI(t, ctx, c.label+"-restore-apply", true, restore, append([]string{"apply"}, args...)...)
	recoveryCLI(t, ctx, c.label+"-restore-verify", true, restore, append([]string{"verify"}, args...)...)
	recoveryAssertSameBuildReports(t, c.image, c.label+"-retry-create", c.label+"-retry-verify", c.label+"-restore-apply", c.label+"-restore-verify")
	recoverySameBuildIdentity(t, ctx, target, c.archive, c.identityPath, c.image)

	// No source effects are changed before all worker assertions above finish.
	c.f.compose(t, "stop")
	recoverySwitchProxy(t, target)
	if err := os.MkdirAll(filepath.Join(target.work, "data/clamav"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, filepath.Join(target.work, "data/clamav", name), 0644)
	}
	coldCommand(t, ctx, "/usr/bin/docker", "network", "disconnect", c.f.proxyNetwork, proxyName)
	coldCommand(t, ctx, "/usr/bin/docker", "network", "connect", target.proxyNetwork, proxyName)
	proxyConnected = true
	target.origin, target.client, target.password = c.f.origin, c.f.client, c.f.password
	target.compose(t, "up", "--wait", "db")
	targetDB := recoveryDatabase(t, target)
	if targetDB == c.db || recoverySystemID(t, ctx, targetDB) == sourceSystem {
		t.Fatal("source and restored databases are not distinct")
	}
	c.assertMaterial(t, target, targetDB, state.Record, quota, keys)
	if workerSnapshot(t, ctx, targetDB, state.Operation) != snapshot || c.settlementProof(t, targetDB, state.Operation) != c.settlement {
		t.Fatal("restored terminal receipts, quota or sealed settlement differ from source")
	}
	target.compose(t, "up", "-d")
	target.waitHTTP(t)
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+c.attachment+"/content", nil, nil), c.content) {
		t.Fatal("restored survivor is unreadable")
	}
	for _, route := range []string{"permanent-delete-preview", "permanent-delete"} {
		body := target.requestHTTP(t, 503, "POST", "/api/records/"+state.Record+"/"+route, map[string]any{}, nil)
		if coldString(t, coldJSON(t, body), "code") != "deletion_safety_unavailable" || bytes.Contains(body, []byte("drt1_")) {
			t.Fatal("restored permanent deletion HTTP did not remain closed")
		}
	}
	recoveryReplayRestoredDeletion(t, ctx, target, state, workerPassword, strings.Split(snapshot, "|")[3])
	if c.label == "worker-kill" {
		c.assertRestoredOldOwnerDenied(t, target, state, workerPassword)
	}
	c.assertMaterial(t, target, targetDB, state.Record, quota, keys)
	if workerSnapshot(t, ctx, targetDB, state.Operation) != snapshot || c.settlementProof(t, targetDB, state.Operation) != c.settlement {
		t.Fatal("restored issuer replay changed terminal receipts, quota or sealed settlement")
	}
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+c.attachment+"/content", nil, nil), c.content) {
		t.Fatal("restored issuer replay changed survivor")
	}
	t.Log("verified takeover archive restore and exact issuer replay")
}

func (c *workerArchiveCut) afterReplay(t *testing.T, operation string) {
	t.Helper()
	if c.snapshot(t, operation) != c.terminal {
		t.Fatal("issuer replay changed terminal operation")
	}
	if c.label == "worker-kill" && c.settlementProof(t, c.db, operation) != c.settlement {
		t.Fatal("issuer replay changed crash settlement evidence")
	}
	if !bytes.Equal(c.f.requestHTTP(t, 200, "GET", "/api/attachments/"+c.attachment+"/content", nil, nil), c.content) {
		t.Fatal("issuer replay changed survivor")
	}
	t.Log("verified issuer replay and unchanged terminal receipt")
}
