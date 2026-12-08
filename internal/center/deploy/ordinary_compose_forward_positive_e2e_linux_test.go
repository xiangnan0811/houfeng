//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/attachments"
	"houfeng/internal/center/ids"
	"houfeng/internal/center/recordbirth"
)

type recoveryForwardLedgerRow struct {
	Name      string `json:"name"`
	Checksum  string `json:"checksum"`
	AppliedAt string `json:"applied_at"`
}

type recoveryForwardManifest struct {
	Revision        int64  `json:"revision"`
	Digest          string `json:"digest"`
	Previous        string `json:"previous"`
	Migrations      string `json:"migrations"`
	MigrationDigest string `json:"migration_digest"`
}

type recoveryForwardLaunch struct {
	Revision  int64          `json:"revision"`
	Opened    bool           `json:"opened"`
	Manifest  string         `json:"manifest"`
	Runtime   string         `json:"runtime"`
	Worker    string         `json:"worker"`
	Center    map[string]any `json:"center"`
	Processor map[string]any `json:"processor"`
}

type recoveryForwardSnapshot struct {
	Ledger          []recoveryForwardLedgerRow `json:"ledger"`
	Manifests       []json.RawMessage          `json:"manifests"`
	Head            recoveryForwardManifest    `json:"head"`
	Launch          recoveryForwardLaunch      `json:"launch"`
	Transition      json.RawMessage            `json:"transition"`
	TransitionValid bool                       `json:"transition_valid"`
	C82             json.RawMessage            `json:"c82"`
	C83             json.RawMessage            `json:"c83"`
	C84             map[string]any             `json:"c84"`
	Namespaces      []struct {
		ID      string `json:"id"`
		Current string `json:"current"`
	} `json:"namespaces"`
	Incarnations []json.RawMessage `json:"incarnations"`
}

type recoveryForwardProof struct {
	source recoveryForwardSnapshot
}

func recoveryForwardRead(t *testing.T, ctx context.Context, f *ordinaryColdFixture, successor bool) recoveryForwardSnapshot {
	t.Helper()
	c84 := "null"
	if successor {
		c84 = `(select to_jsonb(b) from record_platform_internal.compose_membership_c84_binding b where b.singleton)`
	}
	query := `select jsonb_build_object(
		'ledger', (select coalesce(jsonb_agg(to_jsonb(m) order by m.name collate "C"), '[]'::jsonb) from public.schema_migrations m),
		'manifests', (select coalesce(jsonb_agg(to_jsonb(m) order by m.manifest_revision), '[]'::jsonb) from public.app_acl_manifest_revisions m),
		'head', (select jsonb_build_object('revision',m.manifest_revision,'digest',encode(m.manifest_digest,'hex'),
			'previous',encode(m.previous_manifest_digest,'hex'),'migrations',encode(m.canonical_migration_set,'hex'),
			'migration_digest',encode(m.sorted_migration_set_digest,'hex'))
			from public.app_acl_manifest_head h join public.app_acl_manifest_revisions m
			on (m.manifest_revision,m.manifest_digest)=(h.manifest_revision,h.manifest_digest) where h.singleton),
		'launch', (select jsonb_build_object('revision',l.revision,'opened',l.opened,'manifest',encode(l.manifest_digest,'hex'),
			'runtime',l.runtime_principal,'worker',l.worker_principal,
			'center',convert_from(l.center_binding,'UTF8')::jsonb,'processor',convert_from(l.processor_binding,'UTF8')::jsonb)
			from record_platform_internal.record_birth_launch_state l where l.singleton),
		'transition', (select to_jsonb(s) from record_platform_internal.compose_membership_transition s where s.singleton),
		'transition_valid', (select coalesce(octet_length(s.activation_command)=532 and octet_length(s.rotation_command)=508 and s.rotation_receipt=record_platform_internal.record_platform_projection_cas_receipt_v1(s.rotation_command),false) from record_platform_internal.compose_membership_transition s where s.singleton),
		'c82', (select to_jsonb(b) from record_platform_internal.compose_membership_c82_binding b where b.singleton),
		'c83', (select to_jsonb(b) from record_platform_internal.compose_membership_c83_binding b where b.singleton),
		'c84', ` + c84 + `,
		'namespaces', (select coalesce(jsonb_agg(jsonb_build_object('id',n.namespace_id,'current',n.current_incarnation_id) order by n.namespace_id), '[]'::jsonb) from public.local_blob_namespaces n),
		'incarnations', (select coalesce(jsonb_agg(to_jsonb(i) order by i.namespace_id,i.incarnation_id), '[]'::jsonb) from public.local_blob_namespace_incarnations i)
	)::text`
	var snapshot recoveryForwardSnapshot
	if err := json.Unmarshal(recoveryFixtureSQL(t, ctx, recoveryDatabase(t, f), query), &snapshot); err != nil {
		t.Fatalf("decode forward restore proof: %v", err)
	}
	return snapshot
}

