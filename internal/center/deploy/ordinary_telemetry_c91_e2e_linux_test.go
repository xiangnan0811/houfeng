//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"houfeng/agent/syncqueue"
	"houfeng/internal/center/telemetry"
	"houfeng/internal/contracts/agentapi"
)

// TestOrdinaryTelemetryC91UpgradeE2E starts the actual C91 image and upgrades it
// through the public cold controller, preserving its signed and telemetry state.
func TestOrdinaryTelemetryC91UpgradeE2E(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_TELEMETRY_C92_E2E") != "1" {
		t.Skip("requires the isolated ordinary Compose cold upgrade fixture")
	}
	old, candidate := os.Getenv("HOUFENG_ORDINARY_C91_IMAGE"), os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if os.Geteuid() != 0 || len(old) != 71 || !strings.HasPrefix(old, "sha256:") || len(candidate) != 71 || !strings.HasPrefix(candidate, "sha256:") || old == candidate {
		t.Fatal("requires distinct immutable C91 predecessor and C92 candidate images")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	assetDir := t.TempDir()
	assetContainer := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "create", "--read-only", "--network", "none", "--entrypoint", "/bin/false", old)))
	if !fenceID.MatchString(assetContainer) {
		t.Fatal("invalid C91 asset container")
	}
	t.Cleanup(func() { coldCommand(t, context.Background(), "/usr/bin/docker", "rm", "-f", assetContainer) })
	for _, asset := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		coldCommand(t, ctx, "/usr/bin/docker", "cp", assetContainer+":/usr/share/houfeng/compose/"+asset, filepath.Join(assetDir, asset))
	}
	t.Setenv("HOUFENG_ORDINARY_COLD_RELEASE_IMAGE", "")
	t.Setenv("HOUFENG_ORDINARY_COLD_BASE_RECIPE", filepath.Join(assetDir, "compose.yaml"))
	f := newOrdinaryColdFixtureMode(t, ctx, old, candidate, "host")
	defer f.proxy.Close()
	var predecessor ordinaryTargetContract
	if err := json.Unmarshal(f.probeContract(t, filepath.Join(f.work, "released-admin")), &predecessor); err != nil || predecessor.SchemaVersion != 91 || !f.targetC92 {
		t.Fatal("fixture requires an exact C91 predecessor and C92 target")
	}
	db := recoveryDatabase(t, f)
	query := func(sql string) string {
		t.Helper()
		return strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, sql)))
	}
	const ledgerSQL = `select coalesce(jsonb_agg(to_jsonb(m) order by m.name collate "C"),'[]'::jsonb)::text from public.schema_migrations m`
	const manifestsSQL = `select coalesce(jsonb_agg(to_jsonb(m) order by m.manifest_revision),'[]'::jsonb)::text from public.app_acl_manifest_revisions m`
	const transitionSQL = `select coalesce((select to_jsonb(t)::text from record_platform_internal.compose_membership_transition t where t.singleton),'null')`
	oldLedger, oldManifests, oldTransition := query(ledgerSQL), query(manifestsSQL), query(transitionSQL)
	oldHead := query(`select encode(manifest_digest,'hex') from public.app_acl_manifest_head where singleton`)
	if len(oldHead) != 64 || oldTransition == "null" {
		t.Fatal("C91 predecessor has no signed manifest and membership transition")
	}
	receiptPath := filepath.Join(f.work, "data/records-authority/private/membership-rotation-receipt.json")
	receipt := coldSuccessorRead(t, receiptPath)
	f.login(t)
	subject := coldString(t, coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "C91 telemetry", "lifecycle_status": "active"}, nil)), "vps_id")
	_, session, token, queue := recoveryPrepareAgent(t, f, t.TempDir(), subject)
	_, _, entries, err := syncqueue.DecodeRecoverySnapshot(queue)
	if err != nil || len(entries) != 1 {
		t.Fatal("cannot decode predecessor Agent batch")
	}
	request := entries[0].Request
	recoveryReplayAgent(t, f, db, token, request)
	oldCommitted := recoveryAgentCommitted(t, ctx, db, session)
	instance := request.MonitoringInstanceID
	oldSampleSQL := `select coalesce(jsonb_agg(to_jsonb(h) order by id),'[]'::jsonb)::text from public.host_samples h where monitoring_instance_id='` + instance + `'`
	oldSample := query(oldSampleSQL)
	bucket := time.Now().UTC().Truncate(5 * time.Minute)
	payload, err := json.Marshal(telemetry.Compress([]telemetry.Sample{{At: bucket, ReceivedAt: bucket, Values: map[string]float64{"cpu_usage_pct": 4.2}}}))
	if err != nil {
		t.Fatal(err)
	}
	recoveryFixtureSQL(t, ctx, db, fmt.Sprintf(`insert into public.telemetry_windows(monitoring_instance_id,kind,bucket_at,span_seconds,payload) values ('%s','host','%s'::timestamptz,300,'%s'::jsonb)`, instance, bucket.Format(time.RFC3339), payload))
	windowSQL := `select coalesce(jsonb_agg(to_jsonb(w) order by bucket_at),'[]'::jsonb)::text from public.telemetry_windows w where monitoring_instance_id='` + instance + `'`
	oldWindows := query(windowSQL)
	admin := func(phase string, exit int) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, f.admin, "deploy-ordinary-"+phase, "--request-file", f.request)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
		output, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit {
			t.Fatalf("unexpected %s result: %v", phase, err)
		}
		return string(output)
	}
	admin("baseline", 0)
	if !strings.Contains(admin("automatic", 42), "Ordinary cold copy required: operation_id="+f.operation+"\n") || coldExists(filepath.Join(f.work, "maintenance", "ordinary-operations", f.operation, "intent.json")) || query(ledgerSQL) != oldLedger || query(manifestsSQL) != oldManifests || query(transitionSQL) != oldTransition || !bytes.Equal(receipt, coldSuccessorRead(t, receiptPath)) {
		t.Fatal("automatic path failed to defer before changing predecessor state")
	}
	f.coldRunUpgradeWithSuccess(t, ctx, "telemetry-c91-c92")
	f.waitHTTP(t)
	intent := f.coldIntent(t)
	if intent.Predecessor.CatalogClass != ordinaryPredecessorC91Exact || intent.Predecessor.CatalogManifestSHA256 != oldHead {
		t.Fatal("C92 upgrade did not pin the exact C91 manifest")
	}
	managedLifecyclePrefix(t, oldLedger, query(ledgerSQL), 1, "migration")
	managedLifecyclePrefix(t, oldManifests, query(manifestsSQL), 1, "manifest")
	recoveryAssertC87Ledger(t, ctx, db, true, true, true, true, true)
	if query(transitionSQL) != oldTransition || !bytes.Equal(receipt, coldSuccessorRead(t, receiptPath)) || query(`select coalesce((encode(b.predecessor_manifest,'hex')='`+oldHead+`' and b.current_manifest=h.manifest_digest and m.previous_manifest_digest=b.predecessor_manifest)::text,'false') from record_platform_internal.compose_membership_c92_binding b join public.app_acl_manifest_head h on h.singleton join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest where b.singleton`) != "true" {
		t.Fatal("C92 membership did not retain the predecessor receipt and manifest")
	}
	preservedSampleSQL := `select coalesce(jsonb_agg(to_jsonb(h)-'disk_await_ms'-'disk_queue_depth'-'io_psi_some_pct'-'io_psi_full_pct' order by id),'[]'::jsonb)::text from public.host_samples h where monitoring_instance_id='` + instance + `'`
	if query(windowSQL) != oldWindows || query(preservedSampleSQL) != oldSample || !bytes.Equal(oldCommitted, recoveryAgentCommitted(t, ctx, db, session)) || query(`select count(*) from public.host_samples where monitoring_instance_id='`+instance+`' and disk_await_ms is null and disk_queue_depth is null and io_psi_some_pct is null and io_psi_full_pct is null`) != "1" {
		t.Fatal("upgrade changed old telemetry, receipts or null semantics")
	}
	headers := map[string]string{"Authorization": "Bearer " + token, agentapi.SyncProtocolHeader: "2"}
	if coldString(t, coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/sync", request, headers)), "disposition") != agentapi.SyncDispositionExactDuplicate || !bytes.Equal(oldCommitted, recoveryAgentCommitted(t, ctx, db, session)) {
		t.Fatal("old Agent batch did not replay as an exact duplicate")
	}
	// Compare the pre-existing fields after accounting for C92's new null columns.
	if query(preservedSampleSQL) != oldSample {
		t.Fatal("old sample was not preserved across replay")
	}
	request.BatchSequence++
	request.AllocatedThrough = request.BatchSequence
	batch := request.ProducerID + ":2"
	request.Heartbeats[0].SyncBatchID = batch
	request.HostSamples[0].SyncBatchID = batch
	request.HostSamples[0].ObservedAt = time.Now().UTC()
	request.Heartbeats[0].ObservedAt = request.HostSamples[0].ObservedAt
	request.HostSamples[0].HostIO = &agentapi.HostIODiagnostics{
		DiskAwaitMS: new(12.5), DiskQueueDepth: new(0.0), IOPSISomePct: new(4.5), IOPSIFullPct: new(0.25),
	}
	digest, err := agentapi.CanonicalSyncBatchDigest(request)
	if err != nil {
		t.Fatal(err)
	}
	headers[agentapi.HostIOHeader], _ = agentapi.EncodeHostIO(request.HostSamples, digest)
	if coldString(t, coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/sync", request, headers)), "disposition") != agentapi.SyncDispositionRecorded {
		t.Fatal("new Agent batch was not recorded")
	}
	if query(`select count(*) from public.host_samples where sync_batch_id='`+batch+`' and disk_await_ms=12.5 and disk_queue_depth=0 and io_psi_some_pct=4.5 and io_psi_full_pct=0.25`) != "1" {
		t.Fatal("new C92 readings were not stored")
	}
	if coldString(t, coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/sync", request, headers)), "disposition") != agentapi.SyncDispositionExactDuplicate {
		t.Fatal("new Agent batch did not replay as an exact duplicate")
	}
	ledger, manifests := query(ledgerSQL), query(manifestsSQL)
	f.coldRunUpgradeWithSuccess(t, ctx, "telemetry-c91-c92-replay")
	admin("observe", 0)
	if query(ledgerSQL) != ledger || query(manifestsSQL) != manifests || query(transitionSQL) != oldTransition || !bytes.Equal(receipt, coldSuccessorRead(t, receiptPath)) || query(windowSQL) != oldWindows || query(`select count(*) from public.host_samples where sync_batch_id='`+batch+`' and disk_await_ms=12.5 and disk_queue_depth=0 and io_psi_some_pct=4.5 and io_psi_full_pct=0.25`) != "1" {
		t.Fatal("cold replay changed durable schema or telemetry")
	}
}

