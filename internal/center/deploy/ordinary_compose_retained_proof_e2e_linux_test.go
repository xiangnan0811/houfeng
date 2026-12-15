//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type recoveryRetainedProof struct {
	state    workerE2EState
	draft    string
	sibling  string
	content  []byte
	body     string
	key      string
	keys     []string
	bytes    int64
	snapshot string
	proof    string
	owner    string
}

// The first publication owns the physical version; the same bytes in a second
// draft keep the version referenced until that draft is discarded after restore.
func recoveryPrepareRetainedProof(t *testing.T, ctx context.Context, source *ordinaryColdFixture, db, subject, workerPassword string) recoveryRetainedProof {
	t.Helper()
	marker := coldRandom(t, 16)
	body := "# Retained deletion fixture " + marker
	record, _, content := recoveryCreateRecordWithContentLabel(t, source, subject, body, "retained-first-"+marker, "retained-content-"+marker, true)
	draft, sibling, siblingContent := recoveryCreateRecordWithContentLabel(t, source, subject, "# Retained sibling "+marker, "retained-sibling-"+marker, "retained-content-"+marker, false)
	if record == draft || !bytes.Equal(content, siblingContent) {
		t.Fatal("shared fixture did not create distinct records with identical bytes")
	}
	key := fmt.Sprintf("sha256/%x", sha256.Sum256(content))
	physicalBefore := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, `select physical_bytes from public.attachment_quota_accounts where project_id='default'`)))
	if physicalBefore == "" {
		t.Fatal("missing fixture quota")
	}
	actor := coldString(t, coldJSON(t, source.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)), "user_id")
	for _, route := range []string{"permanent-delete-preview", "permanent-delete"} {
		response := source.requestHTTP(t, 503, "POST", "/api/records/"+record+"/"+route, map[string]any{}, nil)
		if coldString(t, coldJSON(t, response), "code") != "deletion_safety_unavailable" || bytes.Contains(response, []byte("drt1_")) {
			t.Fatal("permanent deletion HTTP did not remain closed and redacted")
		}
	}
	centers := strings.Fields(string(source.compose(t, "ps", "--quiet", "houfeng")))
	if len(centers) != 1 {
		t.Fatal("expected one running Center")
	}
	center := centers[0]
	coldCommand(t, ctx, "/usr/bin/docker", "cp", "-a", "/usr/local/libexec/houfeng-fixture/deploy.test", center+":/tmp/worker-e2e.test")
	expectedReceipt := ""
	helper := func(phase string) {
		t.Helper()
		coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "10001:10001", "--env", "HOUFENG_WORKER_E2E_HELPER="+phase, "--env", "HOUFENG_WORKER_E2E_RECORD="+record, "--env", "HOUFENG_WORKER_E2E_ACTOR="+actor, "--env", "HOUFENG_WORKER_E2E_PASSWORD="+workerPassword, "--env", "HOUFENG_WORKER_E2E_RECEIPT="+expectedReceipt, center, "/tmp/worker-e2e.test", "-test.run=^TestWorkerComposeIssuerHelper$", "-test.timeout=3m")
	}
	workerWaitParticipant(t, ctx, filepath.Join(source.work, "maintenance/backup/deletion-worker"))
	helper("issue")
	var state workerE2EState
	raw := coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "10001:10001", center, "cat", "/tmp/houfeng-worker-e2e-state.json")
	if json.Unmarshal(raw, &state) != nil || state.Record != record || state.Token == "" || state.Operation == "" || strings.Trim(state.Operation, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		t.Fatal("invalid issuer state")
	}
	deadline := time.Now().Add(4 * time.Minute)
	var snapshot string
	for time.Now().Before(deadline) && ctx.Err() == nil {
		snapshot = workerSnapshot(t, ctx, db, state.Operation)
		if strings.HasPrefix(snapshot, "online_purged|") {
			break
		}
		time.Sleep(time.Second)
	}
	parts := strings.Split(snapshot, "|")
	if len(parts) != 5 || parts[0] != "online_purged" || parts[1] != "9" || len(parts[3]) != 64 || len(parts[4]) != 32 {
		t.Fatal("worker did not complete the operation with nine receipts")
	}
	expectedReceipt = parts[3]
	recoveryAssertPurgedRecordAbsent(t, ctx, db, state.Record)
	proof := recoveryRetainedDatabaseProof(t, ctx, db, state.Operation, key)
	owner := recoveryRetainedOwnerEvidence(t, ctx, db, state.Operation, key)
	// Age only the draft's still-referenced original and preview. Both can
	// become orphans when the draft is discarded and must settle before backup.
	aged := strings.Split(strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, `begin;
alter table public.blob_objects disable trigger blob_objects_reject_update;
with aged as (update public.blob_objects set created_at=clock_timestamp()-interval '48 hours'
 where exists (select 1 from public.record_attachments a where a.draft_id='`+draft+`' and blob_objects.blob_key in (a.blob_key,a.preview_blob_key))
 returning blob_key,size_bytes) select count(*),coalesce(sum(size_bytes),0),string_agg(blob_key,',' order by blob_key) from aged;
set constraints all immediate;
alter table public.blob_objects enable trigger blob_objects_reject_update;
commit;`))), "|")
	if len(aged) != 3 || (aged[0] != "1" && aged[0] != "2") {
		t.Fatal("could not age the referenced retained draft material")
	}
	releaseBytes, err := strconv.ParseInt(aged[1], 10, 64)
	keys := strings.Split(aged[2], ",")
	if err != nil || releaseBytes < int64(len(content)) || len(keys) != int(aged[0][0]-'0') || !strings.Contains(","+aged[2]+",", ","+key+",") {
		t.Fatal("invalid retained draft material inventory")
	}
	if physicalAfter := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, `select physical_bytes from public.attachment_quota_accounts where project_id='default'`))); physicalAfter != physicalBefore {
		t.Fatal("shared purge changed physical quota")
	}
	if !bytes.Equal(source.requestHTTP(t, 200, "GET", "/api/attachments/"+sibling+"/content", nil, nil), content) {
		t.Fatal("source sibling lost shared bytes")
	}
	if disk, err := os.ReadFile(filepath.Join(source.work, "data/attachments", key)); err != nil || !bytes.Equal(disk, content) {
		t.Fatal("source shared bytes are missing")
	}
	helper("replay")
	recoveryAssertPurgedRecordAbsent(t, ctx, db, state.Record)
	if workerSnapshot(t, ctx, db, state.Operation) != snapshot || recoveryRetainedDatabaseProof(t, ctx, db, state.Operation, key) != proof {
		t.Fatal("terminal replay changed receipts or quota")
	}
	return recoveryRetainedProof{state: state, draft: draft, sibling: sibling, content: content, body: body, key: key, keys: keys, bytes: releaseBytes, snapshot: snapshot, proof: proof, owner: owner}
}

