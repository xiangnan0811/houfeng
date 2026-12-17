//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/recordbirth"
	storemigrate "houfeng/internal/center/store/migrate"
)

// The trigger waits inside the real completion transaction, after unlink and
// before commit. Its session lock is always released before the DDL is dropped.
func (c *workerArchiveCut) installKillBarrier(t *testing.T, operation string) {
	t.Helper()
	c.openClassifier(t)
	var err error
	c.killLock, err = c.classifierPool.Acquire(c.f.ctx)
	if err != nil {
		t.Fatal("acquire crash barrier connection")
	}
	t.Cleanup(func() { c.removeKillBarrier(t) })
	if _, err = c.killLock.Exec(c.f.ctx, `select pg_advisory_lock(1213154899,987654322)`); err != nil {
		t.Fatal("acquire crash barrier")
	}
	ddl := fmt.Sprintf(`create function public.houfeng_fixture_worker_kill() returns trigger language plpgsql as $fixture$ begin if old.operation_id='%s' and old.blob_key='%s' and old.local_contract_version=2 and old.deletion_state='claimed' and new.deletion_state='completed' then perform pg_advisory_xact_lock(1213154899,987654322); end if; return new; end $fixture$; create trigger houfeng_fixture_worker_kill before update on public.blob_gc_deletions for each row execute function public.houfeng_fixture_worker_kill()`, operation, c.key)
	if _, err = c.classifierPool.Exec(c.f.ctx, ddl); err != nil {
		t.Fatal("install crash barrier")
	}
	c.killInstalled = true
	c.killSince = time.Now().Add(-time.Second)
}

func (c *workerArchiveCut) removeKillBarrier(t *testing.T) {
	t.Helper()
	if c.classifierPool == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if c.killLock != nil {
		if _, err := c.killLock.Exec(ctx, `select pg_advisory_unlock(1213154899,987654322)`); err != nil {
			t.Errorf("release crash barrier during cleanup: %v", err)
		}
		c.killLock.Release()
		c.killLock = nil
	}
	if c.killInstalled {
		if _, err := c.classifierPool.Exec(ctx, `drop trigger if exists houfeng_fixture_worker_kill on public.blob_gc_deletions; drop function if exists public.houfeng_fixture_worker_kill()`); err != nil {
			t.Errorf("remove crash barrier during cleanup: %v", err)
		}
		c.killInstalled = false
	}
}

// The fingerprint covers the committed rows which the blocked transaction
// would change, including all linked obligations and their original seals.
const workerKillFacts = `select jsonb_build_object(
 'deletion',g.deletion_id,'dispatch',g.cleanup_dispatch_id,'version',g.object_version,
 'inventory',encode(g.inventory_digest,'hex'),'generation',g.owner_generation,
 'owner',p.owner_id,'operation_generation',p.owner_generation,'reservation',p.reservation_id,'fence',r.fence_epoch,
 'device',g.final_device,'inode',g.final_inode,'expiry',p.owner_expires_at,
 'logical',(select logical_bytes from public.attachment_quota_accounts where project_id='default'),
 'reserved',(select reserved_bytes from public.attachment_quota_accounts where project_id='default'),
 'links',(select jsonb_agg(jsonb_build_array(l.obligation_id,l.seal_obligation) order by l.obligation_id) from public.local_blob_gc_obligations l where l.deletion_id=g.deletion_id),
 'fingerprint',md5(concat_ws('|',to_jsonb(p)::text,to_jsonb(r)::text,to_jsonb(f)::text,to_jsonb(g)::text,
  (select jsonb_agg(jsonb_build_array(to_jsonb(l),to_jsonb(w)) order by l.obligation_id)::text from public.local_blob_gc_obligations l join public.record_write_obligations w using(obligation_id) where l.deletion_id=g.deletion_id),
  (select to_jsonb(q)::text from public.attachment_quota_accounts q where q.project_id='default'))),
 'valid',p.operation_state='online_purging' and p.owner_expires_at>clock_timestamp() and g.lease_expires_at>clock_timestamp()
  and (p.owner_id,p.owner_generation,p.owner_expires_at)=(r.owner_id,r.owner_generation,r.owner_expires_at)
  and (p.owner_id,p.owner_generation,p.owner_expires_at)=(f.owner_id,f.owner_generation,f.expires_at)
  and g.deletion_state='claimed' and g.local_contract_version=2 and g.final_identity_bound and g.final_was_present
  and g.receipt_digest is null and g.completed_at is null and g.physical_delete_result is null
  and exists(select 1 from public.blob_objects b where b.blob_key=g.blob_key and b.object_version=g.object_version)
  and exists(select 1 from public.local_blob_gc_obligations l where l.deletion_id=g.deletion_id and l.seal_obligation)
  and not exists(select 1 from public.local_blob_gc_obligations l join public.record_write_obligations w using(obligation_id) where l.deletion_id=g.deletion_id and l.seal_obligation and (w.cleanup_receipt is not null or w.cleanup_completed_at is not null or w.quota_settled_at is not null))
  and (select physical_bytes from public.attachment_quota_accounts where project_id='default')=$3)
 from public.blob_gc_deletions g join public.record_purge_operations p on p.operation_id=g.operation_id
 join public.deletion_reservations r on r.reservation_id=p.reservation_id
 join public.deletion_fence_leases f on (f.project_id,f.object_kind,f.object_id)=(r.project_id,r.object_kind,r.object_id)
 where g.operation_id=$1 and g.blob_key=$2`