func recoveryForwardCanonicalLedger(t *testing.T, rows []recoveryForwardLedgerRow) []byte {
	t.Helper()
	result := []byte("HOUFENG-APP-MIGRATION-SET-V1")
	for _, row := range rows {
		checksum, err := hex.DecodeString(row.Checksum)
		if err != nil || len(checksum) != 32 || row.Name == "" {
			t.Fatalf("invalid migration ledger entry %q", row.Name)
		}
		result = binary.BigEndian.AppendUint32(result, uint32(len(row.Name)))
		result = append(result, row.Name...)
		result = append(result, checksum...)
	}
	return result
}

func recoveryForwardAssertSnapshot(t *testing.T, snapshot recoveryForwardSnapshot, terminal string) {
	t.Helper()
	if len(snapshot.Ledger) == 0 || snapshot.Ledger[len(snapshot.Ledger)-1].Name != terminal || len(snapshot.Manifests) == 0 || snapshot.Head.Revision != int64(len(snapshot.Manifests)) || snapshot.Head.Digest == "" {
		t.Fatal("forward restore proof has an invalid ledger or manifest head")
	}
	canonical, err := hex.DecodeString(snapshot.Head.Migrations)
	if err != nil || !bytes.Equal(canonical, recoveryForwardCanonicalLedger(t, snapshot.Ledger)) {
		t.Fatal("manifest migration set does not match recorded ledger")
	}
	digest := sha256.Sum256(canonical)
	if hex.EncodeToString(digest[:]) != snapshot.Head.MigrationDigest {
		t.Fatal("manifest migration digest differs from its recorded migration set")
	}
	if !snapshot.Launch.Opened || snapshot.Launch.Revision <= 0 || snapshot.Launch.Manifest != snapshot.Head.Digest || snapshot.Launch.Runtime == "" || snapshot.Launch.Worker == "" || snapshot.Launch.Center == nil || snapshot.Launch.Processor == nil {
		t.Fatal("forward restore proof has an invalid launch registry")
	}
	if len(snapshot.Transition) == 0 || string(snapshot.Transition) == "null" || !snapshot.TransitionValid || len(snapshot.Namespaces) != 1 || snapshot.Namespaces[0].ID == "" || snapshot.Namespaces[0].Current == "" {
		t.Fatal("forward restore proof lacks its signed transition or namespace")
	}
}

func recoveryForwardAssertExecutables(t *testing.T, ctx context.Context, f *ordinaryColdFixture, launch recoveryForwardLaunch) {
	t.Helper()
	for _, entry := range []struct {
		service string
		binding map[string]any
	}{
		{"houfeng", launch.Center}, {"houfeng-content-processor", launch.Processor},
	} {
		ids := strings.Fields(string(f.compose(t, "ps", "--quiet", entry.service)))
		if len(ids) != 1 {
			t.Fatalf("expected one running %s", entry.service)
		}
		pidText := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.State.Pid}}", ids[0])))
		pid, err := strconv.Atoi(pidText)
		if err != nil || pid <= 0 {
			t.Fatalf("missing live %s process", entry.service)
		}
		digest, err := recordbirth.DigestExecutable(fmt.Sprintf("/proc/%d/exe", pid))
		if err != nil || entry.binding["binary_digest"] != hex.EncodeToString(digest[:]) {
			t.Fatalf("%s registered binary differs from the running executable", entry.service)
		}
	}
}