// Verify the purged business data independently of its terminal receipts.
func recoveryAssertPurgedRecordAbsent(t *testing.T, ctx context.Context, db, record string) {
	t.Helper()
	if record == "" || strings.Trim(record, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		t.Fatal("invalid purged record identity")
	}
	query := fmt.Sprintf(`select (select count(*) from public.records where record_id='%s')::text || '|' ||
 (select count(*) from public.record_revisions where record_id='%s')::text || '|' ||
 (select count(*) from public.record_attachments where record_id='%s')::text`, record, record, record)
	if got := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, query))); got != "0|0|0" {
		t.Fatalf("purged record retained business rows: %s", got)
	}
}

// Replay the original issuer state against the restored running Center.
func recoveryReplayRestoredDeletion(t *testing.T, ctx context.Context, target *ordinaryColdFixture, state workerE2EState, workerPassword, receipt string) {
	t.Helper()
	centers := strings.Fields(string(target.compose(t, "ps", "--quiet", "houfeng")))
	if len(centers) != 1 {
		t.Fatal("expected one restored Center")
	}
	statePath := filepath.Join(t.TempDir(), "issuer-state.json")
	raw, err := json.Marshal(state)
	if err != nil || os.WriteFile(statePath, raw, 0600) != nil || os.Chown(statePath, 10001, 10001) != nil {
		t.Fatal("cannot stage original issuer state")
	}
	center := centers[0]
	coldCommand(t, ctx, "/usr/bin/docker", "cp", "-a", "/usr/local/libexec/houfeng-fixture/deploy.test", center+":/tmp/worker-e2e.test")
	coldCommand(t, ctx, "/usr/bin/docker", "cp", "-a", statePath, center+":/tmp/houfeng-worker-e2e-state.json")
	coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "10001:10001", "--env", "HOUFENG_WORKER_E2E_HELPER=replay", "--env", "HOUFENG_WORKER_E2E_PASSWORD="+workerPassword, "--env", "HOUFENG_WORKER_E2E_RECEIPT="+receipt, center, "/tmp/worker-e2e.test", "-test.run=^TestWorkerComposeIssuerHelper$", "-test.timeout=3m")
}

