//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"houfeng/agent/syncqueue"
	"houfeng/internal/contracts/agentapi"
)

func recoveryAssertFreshRepeat(t *testing.T, ctx context.Context, source *ordinaryColdFixture) {
	t.Helper()
	db := recoveryDatabase(t, source)
	query := `select jsonb_build_object(
 'migrations',(select jsonb_agg(to_jsonb(m) order by name) from public.schema_migrations m),
 'manifests',(select jsonb_agg(to_jsonb(m) order by manifest_revision) from public.app_acl_manifest_revisions m),
 'head',(select to_jsonb(h) from public.app_acl_manifest_head h where singleton),
 'contract',(select to_jsonb(c) from public.deployment_contract_state c),
 'members',(select jsonb_agg(to_jsonb(m)-'heartbeat_expires_at'-'updated_at' order by instance_id) from public.deployment_membership m),
 'launch',(select to_jsonb(l) from record_platform_internal.record_birth_launch_state l where singleton),
 'transition',(select to_jsonb(s) from record_platform_internal.compose_membership_transition s where singleton),
 'namespace',(select jsonb_agg(to_jsonb(n) order by namespace_id) from public.local_blob_namespaces n),
 'incarnations',(select jsonb_agg(to_jsonb(i) order by namespace_id,incarnation_id) from public.local_blob_namespace_incarnations i))::text`
	source.compose(t, "stop", "houfeng", "houfeng-content-processor", "houfeng-record-deletion-worker", "houfeng-record-authority")
	before := recoveryFixtureSQL(t, ctx, db, query)
	authority := recoveryAuthorityFiles(t, source.work)
	marker := coldSuccessorRead(t, filepath.Join(source.work, "data/attachments/.houfeng-local-namespace"))
	source.compose(t, "run", "--rm", "--no-deps", "houfeng-db-init")
	source.compose(t, "run", "--rm", "--no-deps", "houfeng-local-namespace-init")
	if !bytes.Equal(before, recoveryFixtureSQL(t, ctx, db, query)) || !bytes.Equal(marker, coldSuccessorRead(t, filepath.Join(source.work, "data/attachments/.houfeng-local-namespace"))) {
		t.Fatal("fresh exact initialization repeat changed durable deployment or namespace identity")
	}
	recoveryAssertAuthorityFiles(t, authority, source.work)
	source.compose(t, "up", "-d")
	source.waitHTTP(t)
	source.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	t.Log("fresh initialization repeated with deployment, authority, launch and namespace identities preserved")
}

func recoveryAssertDeletionClosed(t *testing.T, f *ordinaryColdFixture, record string) {
	t.Helper()
	for _, route := range []string{"permanent-delete-preview", "permanent-delete"} {
		response := f.requestHTTP(t, 503, "POST", "/api/records/"+record+"/"+route, map[string]any{}, nil)
		if coldString(t, coldJSON(t, response), "code") != "deletion_safety_unavailable" || bytes.Contains(response, []byte("drt1_")) {
			t.Fatal("permanent deletion is not closed and redacted")
		}
	}
}

func recoveryAssertNoManagedReceipts(t *testing.T, target *ordinaryColdFixture) {
	t.Helper()
	for _, path := range []string{"maintenance/ordinary-boot/admission.json", "maintenance/ordinary-boot/ready.json", "maintenance/ordinary-operations"} {
		if _, err := os.Lstat(filepath.Join(target.work, path)); !os.IsNotExist(err) {
			t.Fatalf("restored stopped target contains old managed proof %s", path)
		}
	}
}

type recoveryNamespaceProof struct {
	Command     json.RawMessage   `json:"command"`
	Namespace   string            `json:"namespace"`
	Incarnation string            `json:"incarnation"`
	Request     string            `json:"request"`
	History     []json.RawMessage `json:"history"`
}

func recoveryNamespaceSnapshot(t *testing.T, ctx context.Context, db string) recoveryNamespaceProof {
	t.Helper()
	query := `select jsonb_build_object('command',jsonb_build_object('namespace_id',n.namespace_id,'incarnation_id',n.current_incarnation_id,'request_id',n.provision_request_id,'marker_digest',encode(i.marker_digest,'hex')),'namespace',n.namespace_id,'incarnation',n.current_incarnation_id,'request',n.provision_request_id,'history',(select jsonb_agg(to_jsonb(h) order by h.incarnation_id) from public.local_blob_namespace_incarnations h where h.namespace_id=n.namespace_id))::text from public.local_blob_namespaces n join public.local_blob_namespace_incarnations i on (i.namespace_id,i.incarnation_id)=(n.namespace_id,n.current_incarnation_id) where n.admission_state='active'`
	var result recoveryNamespaceProof
	if err := json.Unmarshal(recoveryFixtureSQL(t, ctx, db, query), &result); err != nil || result.Namespace == "" || result.Incarnation == "" || result.Request == "" || len(result.History) == 0 {
		t.Fatal("cannot capture active local namespace admission")
	}
	return result
}