type workerKillState struct {
	Deletion            string          `json:"deletion"`
	Dispatch            string          `json:"dispatch"`
	Version             string          `json:"version"`
	Inventory           string          `json:"inventory"`
	Owner               string          `json:"owner"`
	Generation          int64           `json:"generation"`
	OperationGeneration int64           `json:"operation_generation"`
	Reservation         string          `json:"reservation"`
	Fence               int64           `json:"fence"`
	Device              uint64          `json:"device"`
	Inode               uint64          `json:"inode"`
	Logical             int64           `json:"logical"`
	Reserved            int64           `json:"reserved"`
	Expiry              time.Time       `json:"expiry"`
	Links               json.RawMessage `json:"links"`
	Fingerprint         string          `json:"fingerprint"`
	Valid               bool            `json:"valid"`
}

func (c *workerArchiveCut) killFacts(t *testing.T, operation string) workerKillState {
	t.Helper()
	var raw []byte
	if err := c.classifierPool.QueryRow(c.f.ctx, workerKillFacts, operation, c.key, c.quota).Scan(&raw); err != nil {
		t.Fatal("read crash rollback facts")
	}
	var state workerKillState
	if json.Unmarshal(raw, &state) != nil {
		t.Fatal("decode crash rollback facts")
	}
	return state
}