func recoveryCaptureForwardProof(t *testing.T, ctx context.Context, source *ordinaryColdFixture) recoveryForwardProof {
	t.Helper()
	snapshot := recoveryForwardRead(t, ctx, source, false)
	recoveryForwardAssertSnapshot(t, snapshot, "0083_compose_local_restore.sql")
	recoveryForwardAssertExecutables(t, ctx, source, snapshot.Launch)
	return recoveryForwardProof{source: snapshot}
}

func (p recoveryForwardProof) assertRestored(t *testing.T, ctx context.Context, target *ordinaryColdFixture) {
	t.Helper()
	before := p.source
	after := recoveryForwardRead(t, ctx, target, true)
	recoveryForwardAssertSnapshot(t, after, "0084_compose_source_membership.sql")
	recoveryForwardAssertExecutables(t, ctx, target, after.Launch)
	if len(after.Ledger) != len(before.Ledger)+1 || !reflect.DeepEqual(before.Ledger, after.Ledger[:len(before.Ledger)]) {
		t.Fatal("restored migration ledger did not preserve the exact C83 chain and append 0084")
	}
	if len(after.Manifests) != len(before.Manifests)+1 || !reflect.DeepEqual(before.Manifests, after.Manifests[:len(before.Manifests)]) || after.Head.Revision != before.Head.Revision+1 || after.Head.Previous != before.Head.Digest {
		t.Fatal("restored manifest history did not append the exact C83 successor")
	}
	if !bytes.Equal(before.Transition, after.Transition) || !bytes.Equal(before.C82, after.C82) || !bytes.Equal(before.C83, after.C83) {
		t.Fatal("restored signed transition or prior carry bindings changed")
	}
	var transition map[string]any
	if err := json.Unmarshal(before.Transition, &transition); err != nil {
		t.Fatalf("decode signed transition: %v", err)
	}
	wantBinding := map[string]string{
		"original_manifest":      fmt.Sprint(transition["manifest_digest"]),
		"original_migrations":    fmt.Sprint(transition["migration_set_digest"]),
		"predecessor_manifest":   `\x` + before.Head.Digest,
		"predecessor_migrations": `\x` + before.Head.MigrationDigest,
		"current_manifest":       `\x` + after.Head.Digest,
		"current_migrations":     `\x` + after.Head.MigrationDigest,
	}
	for key, want := range wantBinding {
		if want == "<nil>" || after.C84[key] != want {
			t.Fatalf("restored C84 carry binding %s differs from the recorded transition", key)
		}
	}
	if after.Launch.Revision != before.Launch.Revision+1 || after.Launch.Runtime != before.Launch.Runtime || after.Launch.Worker != before.Launch.Worker {
		t.Fatal("restored launch registry revision or principals differ")
	}
	for _, pair := range []struct {
		name     string
		old, new map[string]any
	}{
		{"center", before.Launch.Center, after.Launch.Center}, {"processor", before.Launch.Processor, after.Launch.Processor},
	} {
		oldDigest, oldOK := pair.old["binary_digest"].(string)
		newDigest, newOK := pair.new["binary_digest"].(string)
		if !oldOK || !newOK || len(oldDigest) != 64 || len(newDigest) != 64 {
			t.Fatalf("restored %s launch has an invalid binary identity", pair.name)
		}
		oldRest, newRest := make(map[string]any), make(map[string]any)
		for key, value := range pair.old {
			if key != "binary_digest" {
				oldRest[key] = value
			}
		}
		for key, value := range pair.new {
			if key != "binary_digest" {
				newRest[key] = value
			}
		}
		if !reflect.DeepEqual(oldRest, newRest) {
			t.Fatalf("restored %s launch changed its nonbinary identity", pair.name)
		}
	}
	if after.Namespaces[0].ID != before.Namespaces[0].ID || after.Namespaces[0].Current == before.Namespaces[0].Current || len(after.Incarnations) != len(before.Incarnations)+1 {
		t.Fatal("restored namespace did not retain its identity and create one new incarnation")
	}
	remaining := make(map[string]int, len(after.Incarnations))
	for _, row := range after.Incarnations {
		remaining[string(row)]++
	}
	for _, row := range before.Incarnations {
		if remaining[string(row)] == 0 {
			t.Fatal("restored namespace lost a recorded incarnation")
		}
		remaining[string(row)]--
	}
	var added map[string]any
	for row, count := range remaining {
		if count == 0 {
			continue
		}
		if count != 1 || added != nil || json.Unmarshal([]byte(row), &added) != nil {
			t.Fatal("restored namespace has unexpected incarnation rows")
		}
	}
	if added == nil || added["namespace_id"] != after.Namespaces[0].ID || added["incarnation_id"] != after.Namespaces[0].Current || strings.TrimSpace(after.Namespaces[0].Current) == "" {
		t.Fatal("new namespace incarnation is not the active restored incarnation")
	}
}