func recoveryAssertNamespaceRebound(t *testing.T, ctx context.Context, target *ordinaryColdFixture, db string, old recoveryNamespaceProof) {
	t.Helper()
	current := recoveryNamespaceSnapshot(t, ctx, db)
	if current.Namespace != old.Namespace || current.Incarnation == old.Incarnation || current.Request == old.Request || len(current.History) != len(old.History)+1 {
		t.Fatal("restore did not preserve the namespace and create one new incarnation and request")
	}
	rows := make(map[string]int, len(current.History))
	for _, row := range current.History {
		rows[string(row)]++
	}
	for _, row := range old.History {
		if rows[string(row)] == 0 {
			t.Fatal("restore changed namespace incarnation history")
		}
		rows[string(row)]--
	}
	before := recoveryFixtureSQL(t, ctx, db, `select jsonb_build_object('namespaces',(select jsonb_agg(to_jsonb(n) order by namespace_id) from public.local_blob_namespaces n),'incarnations',(select jsonb_agg(to_jsonb(i) order by namespace_id,incarnation_id) from public.local_blob_namespace_incarnations i))::text`)
	password, err := os.ReadFile(filepath.Join(target.work, "data/secrets/db-init/houfeng_platform_admin_password"))
	if err != nil || len(password) == 0 {
		t.Fatal("cannot load restored platform administrator credential")
	}
	call := func(command json.RawMessage) ([]byte, error) {
		sql := `select admission_state from public.local_blob_namespace_admit(decode('` + hex.EncodeToString(command) + `','hex'))`
		cmd := exec.CommandContext(ctx, "/usr/bin/docker", "exec", "--user", "postgres", "--env", "PGPASSWORD="+string(password), db, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-v", "VERBOSITY=verbose", "-h", "127.0.0.1", "-U", "houfeng_platform_admin", "-d", "houfeng", "-c", sql)
		return cmd.CombinedOutput()
	}
	out, err := call(old.Command)
	if err == nil || !bytes.Contains(out, []byte("55000")) || !bytes.Contains(out, []byte("local namespace admission identity conflict")) {
		t.Fatal("restored namespace did not refuse the genuine old admission tuple with identity conflict")
	}
	out, err = call(current.Command)
	if err != nil || strings.TrimSpace(string(out)) != "active" {
		t.Fatal("restored namespace current admission did not succeed")
	}
	after := recoveryFixtureSQL(t, ctx, db, `select jsonb_build_object('namespaces',(select jsonb_agg(to_jsonb(n) order by namespace_id) from public.local_blob_namespaces n),'incarnations',(select jsonb_agg(to_jsonb(i) order by namespace_id,incarnation_id) from public.local_blob_namespace_incarnations i))::text`)
	if !bytes.Equal(before, after) {
		t.Fatal("namespace admission probes changed durable identity")
	}
	t.Log("restored namespace retained history; old admission refused and current admission succeeded")
}

type recoveryAgentContinuity struct {
	dir, session, token                 string
	tokenBytes, queue, committed, facts []byte
}

func recoveryPrepareAgentContinuity(t *testing.T, f *ordinaryColdFixture, parent, subject, db string) recoveryAgentContinuity {
	t.Helper()
	dir, session, token, firstQueue := recoveryPrepareAgent(t, f, parent, subject)
	_, _, entries, err := syncqueue.DecodeRecoverySnapshot(firstQueue)
	if err != nil || len(entries) != 1 {
		t.Fatal("cannot decode initial Agent queue")
	}
	recoveryReplayAgent(t, f, db, token, entries[0].Request)
	if f.targetC92 {
		batch := entries[0].Request.ProducerID + ":1"
		recoveryFixtureSQL(t, f.ctx, db, `update public.host_samples set disk_await_ms=12.5,disk_queue_depth=0,io_psi_some_pct=4.5,io_psi_full_pct=0.25 where sync_batch_id='`+batch+`'`)
		if strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, `select count(*) from public.host_samples where sync_batch_id='`+batch+`' and disk_await_ms=12.5 and disk_queue_depth=0 and io_psi_some_pct=4.5 and io_psi_full_pct=0.25`))) != "1" {
			t.Fatal("C92 recovery source did not store the four readings")
		}
	}
	path := filepath.Join(dir, session, "sync-queue.json")
	queue := syncqueue.NewFileStore(path, syncqueue.Options{})
	if err := queue.OpenSession(f.ctx, session); err != nil {
		t.Fatal(err)
	}
	request := entries[0].Request
	if _, err := queue.Enqueue(f.ctx, request); err != nil {
		_ = queue.Close()
		t.Fatal(err)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path + ".lock"); err != nil {
		t.Fatal(err)
	}
	result := recoveryAgentContinuity{dir: dir, session: session, token: token, tokenBytes: coldSuccessorRead(t, filepath.Join(dir, session, "sync-token")), queue: coldSuccessorRead(t, path)}
	result.committed = recoveryAgentCommitted(t, f.ctx, db, session)
	result.facts = recoveryAgentFacts(t, f.ctx, db, session)
	return result
}