func (c *workerArchiveCut) killAndRestart(t *testing.T, operation string, identity, center, processor []string, inspect func(string) []string, helper func(string)) []string {
	t.Helper()
	ctx := c.f.ctx
	var blocker, pid int32
	if err := c.killLock.QueryRow(ctx, `select pg_backend_pid()`).Scan(&blocker); err != nil {
		t.Fatal("identify crash barrier session")
	}
	var state workerKillState
	var backendStart, transactionStart, waitStart time.Time
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		var raw []byte
		query := `select a.pid,a.backend_start,a.xact_start,l.waitstart, (` + workerKillFacts + `) from pg_stat_activity a join pg_locks l on l.pid=a.pid where a.usename='houfeng_record_deletion_worker' and a.xact_start is not null and l.locktype='advisory' and l.classid=1213154899 and l.objid=987654322 and not l.granted and l.waitstart is not null and $4=any(pg_blocking_pids(a.pid)) and (select count(*) from pg_locks x join pg_stat_activity y on y.pid=x.pid where x.locktype='advisory' and x.classid=1213154899 and x.objid=987654322 and not x.granted and y.usename='houfeng_record_deletion_worker')=1`
		err := c.classifierPool.QueryRow(ctx, query, operation, c.key, c.quota, blocker).Scan(&pid, &backendStart, &transactionStart, &waitStart, &raw)
		if err == nil && json.Unmarshal(raw, &state) == nil && state.Valid {
			break
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal("inspect worker crash barrier")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if pid == 0 || !state.Valid || state.Version != c.version || state.Device != c.device || state.Inode != c.inode || state.Deletion == "" || state.Dispatch == "" || state.Owner == "" || state.OperationGeneration <= 0 || state.Expiry.IsZero() || len(state.Inventory) != 64 || string(state.Links) == "null" {
		t.Fatal("worker was not observed in the live post-unlink completion transaction")
	}
	if _, err := os.Lstat(filepath.Join(c.f.work, "data/attachments", c.key)); !os.IsNotExist(err) {
		t.Fatal("worker had not unlinked the selected blob")
	}
	guard, err := os.OpenFile(filepath.Join(c.f.work, "data/attachments/.locks", strings.TrimPrefix(c.key, "sha256/")+".lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	if err := unix.Flock(int(guard.Fd()), unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EWOULDBLOCK) {
		if err == nil {
			_ = unix.Flock(int(guard.Fd()), unix.LOCK_UN)
		}
		t.Fatal("worker did not hold the blob key guard")
	}
	coldCommand(t, ctx, "/usr/bin/docker", "stop", "--signal=SIGKILL", "--timeout=10", identity[0])
	exit := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.Id}}|{{.State.ExitCode}}|{{.State.OOMKilled}}|{{.State.Running}}", identity[0])))
	if exit != identity[0]+"|137|false|false" {
		t.Fatalf("worker did not die from SIGKILL: %s", exit)
	}
	var stillWaiting bool
	err = c.classifierPool.QueryRow(ctx, `select exists(select 1 from pg_stat_activity a join pg_locks l on l.pid=a.pid where a.pid=$1 and a.backend_start=$2 and a.xact_start=$3 and a.usename='houfeng_record_deletion_worker' and l.locktype='advisory' and l.classid=1213154899 and l.objid=987654322 and not l.granted and l.waitstart=$4 and $5=any(pg_blocking_pids(a.pid)))`, pid, backendStart, transactionStart, waitStart, blocker).Scan(&stillWaiting)
	if err != nil || !stillWaiting {
		t.Fatal("original completion transaction was not waiting after worker death")
	}
	t.Logf("verified killed worker backend %d remained in the same blocked completion transaction", pid)
	// Release promptly so PostgreSQL can notice the dead client and roll back.
	if _, err := c.killLock.Exec(ctx, `select pg_advisory_unlock(1213154899,987654322)`); err != nil {
		t.Fatal("release crash barrier")
	}
	c.killLock.Release()
	c.killLock = nil
	backendDeadline := time.Now().Add(15 * time.Second)
	for {
		var alive bool
		if err := c.classifierPool.QueryRow(ctx, `select exists(select 1 from pg_stat_activity where pid=$1 and backend_start=$2)`, pid, backendStart).Scan(&alive); err != nil {
			t.Fatal("inspect interrupted backend")
		}
		if !alive {
			break
		}
		if time.Now().After(backendDeadline) {
			t.Fatal("interrupted transaction backend remained connected")
		}
		time.Sleep(25 * time.Millisecond)
	}
	after := c.killFacts(t, operation)
	if !after.Valid || after.Fingerprint != state.Fingerprint || string(after.Links) != string(state.Links) {
		t.Fatal("worker death did not roll back the original settlement")
	}
	if err := unix.Flock(int(guard.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal("dead worker retained blob key guard")
	}
	_ = unix.Flock(int(guard.Fd()), unix.LOCK_UN)
	if _, err := os.Lstat(filepath.Join(c.f.work, "data/attachments", c.key)); !os.IsNotExist(err) {
		t.Fatal("unlinked blob reappeared")
	}
	helper("offline")
	fenceCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	err = backupfence.WithFreeze(fenceCtx, filepath.Join(c.f.work, "maintenance/backup"), func(context.Context) error { return nil })
	cancel()
	if err != nil {
		t.Fatal("dead worker retained effect fence")
	}
	if _, err := c.classifierPool.Exec(ctx, `drop trigger houfeng_fixture_worker_kill on public.blob_gc_deletions; drop function public.houfeng_fixture_worker_kill()`); err != nil {
		t.Fatal("remove crash barrier")
	}
	c.killInstalled = false
	c.deletion, c.dispatch, c.generation, c.operationGeneration, c.reservation, c.fence, c.inventory = state.Deletion, state.Dispatch, state.Generation, state.OperationGeneration, state.Reservation, state.Fence, state.Inventory
	c.killExpiry, c.killLinks, c.killOwner = state.Expiry, string(state.Links), state.Owner
	c.killLogical, c.killReserved = state.Logical, state.Reserved
	c.before = c.snapshot(t, operation)
	c.f.compose(t, "start", "houfeng-record-deletion-worker")
	restarted := inspect("houfeng-record-deletion-worker")
	oldStart, _ := time.Parse(time.RFC3339Nano, identity[3])
	newStart, _ := time.Parse(time.RFC3339Nano, restarted[3])
	if restarted[0] != identity[0] || !newStart.After(oldStart) {
		t.Fatal("worker container did not restart with a new process")
	}
	workerAssertIsolation(t, ctx, identity[0], c.f.work, c.image)
	workerWaitParticipant(t, ctx, filepath.Join(c.f.work, "maintenance/backup/deletion-worker"))
	helper("live")
	for service, before := range map[string][]string{"houfeng": center, "houfeng-content-processor": processor} {
		if strings.Join(inspect(service), "|") != strings.Join(before, "|") {
			t.Fatalf("%s changed during worker interruption", service)
		}
	}
	after = c.killFacts(t, operation)
	if !after.Valid || after.Fingerprint != state.Fingerprint || string(after.Links) != string(state.Links) {
		t.Fatal("worker took over before original lease expiry")
	}
	c.assertKillEvents(t, identity[0])
	// Backup refuses external clients before it inspects pending obligations.
	c.closeClassifier()
	c.capture(t, operation)
	if c.snapshot(t, operation) != c.before {
		t.Fatal("refused archive changed crash rollback")
	}
	return restarted
}

// The command contains the owner tuple observed in the blocked transaction,
// before the original worker was killed and the successor took over.
func (c *workerArchiveCut) assertRestoredOldOwnerDenied(t *testing.T, target *ordinaryColdFixture, state workerE2EState, workerPassword string) {
	t.Helper()
	command, err := json.Marshal(struct {
		OperationID            string `json:"operation_id"`
		ReservationID          string `json:"reservation_id"`
		RecordID               string `json:"record_id"`
		FenceEpoch             int64  `json:"fence_epoch"`
		OwnerID                string `json:"owner_id"`
		OwnerGeneration        int64  `json:"owner_generation"`
		ObservedOwnerExpiresAt string `json:"observed_owner_expires_at"`
		OwnerLeaseMicroseconds int64  `json:"owner_lease_microseconds"`
	}{state.Operation, c.reservation, state.Record, c.fence, c.killOwner, c.operationGeneration, c.killExpiry.UTC().Format(time.RFC3339Nano), int64(time.Minute / time.Microsecond)})
	if err != nil {
		t.Fatal("encode captured owner renewal")
	}
	centers := strings.Fields(string(target.compose(t, "ps", "--quiet", "houfeng")))
	if len(centers) != 1 {
		t.Fatal("expected one restored Center for worker renewal")
	}
	// The issuer replay immediately before this probe staged the same test binary.
	coldCommand(t, c.f.ctx, "/usr/bin/docker", "exec", "--user", "10001:10001",
		"--env", "HOUFENG_WORKER_OLD_RENEWAL="+string(command),
		"--env", "HOUFENG_WORKER_E2E_PASSWORD="+workerPassword,
		centers[0], "/tmp/worker-e2e.test", "-test.run=^TestWorkerRestoredOldOwnerHelper$", "-test.timeout=3m")
	t.Log("verified restored worker rejected the captured pre-kill owner renewal")
}

// TestWorkerRestoredOldOwnerHelper executes as the restricted worker login
// against the restored database, using the restored Center's published launch.
func TestWorkerRestoredOldOwnerHelper(t *testing.T) {
	command := os.Getenv("HOUFENG_WORKER_OLD_RENEWAL")
	if command == "" {
		t.Skip("isolated restored worker helper")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	binding, digest, err := recordbirth.ReadPublishedLaunchBinding("/run/houfeng/records-authority/birth-launch.json", "center")
	if err != nil || binding.BirthInstalled || binding.SourceGeneration != 0 {
		t.Fatal("invalid restored Center launch")
	}
	password, err := os.ReadFile("/run/secrets/houfeng_runtime_password")
	if err != nil {
		t.Fatal("read restored runtime secret")
	}
	endpoint := &url.URL{Scheme: "postgres", User: url.UserPassword("houfeng_runtime", strings.TrimSpace(string(password))), Host: "db:5432", Path: "houfeng", RawQuery: "sslmode=disable"}
	dsn, err := recordbirth.WithRuntimeLaunch(endpoint.String(), digest)
	if err != nil {
		t.Fatal("bind restored runtime launch")
	}
	runtimePool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("open restored runtime pool")
	}
	defer runtimePool.Close()
	if err := storemigrate.AdmitOrdinaryComposeC89Runtime(ctx, runtimePool); err != nil {
		t.Fatal("restored runtime admission failed")
	}
	if err := recordbirth.VerifyRuntimeLaunch(ctx, runtimePool, nil, binding); err != nil {
		t.Fatal("restored runtime launch verification failed")
	}
	endpoint.User = url.UserPassword("houfeng_record_deletion_worker", os.Getenv("HOUFENG_WORKER_E2E_PASSWORD"))
	dsn, err = recordbirth.WithRuntimeLaunch(endpoint.String(), digest)
	if err != nil {
		t.Fatal("bind restored worker launch")
	}
	workerPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("open restored worker pool")
	}
	defer workerPool.Close()
	if err := storemigrate.AdmitOrdinaryComposeC89DeletionWorker(ctx, workerPool); err != nil {
		t.Fatal("restored worker admission failed")
	}
	_, err = workerPool.Exec(ctx, `select * from public.record_deletion_renew_v2($1)`, []byte(command))
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" || pgErr.Message != "deletion owner lease lost" {
		t.Fatalf("captured owner renewal did not fail with lease lost: %v", err)
	}
}