type recoveryPendingTask struct {
	id, namespace, incarnation, key string
	content                         []byte
	obligations                     []string
	physicalBefore                  int64
	settled                         recoveryPendingState
}

type recoveryPendingState struct {
	Count            int                          `json:"count"`
	KeyCount         int                          `json:"key_count"`
	Current          string                       `json:"current"`
	Task             attachments.LocalCleanupTask `json:"task"`
	TaskDocument     json.RawMessage              `json:"task_document"`
	Links            []string                     `json:"links"`
	LinkDocuments    json.RawMessage              `json:"link_documents"`
	ObjectCount      int                          `json:"object_count"`
	Physical         *int64                       `json:"physical"`
	LaterCount       int                          `json:"later_count"`
	LaterCompleted   int                          `json:"later_completed"`
	LaterObjectCount int                          `json:"later_object_count"`
}

// The caller holds one shared effects lock while the real backup owns intent.
// Wait until every other effects lock has drained before issuing the selected
// cleanup command; the closed intent prevents a worker from reacquiring one.
func recoveryWaitForEffectsDrain(t *testing.T, ctx context.Context, source *ordinaryColdFixture, effect *os.File) {
	t.Helper()
	dir := filepath.Join(source.work, "maintenance", "backup")
	intent, err := os.Open(filepath.Join(dir, "intent"))
	if err != nil {
		t.Fatal(err)
	}
	defer intent.Close()
	// Btrfs subvolumes can report a different stat device for this inode than
	// the kernel lock table. Obtain the lock table's key from the exact FD.
	info, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", effect.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	var lockKey string
	for _, line := range strings.Split(string(info), "\n") {
		detail, ok := strings.CutPrefix(line, "lock:")
		if !ok {
			continue
		}
		fields := strings.Fields(detail)
		if len(fields) >= 8 && fields[1] == "FLOCK" && fields[3] == "READ" {
			lockKey = fields[5]
			break
		}
	}
	if lockKey == "" {
		t.Fatal("fixture does not hold its shared effects lock")
	}
	deadline := time.Now().Add(12 * time.Second)
	for {
		err := unix.Flock(int(intent.Fd()), unix.LOCK_SH|unix.LOCK_NB)
		if err == nil {
			_ = unix.Flock(int(intent.Fd()), unix.LOCK_UN)
			t.Fatal("backup intent is not exclusively held")
		}
		if err != unix.EWOULDBLOCK {
			t.Fatalf("inspect backup intent: %v", err)
		}
		locks, err := os.ReadFile("/proc/locks")
		if err != nil {
			t.Fatal(err)
		}
		own, other := 0, 0
		for _, line := range strings.Split(string(locks), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 8 || fields[1] == "->" || fields[1] != "FLOCK" {
				continue
			}
			if fields[5] != lockKey {
				continue
			}
			pid, err := strconv.Atoi(fields[4])
			if err != nil {
				t.Fatal("invalid effects lock owner")
			}
			if pid == os.Getpid() && fields[3] == "READ" {
				own++
			} else {
				other++
			}
		}
		if own == 1 && other == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("backup effects did not drain: fixture=%d other=%d", own, other)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func recoveryPreparePendingTask(t *testing.T, ctx context.Context, source *ordinaryColdFixture, blobKey string, effect *os.File) recoveryPendingTask {
	t.Helper()
	if len(blobKey) != 71 || !strings.HasPrefix(blobKey, "sha256/") {
		t.Fatal("invalid pending cleanup key")
	}
	if decoded, err := hex.DecodeString(blobKey[7:]); err != nil || len(decoded) != 32 || strings.ToLower(blobKey) != blobKey {
		t.Fatal("invalid pending cleanup digest")
	}
	recoveryWaitForEffectsDrain(t, ctx, source, effect)
	db := recoveryDatabase(t, source)
	var object struct {
		Namespace   string `json:"namespace"`
		Incarnation string `json:"incarnation"`
		Version     string `json:"version"`
		Size        int64  `json:"size"`
		Referenced  bool   `json:"referenced"`
	}
	query := `select jsonb_build_object('namespace',n.namespace_id,'incarnation',n.current_incarnation_id,
		'version',b.object_version,'size',b.size_bytes,
		'referenced',record_platform_internal.local_blob_key_referenced(n.namespace_id,b.blob_key))::text
		from public.blob_objects b join public.local_blob_namespaces n using(namespace_id)
		where b.blob_key='` + blobKey + `' and b.backend_kind='local' and n.admission_state='active'`
	if err := json.Unmarshal(recoveryFixtureSQL(t, ctx, db, query), &object); err != nil || object.Namespace == "" || object.Incarnation == "" || object.Version == "" || object.Size <= 0 || object.Referenced {
		t.Fatal("released fixture object is unavailable or still referenced")
	}
	content, err := os.ReadFile(filepath.Join(source.work, "data", "attachments", blobKey))
	if err != nil || int64(len(content)) != object.Size || fmt.Sprintf("sha256/%x", sha256.Sum256(content)) != blobKey {
		t.Fatal("released fixture object bytes differ from its recorded identity")
	}
	id, err := ids.New("bgd")
	if err != nil {
		t.Fatal(err)
	}
	request := attachments.LocalCleanupPreparation{DeletionID: id, NamespaceID: object.Namespace, IncarnationID: object.Incarnation, Key: blobKey, ExpectedVersion: &object.Version}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	_, launchDigest, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(source.work, "data", "center-config", composeCenterBirthLaunchFile), "center")
	if err != nil {
		t.Fatal("cannot read measured center launch")
	}
	password, err := os.ReadFile(filepath.Join(source.work, "data", "secrets", "db-init", "houfeng_runtime_password"))
	if err != nil || len(password) == 0 {
		t.Fatal("cannot read runtime credential")
	}
	command := `select to_jsonb(g)::text from public.local_blob_gc_prepare(decode('` + hex.EncodeToString(body) + `','hex')) g`
	result := coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", "--env", "PGPASSWORD="+string(password), "--env", "PGOPTIONS=-c houfeng.birth_launch_digest="+hex.EncodeToString(launchDigest[:]), db,
		"psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1", "-U", "houfeng_runtime", "-d", "houfeng", "-c", command)
	var task attachments.LocalCleanupTask
	if err := json.Unmarshal(result, &task); err != nil || task.ID != id || task.NamespaceID != object.Namespace || task.IncarnationID != object.Incarnation || task.Key != blobKey || task.State != "pending" || task.OwnerID != nil || task.Generation != nil || task.ExpiresAt != nil || task.DispatchID != nil || task.FinalIdentityBound || task.OperationID != nil {
		t.Fatal("ordinary cleanup did not prepare an ownerless, unbound pending task")
	}
	var obligations []string
	links := `select coalesce(jsonb_agg(l.obligation_id order by l.obligation_id),'[]'::jsonb)::text from public.local_blob_gc_obligations l join public.record_write_obligations o using(obligation_id) where l.deletion_id='` + id + `' and l.seal_obligation and o.cleanup_completed_at is null and o.quota_settled_at is null`
	if err := json.Unmarshal(recoveryFixtureSQL(t, ctx, db, links), &obligations); err != nil || len(obligations) == 0 {
		t.Fatal("pending task has no unsettled real write obligations")
	}
	physical, err := strconv.ParseInt(strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, `select physical_bytes from public.attachment_quota_accounts where project_id='default'`))), 10, 64)
	if err != nil || physical < int64(len(content)) {
		t.Fatal("cannot capture physical quota for the pending object under the backup freeze")
	}
	return recoveryPendingTask{id: id, namespace: object.Namespace, incarnation: object.Incarnation, key: blobKey, content: content, obligations: obligations, physicalBefore: physical}
}