func recoveryAgentFacts(t *testing.T, ctx context.Context, db, session string) []byte {
	t.Helper()
	return recoveryFixtureSQL(t, ctx, db, `select jsonb_build_object('receipt',(select to_jsonb(r) from public.agent_batch_receipts r where session_id='`+session+`' and batch_sequence=1),'heartbeats',(select jsonb_agg(to_jsonb(h)) from public.monitoring_instance_heartbeats h where sync_batch_id=(select producer_id::text||':1' from public.agent_replay_states where session_id='`+session+`')),'samples',(select jsonb_agg(to_jsonb(h)) from public.host_samples h where sync_batch_id=(select producer_id::text||':1' from public.agent_replay_states where session_id='`+session+`')))::text`)
}

func recoveryAgentCommitted(t *testing.T, ctx context.Context, db, session string) []byte {
	t.Helper()
	return recoveryFixtureSQL(t, ctx, db, `select jsonb_build_object('session',(select to_jsonb(s) from public.monitoring_agent_sessions s where session_id='`+session+`'),'state',(select to_jsonb(s) from public.agent_replay_states s where session_id='`+session+`'),'receipts',(select jsonb_agg(to_jsonb(r) order by batch_sequence) from public.agent_batch_receipts r where session_id='`+session+`'))::text`)
}

func (p recoveryAgentContinuity) assertRestored(t *testing.T, f *ordinaryColdFixture, db string) {
	t.Helper()
	dir := filepath.Join(f.work+".houfeng-restore", "bundle/agents", p.session)
	tokenBytes := coldSuccessorRead(t, filepath.Join(dir, "sync-token"))
	queueBytes := coldSuccessorRead(t, filepath.Join(dir, "sync-queue.json"))
	if !bytes.Equal(tokenBytes, p.tokenBytes) || !bytes.Equal(queueBytes, p.queue) {
		t.Fatal("restored Agent token or queue bytes changed")
	}
	var credentials struct {
		Instance string `json:"monitoring_instance_id"`
		Token    string `json:"sync_token"`
	}
	state, _, entries, err := syncqueue.DecodeRecoverySnapshot(queueBytes)
	if json.Unmarshal(tokenBytes, &credentials) != nil || err != nil || credentials.Token != p.token || state.SessionID != p.session || state.AllocatedThrough != 2 || state.RetiredThrough != 0 || len(entries) != 2 || entries[0].Request.BatchSequence != 1 || entries[1].Request.BatchSequence != 2 || entries[0].Request.ProducerID != state.ProducerID || entries[1].Request.ProducerID != state.ProducerID || credentials.Instance != entries[0].Request.MonitoringInstanceID || credentials.Instance != entries[1].Request.MonitoringInstanceID {
		t.Fatal("restored Agent queue identity or watermarks changed")
	}
	if !bytes.Equal(p.committed, recoveryAgentCommitted(t, f.ctx, db, p.session)) {
		t.Fatal("restored Agent registration, verifier, watermark or receipt changed")
	}
	counts := func(request agentapi.SyncRequest) string {
		batch := request.ProducerID + fmt.Sprintf(":%d", request.BatchSequence)
		return strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, fmt.Sprintf(`select (select count(*) from public.agent_batch_receipts where session_id='%s' and batch_sequence=%d)::text || '|' || (select count(*) from public.monitoring_instance_heartbeats where sync_batch_id='%s')::text || '|' || (select count(*) from public.host_samples where sync_batch_id='%s')::text`, p.session, request.BatchSequence, batch, batch))))
	}
	headers := map[string]string{"Authorization": "Bearer " + credentials.Token, agentapi.SyncProtocolHeader: "2"}
	for _, item := range []struct {
		index               int
		before, disposition string
	}{{0, "1|1|1", agentapi.SyncDispositionExactDuplicate}, {1, "0|0|0", agentapi.SyncDispositionRecorded}, {1, "1|1|1", agentapi.SyncDispositionExactDuplicate}} {
		request := entries[item.index].Request
		if counts(request) != item.before {
			t.Fatal("restored Agent batch has unexpected durable facts")
		}
		response := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/sync", request, headers))
		if coldString(t, response, "disposition") != item.disposition || counts(request) != "1|1|1" {
			t.Fatal("restored Agent batch disposition or durable facts differ")
		}
	}
	if !bytes.Equal(p.facts, recoveryAgentFacts(t, f.ctx, db, p.session)) {
		t.Fatal("restored Agent replay changed committed receipt or original samples")
	}
	t.Log("restored Agent replayed committed batch as duplicate and recorded pending batch once")
}