func (c *workerArchiveCut) assertKillEvents(t *testing.T, id string) {
	t.Helper()
	until := time.Now()
	data := coldCommand(t, c.f.ctx, "/usr/bin/docker", "events", "--since", c.killSince.Format(time.RFC3339Nano), "--until", until.Format(time.RFC3339Nano), "--filter", "container="+id, "--format", "{{json .}}")
	var evidence strings.Builder
	kill, die, start := false, false, false
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var event struct {
			Action   string `json:"Action"`
			TimeNano int64  `json:"timeNano"`
			Actor    struct {
				ID         string            `json:"ID"`
				Attributes map[string]string `json:"Attributes"`
			} `json:"Actor"`
		}
		if json.Unmarshal([]byte(line), &event) != nil || event.Actor.ID != id {
			t.Fatal("invalid container interruption event")
		}
		signal, code := event.Actor.Attributes["signal"], event.Actor.Attributes["exitCode"]
		switch event.Action {
		case "kill":
			if kill || die || start || (signal != "9" && signal != "SIGKILL") {
				t.Fatal("unexpected worker kill event")
			}
			kill = true
		case "die":
			if !kill || die || start || code != "137" {
				t.Fatal("unexpected worker death event")
			}
			die = true
		case "start":
			if !die || start {
				t.Fatal("worker started before the forced death")
			}
			start = true
		default:
			continue
		}
		fmt.Fprintf(&evidence, "%s|%d|%s|%s|%s\n", id, event.TimeNano, event.Action, signal, code)
	}
	if !kill || !die || !start {
		t.Fatal("incomplete ordered worker interruption events")
	}
	coldWrite(t, filepath.Join("/root/fixture-evidence", "worker-kill-events.log"), []byte(evidence.String()), 0600)
}