// The private nested-daemon fixture uses an immutable C90 image and the C91 candidate.
func TestOrdinaryTelemetryC90UpgradeE2E(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_TELEMETRY_C91_E2E") != "1" {
		t.Skip("requires the isolated ordinary Compose cold upgrade fixture")
	}
	old, candidate := os.Getenv("HOUFENG_ORDINARY_C90_IMAGE"), os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if os.Geteuid() != 0 || len(old) != 71 || !strings.HasPrefix(old, "sha256:") || len(candidate) != 71 || !strings.HasPrefix(candidate, "sha256:") || old == candidate {
		t.Fatal("requires distinct immutable C90 predecessor and candidate images")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	assetDir := t.TempDir()
	assetContainer := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "create", "--read-only", "--network", "none", "--entrypoint", "/bin/false", old)))
	if !fenceID.MatchString(assetContainer) {
		t.Fatal("invalid C90 asset container")
	}
	t.Cleanup(func() { coldCommand(t, context.Background(), "/usr/bin/docker", "rm", "-f", assetContainer) })
	for _, asset := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		coldCommand(t, ctx, "/usr/bin/docker", "cp", assetContainer+":/usr/share/houfeng/compose/"+asset, filepath.Join(assetDir, asset))
	}
	t.Setenv("HOUFENG_ORDINARY_COLD_RELEASE_IMAGE", "")
	t.Setenv("HOUFENG_ORDINARY_COLD_BASE_RECIPE", filepath.Join(assetDir, "compose.yaml"))
	f := newOrdinaryColdFixtureMode(t, ctx, old, candidate, "host")
	defer f.proxy.Close()
	var predecessor ordinaryTargetContract
	if err := json.Unmarshal(f.probeContract(t, filepath.Join(f.work, "released-admin")), &predecessor); err != nil || predecessor.SchemaVersion != 90 || !f.targetC91 || f.targetC92 {
		t.Fatal("fixture requires an exact C90 predecessor and C91 candidate")
	}
	db := recoveryDatabase(t, f)
	query := func(sql string) string {
		t.Helper()
		return strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, sql)))
	}
	const ledgerSQL = `select coalesce(jsonb_agg(to_jsonb(m) order by m.name collate "C"),'[]'::jsonb)::text from public.schema_migrations m`
	oldLedger := query(ledgerSQL)
	oldHead := query(`select encode(manifest_digest,'hex') from public.app_acl_manifest_head where singleton`)
	if len(oldHead) != 64 {
		t.Fatal("C90 manifest missing")
	}
	recoveryFixtureSQL(t, ctx, db, `update public.center_settings set incident_defaults=jsonb_set(incident_defaults, '{heartbeat_interval_seconds}', '13'::jsonb) where settings_id='center';
		insert into public.vps_assets(vps_id,display_name,lifecycle_status,usage_status,renewal_decision) values('vps_c91_upgrade','Upgrade source','active','in_use','keep');
		insert into public.monitoring_instances (monitoring_instance_id, display_name, region, city, provider, lifecycle_status, vps_id) values ('mi_c91_upgrade', 'C91 upgrade', '', '', '', '已接入','vps_c91_upgrade');
		insert into public.monitoring_instance_heartbeats (monitoring_instance_id, observed_at, received_at, agent_version, fingerprint, sync_batch_id, is_backfilled) values ('mi_c91_upgrade', now(), now(), 'fixture', 'c91-upgrade', 'c91-upgrade', false)`)
	settings := query(`select to_jsonb(s)::text from public.center_settings s where settings_id='center'`)
	admin := func(phase string, exit int) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, f.admin, "deploy-ordinary-"+phase, "--request-file", f.request)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
		output, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit {
			t.Fatalf("unexpected %s result: %v", phase, err)
		}
		return string(output)
	}
	admin("baseline", 0)
	if !strings.Contains(admin("automatic", 42), "Ordinary cold copy required: operation_id="+f.operation+"\n") || query(ledgerSQL) != oldLedger {
		t.Fatal("automatic migration did not defer to cold capture before changing the schema")
	}
	f.coldRunUpgradeWithSuccess(t, ctx, "telemetry-c90-c91")
	f.waitHTTP(t)
	f.coldRunUpgradeWithSuccess(t, ctx, "telemetry-c90-c91-replay")
	admin("observe", 0)
	intent := f.coldIntent(t)
	if intent.Predecessor.CatalogClass != ordinaryPredecessorC90Exact || intent.Predecessor.CatalogManifestSHA256 != oldHead {
		t.Fatal("C91 upgrade did not pin the exact C90 manifest")
	}
	managedLifecyclePrefix(t, oldLedger, query(ledgerSQL), 1, "migration")
	recoveryAssertC87Ledger(t, ctx, db, true, true, true, true)
	if query(`select coalesce((encode(b.predecessor_manifest,'hex')='`+oldHead+`' and b.current_manifest=h.manifest_digest and m.previous_manifest_digest=b.predecessor_manifest)::text,'false') from record_platform_internal.compose_membership_c91_binding b join public.app_acl_manifest_head h on h.singleton join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest where b.singleton`) != "true" {
		t.Fatal("C91 did not carry the C90 membership manifest")
	}
	if query(`select to_jsonb(s)::text from public.center_settings s where settings_id='center'`) != settings || query(`select count(*) from public.monitoring_instance_heartbeats where monitoring_instance_id='mi_c91_upgrade' and fingerprint='c91-upgrade'`) != "1" {
		t.Fatal("cold upgrade changed settings or existing heartbeat data")
	}
	if query(`select (to_regclass('public.telemetry_windows') is not null)::text`) != "true" {
		t.Fatal("C91 telemetry table missing")
	}
}
