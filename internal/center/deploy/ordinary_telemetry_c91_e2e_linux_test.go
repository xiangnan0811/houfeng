//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
	if err := json.Unmarshal(f.probeContract(t, filepath.Join(f.work, "released-admin")), &predecessor); err != nil || predecessor.SchemaVersion != 90 || !f.targetC91 {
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