// Check the actual version owner, linked V2 completion receipt, and all quota
// counters. In particular, a retained owner must have no physical settlement.
func recoveryRetainedDatabaseProof(t *testing.T, ctx context.Context, db, operation, key string) string {
	t.Helper()
	query := fmt.Sprintf(`select encode(w.cleanup_receipt,'hex') || '|' || encode(g.receipt_digest,'hex') || '|' || q.logical_bytes || '|' || q.reserved_bytes || '|' || q.physical_bytes || '|' || q.quota_version
from public.blob_objects b
join public.record_write_obligations w on b.object_version='local-v2-'||w.obligation_id and w.namespace_id=b.namespace_id and w.canonical_key=b.blob_key
join public.local_blob_gc_obligations l on l.obligation_id=w.obligation_id and l.seal_obligation
join public.blob_gc_deletions g on g.deletion_id=l.deletion_id
join public.record_purge_operations p on p.operation_id=w.operation_id
join public.attachment_quota_accounts q on q.project_id=w.project_id
where b.blob_key='%s' and w.operation_id='%s' and p.deletion_contract_version=2 and p.operation_state='online_purged'
 and w.cleanup_outcome='retained_referenced' and w.cleanup_completed_at is not null and w.quota_settled_at is null
 and record_platform_internal.record_deletion_completed_obligation_v2(w.obligation_id)
 and g.operation_id=w.operation_id and g.local_contract_version=2 and g.deletion_state='completed'
 and g.physical_delete_result='retained_referenced' and g.receipt_digest=w.cleanup_receipt`, key, operation)
	proof := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, query)))
	parts := strings.Split(proof, "|")
	if len(parts) != 6 || len(parts[0]) != 64 || parts[0] != parts[1] {
		t.Fatal("missing completed operation-bound retained V2 owner receipt and quota")
	}
	return proof
}

// Preserve the complete original owner and sealed deletion rows independently
// of the quota counter, which changes when the successor task collects bytes.
func recoveryRetainedOwnerEvidence(t *testing.T, ctx context.Context, db, operation, key string) string {
	t.Helper()
	query := fmt.Sprintf(`select md5(concat_ws('|',to_jsonb(w)::text,to_jsonb(l)::text,to_jsonb(g)::text))
from public.record_write_obligations w
join public.local_blob_gc_obligations l on l.obligation_id=w.obligation_id and l.seal_obligation
join public.blob_gc_deletions g on g.deletion_id=l.deletion_id
where w.operation_id='%s' and w.canonical_key='%s' and g.operation_id=w.operation_id
 and g.object_version='local-v2-'||w.obligation_id and g.physical_delete_result='retained_referenced'`, operation, key)
	evidence := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, query)))
	if len(evidence) != 32 {
		t.Fatal("missing unique retained physical owner evidence")
	}
	return evidence
}

func (p recoveryRetainedProof) assertRestored(t *testing.T, ctx context.Context, target *ordinaryColdFixture, db string) {
	t.Helper()
	if workerSnapshot(t, ctx, db, p.state.Operation) != p.snapshot || recoveryRetainedDatabaseProof(t, ctx, db, p.state.Operation, p.key) != p.proof || recoveryRetainedOwnerEvidence(t, ctx, db, p.state.Operation, p.key) != p.owner {
		t.Fatal("restored operation receipts or quota differ from source")
	}
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+p.sibling+"/content", nil, nil), p.content) {
		t.Fatal("restored sibling lost shared bytes")
	}
	if disk, err := os.ReadFile(filepath.Join(target.work, "data/attachments", p.key)); err != nil || !bytes.Equal(disk, p.content) {
		t.Fatal("restored shared bytes are missing")
	}
}