// Read quota, task, and obligations in one database snapshot. The optional
// later key ties the second measurement to a distinct completed worker task.
func (p *recoveryPendingTask) readState(t *testing.T, ctx context.Context, target *ordinaryColdFixture, laterKey string, laterSize int) recoveryPendingState {
	t.Helper()
	db := recoveryDatabase(t, target)
	query := `select jsonb_build_object(
		'count',(select count(*) from public.blob_gc_deletions where deletion_id='` + p.id + `'),
		'key_count',(select count(*) from public.blob_gc_deletions where namespace_id='` + p.namespace + `' and blob_key='` + p.key + `'),
		'current',(select current_incarnation_id::text from public.local_blob_namespaces where namespace_id='` + p.namespace + `'),
		'task',(select to_jsonb(g) from public.blob_gc_deletions g where deletion_id='` + p.id + `'),
		'task_document',(select to_jsonb(g) from public.blob_gc_deletions g where deletion_id='` + p.id + `'),
		'links',(select coalesce(jsonb_agg(l.obligation_id order by l.obligation_id),'[]'::jsonb) from public.local_blob_gc_obligations l join public.record_write_obligations o using(obligation_id) join public.blob_gc_deletions g using(deletion_id) where l.deletion_id='` + p.id + `' and l.seal_obligation and o.cleanup_outcome='deleted' and o.quota_settled_at is not null and o.cleanup_completed_at is not null and o.cleanup_receipt=g.receipt_digest),
		'link_documents',(select coalesce(jsonb_agg(jsonb_build_object('link',to_jsonb(l),'obligation',to_jsonb(o)) order by l.obligation_id),'[]'::jsonb) from public.local_blob_gc_obligations l join public.record_write_obligations o using(obligation_id) where l.deletion_id='` + p.id + `'),
		'object_count',(select count(*) from public.blob_objects where namespace_id='` + p.namespace + `' and blob_key='` + p.key + `'),
		'physical',(select physical_bytes from public.attachment_quota_accounts where project_id='default'),
		'later_count',(select count(*) from public.blob_gc_deletions where namespace_id='` + p.namespace + `' and blob_key='` + laterKey + `'),
		'later_completed',(select count(*) from public.blob_gc_deletions g where g.namespace_id='` + p.namespace + `' and g.blob_key='` + laterKey + `' and g.deletion_id<>'` + p.id + `' and g.deletion_state='completed' and g.physical_delete_result='deleted' and g.final_was_present and g.size_bytes=` + strconv.Itoa(laterSize) + ` and g.receipt_digest is not null and exists(select 1 from public.local_blob_gc_obligations l join public.record_write_obligations o using(obligation_id) where l.deletion_id=g.deletion_id and l.seal_obligation and o.cleanup_outcome='deleted' and o.quota_settled_at is not null and o.cleanup_completed_at is not null and o.cleanup_receipt=g.receipt_digest)),
		'later_object_count',(select count(*) from public.blob_objects where namespace_id='` + p.namespace + `' and blob_key='` + laterKey + `'))::text`
	var result recoveryPendingState
	if err := json.Unmarshal(recoveryFixtureSQL(t, ctx, db, query), &result); err != nil {
		t.Fatalf("decode restored pending task: %v", err)
	}
	return result
}