func (c *workerArchiveCut) assertKillTakeover(t *testing.T, operation string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) && c.f.ctx.Err() == nil {
		var blocked bool
		if err := c.classifierPool.QueryRow(c.f.ctx, `select exists(select 1 from pg_locks where locktype='advisory' and classid=1213154899 and objid=987654321 and not granted)`).Scan(&blocked); err != nil {
			t.Fatal("inspect successor finish barrier")
		}
		if blocked {
			var valid bool
			var links string
			err := c.classifierPool.QueryRow(c.f.ctx, `select p.operation_state='online_purging' and p.reservation_id=$2 and r.fence_epoch=$3 and p.owner_generation=$4+1 and p.updated_at >= $5 and (p.owner_id,p.owner_generation,p.owner_expires_at)=(r.owner_id,r.owner_generation,r.owner_expires_at) and (p.owner_id,p.owner_generation,p.owner_expires_at)=(f.owner_id,f.owner_generation,f.expires_at), (select jsonb_agg(jsonb_build_array(l.obligation_id,l.seal_obligation) order by l.obligation_id)::text from public.local_blob_gc_obligations l where l.deletion_id=$6) from public.record_purge_operations p join public.deletion_reservations r on r.reservation_id=p.reservation_id join public.deletion_fence_leases f on (f.project_id,f.object_kind,f.object_id)=(r.project_id,r.object_kind,r.object_id) where p.operation_id=$1`, operation, c.reservation, c.fence, c.operationGeneration, c.killExpiry, c.deletion).Scan(&valid, &links)
			if err != nil || !valid || links != c.killLinks {
				t.Fatal("successor did not preserve the original lease binding and sealed obligations")
			}
			var logical, reserved, physical int64
			if err := c.classifierPool.QueryRow(c.f.ctx, `select logical_bytes,reserved_bytes,physical_bytes from public.attachment_quota_accounts where project_id='default'`).Scan(&logical, &reserved, &physical); err != nil || logical != c.killLogical || reserved != c.killReserved || physical != c.quota-c.totalSize {
				t.Fatal("successor changed logical or reserved quota or settled physical quota incorrectly")
			}
			t.Logf("verified takeover generation %d -> %d; quota logical=%d reserved=%d physical=%d", c.operationGeneration, c.operationGeneration+1, logical, reserved, physical)
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("restarted worker did not reach the successor finish barrier")
}