func (p recoveryRetainedProof) assertCollected(t *testing.T, ctx context.Context, target *ordinaryColdFixture, db, workerPassword, backup, archive, identityPath, recipient, agentDir string) {
	t.Helper()
	quota := strings.Split(p.proof, "|")
	physicalBefore, err := strconv.ParseInt(quota[4], 10, 64)
	if err != nil || physicalBefore < p.bytes {
		t.Fatal("invalid retained physical quota")
	}
	target.requestHTTP(t, 204, "DELETE", "/api/record-drafts/"+p.draft, nil, nil)
	if strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, `select count(*) from public.record_attachments where attachment_id='`+p.sibling+`'`))) != "0" {
		t.Fatal("discarded retained draft still has an attachment")
	}
	// Require the exact old physical owner, the target's new incarnation and
	// immutable restore provenance, and a verified ordinary completion receipt.
	query := fmt.Sprintf(`select count(*) from public.blob_gc_deletions g
join public.local_blob_gc_obligations l on l.deletion_id=g.deletion_id and not l.seal_obligation
join public.record_write_obligations w on w.obligation_id=l.obligation_id
join public.local_blob_restore_provenance p on (p.namespace_id,p.incarnation_id,p.obligation_id,p.source_incarnation_id,p.canonical_key,p.object_version)=(g.namespace_id,g.incarnation_id,w.obligation_id,w.incarnation_id,w.canonical_key,w.object_version)
join public.local_blob_namespaces n on n.namespace_id=g.namespace_id and n.current_incarnation_id=g.incarnation_id
where w.operation_id='%s' and w.canonical_key='%s' and w.object_version='local-v2-'||w.obligation_id
 and g.blob_key=w.canonical_key and g.object_version=w.object_version and g.size_bytes=%d
 and g.incarnation_id<>w.incarnation_id and g.operation_id is null and g.purge_mode='ordinary'
 and g.local_contract_version=2 and g.deletion_state='completed' and g.physical_delete_result='deleted'
 and g.final_identity_bound and g.final_was_present and g.inventory_digest is not null and g.completion_command is not null
 and g.receipt_digest=record_platform_internal.digest(convert_to('HOUFENG-LOCAL-GC-V2','UTF8')||g.completion_command,'sha256')
 and (convert_from(g.completion_command,'UTF8')::jsonb)->>'deletion_id'=g.deletion_id
 and (convert_from(g.completion_command,'UTF8')::jsonb)->>'inventory_digest'=encode(g.inventory_digest,'hex')
 and (convert_from(g.completion_command,'UTF8')::jsonb)->>'outcome'=g.physical_delete_result`, p.state.Operation, p.key, len(p.content))
	keyList := "'" + strings.Join(p.keys, "','") + "'"
	remainingQuery := `select count(*) from public.blob_objects where blob_key in (` + keyList + `)`
	deadline := time.Now().Add(90 * time.Second)
	for {
		completed := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, query)))
		remaining := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, remainingQuery)))
		if completed == "1" && remaining == "0" {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			t.Fatalf("ordinary processor did not collect restored retained material: matched=%s remaining=%s", completed, remaining)
		}
		time.Sleep(time.Second)
	}
	// Exercise the real restored owner and both of its completed tasks without
	// mutating durable evidence. Each altered task is only a composite value.
	negative := fmt.Sprintf(`select
 record_platform_internal.local_blob_restore_matches(p.namespace_id,p.incarnation_id,w.obligation_id),
 record_platform_internal.local_blob_restore_matches(case when p.namespace_id='00000000-0000-0000-0000-000000000000'::uuid then '00000000-0000-0000-0000-000000000001'::uuid else '00000000-0000-0000-0000-000000000000'::uuid end,p.incarnation_id,w.obligation_id),
 record_platform_internal.local_blob_restore_matches(p.namespace_id,p.source_incarnation_id,w.obligation_id),
 record_platform_internal.local_blob_restore_matches(p.namespace_id,p.incarnation_id,w.obligation_id||'_altered'),
 record_platform_internal.c85_local_completed_task_proof(old_gc),
 record_platform_internal.c85_local_completed_task_proof(jsonb_populate_record(old_gc,jsonb_build_object('receipt_digest',set_byte(old_gc.receipt_digest,0,get_byte(old_gc.receipt_digest,0) # 1)))),
 record_platform_internal.c85_local_completed_task_proof(jsonb_populate_record(old_gc,jsonb_build_object('inventory_digest',set_byte(old_gc.inventory_digest,0,get_byte(old_gc.inventory_digest,0) # 1)))),
 record_platform_internal.c85_local_completed_task_proof(successor),
 record_platform_internal.c85_local_completed_task_proof(jsonb_populate_record(successor,jsonb_build_object('receipt_digest',set_byte(successor.receipt_digest,0,get_byte(successor.receipt_digest,0) # 1)))),
 record_platform_internal.c85_local_completed_task_proof(jsonb_populate_record(successor,jsonb_build_object('inventory_digest',set_byte(successor.inventory_digest,0,get_byte(successor.inventory_digest,0) # 1))))
from public.record_write_obligations w
join public.local_blob_gc_obligations old_link on old_link.obligation_id=w.obligation_id and old_link.seal_obligation
join public.blob_gc_deletions old_gc on old_gc.deletion_id=old_link.deletion_id and old_gc.operation_id=w.operation_id
join public.local_blob_gc_obligations successor_link on successor_link.obligation_id=w.obligation_id and not successor_link.seal_obligation
join public.blob_gc_deletions successor on successor.deletion_id=successor_link.deletion_id and successor.operation_id is null and successor.purge_mode='ordinary'
join public.local_blob_restore_provenance p on (p.namespace_id,p.incarnation_id,p.obligation_id,p.source_incarnation_id,p.canonical_key,p.object_version)=(successor.namespace_id,successor.incarnation_id,w.obligation_id,w.incarnation_id,w.canonical_key,w.object_version)
where w.operation_id='%s' and w.canonical_key='%s' and w.object_version='local-v2-'||w.obligation_id`, p.state.Operation, p.key)
	if got := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, negative))); got != "t|f|f|f|t|f|f|t|f|f" {
		t.Fatalf("restored owner provenance or historical task proof accepted altered evidence: %s", got)
	}
	check := fmt.Sprintf(`select
 (select count(*) from public.blob_gc_deletions where blob_key='%s' and purge_mode='ordinary' and operation_id is null),
 (select count(*) from public.blob_objects where blob_key='%s'),
 (select physical_bytes from public.attachment_quota_accounts where project_id='default'),
 (select count(*) from public.record_write_obligations where operation_id='%s' and cleanup_completed_at is not null and not record_platform_internal.record_deletion_completed_obligation_v2(obligation_id)),
 record_platform_internal.record_deletion_responsibilities_v2('%s','default','%s')`, p.key, p.key, p.state.Operation, p.state.Operation, p.state.Record)
	want := fmt.Sprintf("1|0|%d|0|t", physicalBefore-p.bytes)
	if got := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, check))); got != want {
		t.Fatalf("retained successor settlement or aggregate proof differs: got %s want %s", got, want)
	}
	for _, key := range p.keys {
		if _, err := os.Lstat(filepath.Join(target.work, "data/attachments", key)); !os.IsNotExist(err) {
			t.Fatal("ordinary processor left retained material on disk")
		}
	}
	if recoveryRetainedOwnerEvidence(t, ctx, db, p.state.Operation, p.key) != p.owner {
		t.Fatal("ordinary collection changed the original retained owner or receipt")
	}
	afterSnapshot := workerSnapshot(t, ctx, db, p.state.Operation)
	before, after := strings.Split(p.snapshot, "|"), strings.Split(afterSnapshot, "|")
	if len(before) != 5 || len(after) != 5 || strings.Join(before[:4], "|") != strings.Join(after[:4], "|") {
		t.Fatal("ordinary collection changed the original terminal operation")
	}
	recoveryReplayRestoredDeletion(t, ctx, target, p.state, workerPassword, before[3])
	recoveryAssertPurgedRecordAbsent(t, ctx, db, p.state.Record)
	if workerSnapshot(t, ctx, db, p.state.Operation) != afterSnapshot || recoveryRetainedOwnerEvidence(t, ctx, db, p.state.Operation, p.key) != p.owner || strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, check))) != want {
		t.Fatal("terminal replay changed retained evidence or successor settlement")
	}
	recoveryCLI(t, ctx, "retained-collected-backup", true, backup, "create", "--project-directory", target.work, "--project-name", target.project, "--agent-state-directory", agentDir, "--archive", archive, "--recipient", recipient)
	recoveryCLI(t, ctx, "retained-collected-backup-verify", true, backup, "verify", "--project-directory", target.work, "--archive", archive, "--identity-file", identityPath)
}

func (p recoveryRetainedProof) assertRedacted(t *testing.T, secrets []string, labels ...string) {
	t.Helper()
	secrets = append(secrets, p.state.Token, p.body)
	for _, label := range labels {
		log := coldSuccessorRead(t, filepath.Join("/root/fixture-evidence", label+".log"))
		if bytes.Contains(log, p.content) {
			t.Fatalf("%s leaked protected fixture material", label)
		}
		for _, secret := range secrets {
			if secret == "" || bytes.Contains(log, []byte(secret)) {
				t.Fatalf("%s leaked protected fixture material", label)
			}
		}
	}
}