func (p *recoveryPendingTask) assertRestoredPending(t *testing.T, ctx context.Context, target *ordinaryColdFixture) {
	t.Helper()
	result := p.readState(t, ctx, target, "", 0)
	if result.Count != 1 || result.Task.ID != p.id || result.Task.State != "pending" || result.Task.OwnerID != nil || result.Task.ReceiptDigest != nil || result.ObjectCount != 1 {
		t.Fatal("restored database did not preserve the pending task before the worker started")
	}
	if result.Physical == nil || *result.Physical != p.physicalBefore {
		t.Fatalf("restored physical quota differs from the archived %d bytes before cleanup", p.physicalBefore)
	}
	if !bytes.Equal(coldSuccessorRead(t, filepath.Join(target.work, "data", "attachments", p.key)), p.content) {
		t.Fatal("restored pending object differs from the archived bytes")
	}
}

func (p *recoveryPendingTask) assertSettled(t *testing.T, ctx context.Context, target *ordinaryColdFixture) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		result := p.readState(t, ctx, target, "", 0)
		if result.Count != 1 || result.KeyCount != 1 || result.Current == "" || result.Current == p.incarnation || result.Task.ID != p.id || result.Task.NamespaceID != p.namespace || result.Task.IncarnationID != result.Current || result.Task.Key != p.key {
			t.Fatal("restored pending task identity or incarnation changed")
		}
		if result.Task.State == "completed" {
			if result.Task.Outcome == nil || *result.Task.Outcome != "deleted" || result.Task.ReceiptDigest == nil || result.Task.FinalWasPresent == nil || !*result.Task.FinalWasPresent || result.Task.Size == nil || *result.Task.Size != int64(len(p.content)) || result.ObjectCount != 0 || !reflect.DeepEqual(result.Links, p.obligations) {
				t.Fatal("restored cleanup did not delete the original bytes and settle each captured quota receipt once")
			}
			if result.Physical == nil {
				t.Fatal("restored physical quota account is missing")
			}
			if *result.Physical != p.physicalBefore-int64(len(p.content)) {
				t.Fatalf("restored cleanup physical quota: before=%d after=%d expected=%d", p.physicalBefore, *result.Physical, p.physicalBefore-int64(len(p.content)))
			}
			if _, err := os.Lstat(filepath.Join(target.work, "data", "attachments", p.key)); !os.IsNotExist(err) {
				t.Fatal("restored pending object bytes remain on disk")
			}
			p.settled = result
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("restored pending task did not settle: state=%s", result.Task.State)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func (p *recoveryPendingTask) assertSubsequentSettled(t *testing.T, ctx context.Context, target *ordinaryColdFixture, laterKey string, laterContent []byte) {
	t.Helper()
	if p.settled.Physical == nil || laterKey == p.key || laterKey != fmt.Sprintf("sha256/%x", sha256.Sum256(laterContent)) {
		t.Fatal("missing first quota measurement or distinct subsequent object")
	}
	result := p.readState(t, ctx, target, laterKey, len(laterContent))
	if result.LaterCount != 1 || result.LaterCompleted != 1 || result.LaterObjectCount != 0 {
		t.Fatal("subsequent worker did not settle exactly one distinct physical deletion")
	}
	if result.Count != 1 || result.KeyCount != 1 || result.ObjectCount != 0 || !bytes.Equal(result.TaskDocument, p.settled.TaskDocument) || !bytes.Equal(result.LinkDocuments, p.settled.LinkDocuments) {
		t.Fatal("subsequent worker changed the original task receipt or obligations")
	}
	want := *p.settled.Physical - int64(len(laterContent))
	if result.Physical == nil {
		t.Fatal("physical quota account is missing after subsequent cleanup")
	}
	if *result.Physical != want {
		t.Fatalf("subsequent cleanup physical quota: before=%d after=%d expected=%d", *p.settled.Physical, *result.Physical, want)
	}
	t.Logf("physical quota: archive=%d bytes, after restored task=%d bytes, after distinct later task=%d bytes; original task and obligation receipts unchanged", p.physicalBefore, *p.settled.Physical, *result.Physical)
}
