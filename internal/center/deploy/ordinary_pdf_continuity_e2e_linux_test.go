//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
)

// TestOrdinaryPDFContinuityE2E is run only by the private nested-daemon runner.
// The predecessor is supplied as an immutable local image ID and must report C89.
func TestOrdinaryPDFContinuityE2E(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_PDF_CONTINUITY_E2E") != "1" {
		t.Skip("requires the isolated packaged PDF continuity fixture")
	}
	old, candidate := os.Getenv("HOUFENG_ORDINARY_C89_IMAGE"), os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if os.Geteuid() != 0 || len(old) != 71 || !strings.HasPrefix(old, "sha256:") || len(candidate) != 71 || !strings.HasPrefix(candidate, "sha256:") || old == candidate {
		t.Fatal("requires distinct immutable predecessor and candidate image IDs")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Minute)
	defer cancel()
	t.Setenv("HOUFENG_ORDINARY_COLD_RELEASE_IMAGE", old)
	f := newOrdinaryColdFixtureMode(t, ctx, old, candidate, "host")
	defer f.proxy.Close()
	var predecessor ordinaryTargetContract
	if err := json.Unmarshal(f.probeContract(t, filepath.Join(f.work, "released-admin")), &predecessor); err != nil || predecessor.SchemaVersion != 89 || !f.targetC92 {
		t.Fatal("fixture requires an exact C89 predecessor and C92 candidate")
	}
	for _, dir := range []string{"optional-secrets", "optional-secrets/comparison-keyring", "optional-secrets/s3"} {
		path := filepath.Join(f.work, dir)
		if err := os.Chown(path, 10001, 10001); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	f.login(t)
	// Inspect real disposable containers with a clean target recipe so only
	// the live Center's environment or mounts can determine the result.
	for _, tc := range []struct {
		name   string
		args   []string
		accept bool
	}{
		{"unset", nil, true},
		{"empty", []string{"--env", "TMPDIR="}, true},
		{"tmpdir", []string{"--env", "TMPDIR=/persistent"}, false},
		{"bind", []string{"--mount", "type=bind,source=" + filepath.Join(f.work, "data") + ",destination=/tmp/nested"}, false},
		{"tmpfs", []string{"--tmpfs", "/tmp"}, true},
	} {
		args := []string{"/usr/bin/docker", "run", "--detach", "--network", "none", "--label", "com.docker.compose.service=houfeng", "--entrypoint", "/bin/sleep"}
		args = append(args, tc.args...)
		args = append(args, "postgres:16.12", "3600")
		id := strings.TrimSpace(string(coldCommand(t, ctx, args...)))
		removed := false
		defer func() {
			if !removed {
				coldCommand(t, context.Background(), "/usr/bin/docker", "rm", "--force", id)
			}
		}()
		observation, err := fenceInspect(ctx, id)
		if err != nil {
			t.Fatalf("inspect live %s fixture: %v", tc.name, err)
		}
		inventory := fenceJournal{Containers: []fenceContainer{observation.anchor}}
		err = ordinaryLegacyCenterPrivateTemp(ctx, inventory, ordinaryNamespaceRecipe{})
		if (err == nil) != tc.accept {
			t.Fatalf("live %s temp eligibility = %v", tc.name, err)
		}
		if tc.name == "unset" {
			unsafe := "/persistent"
			for _, recipe := range []ordinaryNamespaceRecipe{
				{Environment: map[string]*string{"TMPDIR": &unsafe}},
				{Volumes: []ordinaryRecipeVolume{{Type: "bind", Target: "/"}}},
				{Volumes: []ordinaryRecipeVolume{{Type: "bind", Target: "/tmp"}}},
				{Volumes: []ordinaryRecipeVolume{{Type: "volume", Target: "/tmp/nested"}}},
			} {
				if ordinaryLegacyCenterPrivateTemp(ctx, inventory, recipe) == nil {
					t.Fatal("unsafe Center recipe was accepted")
				}
			}
		}
		coldCommand(t, ctx, "/usr/bin/docker", "rm", "--force", id)
		removed = true
	}
	ordinaryWaitCapability(t, f, ordinaryCenterID(t, f), 0, true, "")
	subject := coldString(t, coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "PDF continuity", "lifecycle_status": "active"}, nil)), "vps_id")
	id := coldRandom(t, 8)
	issue := func(label string) (string, string, map[string]any, map[string]string) {
		t.Helper()
		record := p8CreateRecord(t, f, subject, label+id)
		code, preview := p8Request(t, f, "POST", "/api/record-export-previews", map[string]any{"record_id": record, "export_kind": "pdf", "export_mode": "safe"}, map[string]string{"Idempotency-Key": "pdf-" + label + id})
		if code != 200 || preview["export_kind"] != "pdf" {
			t.Fatalf("PDF preview returned %d", code)
		}
		deletion := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/records/"+record+"/permanent-delete-preview", map[string]any{}, nil))
		body := map[string]any{"reservation_id": coldString(t, deletion, "reservation_id"), "confirmed": true}
		headers := map[string]string{"Idempotency-Key": coldString(t, deletion, "deletion_request_token")}
		code, accepted := p8Request(t, f, "POST", "/api/records/"+record+"/permanent-delete", body, headers)
		if code != 202 {
			t.Fatalf("delete confirmation returned %d", code)
		}
		return record, coldString(t, accepted, "operation_id"), body, headers
	}
	record, operation, body, headers := issue("old")
	db := recoveryDatabase(t, f)
	predecessorHead := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, `select encode(manifest_digest,'hex') from public.app_acl_manifest_head where singleton`)))
	if len(predecessorHead) != 64 {
		t.Fatal("C89 predecessor manifest is missing")
	}
	worker := strings.TrimSpace(string(f.compose(t, "ps", "--quiet", "houfeng-record-deletion-worker")))
	deadline := time.Now().Add(5 * time.Minute)
	for {
		state := workerSnapshot(t, ctx, db, operation)
		logs := coldCommand(t, ctx, "/usr/bin/docker", "logs", worker)
		pglog := coldCommand(t, ctx, "/usr/bin/docker", "logs", db)
		if strings.HasPrefix(state, "online_purging|") && bytes.Contains(logs, []byte("record deletion pass failed")) && bytes.Contains(pglog, []byte("PDF workspace cleanup evidence unavailable")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("predecessor did not reach the observed pending PDF failure: %s", state)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Second):
		}
	}
	parent := filepath.Join("/fixture-restores", "pdf-continuity-"+id)
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	key, archive := filepath.Join(parent, "identity"), filepath.Join(parent, "backup.age")
	coldWrite(t, key, []byte(identity.String()+"\n"), 0600)
	agents := filepath.Join(parent, "agents")
	if err := os.Mkdir(agents, 0700); err != nil {
		t.Fatal(err)
	}
	// The shared upgrade fixture already staged the candidate recipes. The
	// predecessor backup must validate its own assets before it checks PDF state.
	assets := []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"}
	for _, asset := range assets {
		coldCopy(t, "/root/fixture-input/released-"+asset, filepath.Join(f.work, asset), 0644)
	}
	oldBackup := recoveryExtractCLI(t, ctx, old, parent, "houfeng-backup")
	backupArgs := []string{"--project-directory", f.work, "--project-name", f.project, "--agent-state-directory", agents, "--allow-missing-agent-state"}
	blockedArchive := filepath.Join(parent, "pending.age")
	recoveryCLIFailure(t, ctx, "pdf-pending-backup", "backup snapshot readback", oldBackup, append(append([]string{"create"}, backupArgs...), "--archive", blockedArchive, "--recipient", identity.Recipient().String())...)
	if _, err := os.Lstat(blockedArchive); !os.IsNotExist(err) {
		t.Fatal("pending deletion published a backup")
	}
	// The real controller preserves the durable operation while selecting C92.
	for _, asset := range assets {
		coldCopy(t, "/root/fixture-input/"+asset, filepath.Join(f.work, asset), 0644)
	}
	envPath := filepath.Join(f.work, ".env")
	env := coldSuccessorRead(t, envPath)
	updated := bytes.Replace(env, []byte("HOUFENG_IMAGE="+old+"\n"), []byte("HOUFENG_IMAGE="+candidate+"\n"), 1)
	if bytes.Equal(env, updated) {
		t.Fatal("cannot select candidate image")
	}
	coldWrite(t, envPath, updated, 0600)
	request, err := ordinaryReadRequestFile(f.request)
	if err != nil {
		t.Fatal(err)
	}
	request.ManagedLocalBoot = true
	if err := ordinaryWithControllerLock(ctx, f.work, func() error { return ordinaryBootstrapGuard(f.work) }); err != nil {
		t.Fatal(err)
	}
	recipePath := filepath.Join(f.work, "compose.yaml")
	recipe := coldSuccessorRead(t, recipePath)
	before := f.coldStackSnapshot(t)
	originalOperation := f.operation
	for _, tc := range []struct{ name, old, replacement string }{
		{"tmpdir", "      HOUFENG_HTTP_ADDR: \":16001\"\n", "      TMPDIR: /persistent\n      HOUFENG_HTTP_ADDR: \":16001\"\n"},
		{"tmp-bind", "      - ./maintenance/backup:/run/houfeng-backup:ro\n", "      - ./data:/tmp\n      - ./maintenance/backup:/run/houfeng-backup:ro\n"},
	} {
		modified := bytes.Replace(recipe, []byte(tc.old), []byte(tc.replacement), 1)
		if bytes.Equal(recipe, modified) {
			t.Fatalf("missing %s fixture anchor", tc.name)
		}
		coldWrite(t, recipePath, modified, 0644)
		f.operation = "temp" + tc.name + id
		request.OperationID = f.operation
		encoded, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		coldWrite(t, f.request, append(encoded, '\n'), 0600)
		f.coldAssertPreflightRefusal(t, "predecessor-private-temp", before)
	}
	coldWrite(t, recipePath, recipe, 0644)
	f.operation, request.OperationID = originalOperation, originalOperation
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	coldWrite(t, f.request, append(encoded, '\n'), 0600)
	f.coldRunUpgrade(t, ctx, "pdf-c89-c92-managed")
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	ordinaryAssertPackagedPrograms(t, f)
	db = recoveryDatabase(t, f)
	recoveryAssertC87Ledger(t, ctx, db, true, true, true, true, f.targetC92)
	const bindingTable = "compose_membership_c92_binding"
	binding := `select coalesce((encode(b.predecessor_manifest,'hex')='` + predecessorHead + `' and b.current_manifest=h.manifest_digest and m.previous_manifest_digest=b.predecessor_manifest)::text,'false') from record_platform_internal.` + bindingTable + ` b join public.app_acl_manifest_head h on h.singleton join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest where b.singleton`
	if strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, binding))) != "true" {
		t.Fatal("C92 did not carry the C89 membership manifest")
	}
	privileges := `select has_table_privilege('houfeng_record_deletion_worker','public.record_export_jobs','SELECT')::text || '|' || has_table_privilege('houfeng_record_deletion_worker','public.record_purge_operations','SELECT')::text`
	if strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, privileges))) != "false|false" {
		t.Fatal("deletion worker gained raw table reads")
	}
	// The old worker already claimed its five-minute lease before the upgrade.
	// Let it expire naturally before counting the normal completion window.
	p8WaitOperationUntil(t, f, operation, time.Now().Add(9*time.Minute))
	code, replay := p8Request(t, f, "POST", "/api/records/"+record+"/permanent-delete", body, headers)
	if code != 202 || replay["operation_id"] != operation || replay["state"] != "online_purged" {
		t.Fatal("predecessor operation replay changed identity")
	}
	freshRecord, freshOperation, freshBody, freshHeaders := issue("fresh")
	p8WaitOperation(t, f, freshOperation)
	db = recoveryDatabase(t, f)
	oldSnapshot, freshSnapshot := workerSnapshot(t, ctx, db, operation), workerSnapshot(t, ctx, db, freshOperation)
	for _, snapshot := range []string{oldSnapshot, freshSnapshot} {
		if !strings.HasPrefix(snapshot, "online_purged|9|") {
			t.Fatalf("missing terminal receipts: %s", snapshot)
		}
	}
	recoveryAssertPurgedRecordAbsent(t, ctx, db, record)
	recoveryAssertPurgedRecordAbsent(t, ctx, db, freshRecord)
	policy := p8Toggle(t, f, true)
	candidateBin := filepath.Join(parent, "candidate-bin")
	if err := os.Mkdir(candidateBin, 0700); err != nil {
		t.Fatal(err)
	}
	backup := recoveryExtractCLI(t, ctx, candidate, candidateBin, "houfeng-backup")
	restore := recoveryExtractCLI(t, ctx, candidate, parent, "houfeng-restore")
	recoveryCLI(t, ctx, "pdf-backup-create", true, backup, append(append([]string{"create"}, backupArgs...), "--archive", archive, "--recipient", identity.Recipient().String())...)
	recoveryCLI(t, ctx, "pdf-backup-verify", true, backup, "verify", "--project-directory", f.work, "--archive", archive, "--identity-file", key)
	target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "target"), project: "hfpdft" + id, operation: "pdft" + id, overlay: f.overlay, targetC88: true, targetC89: true, targetC90: true, targetC91: true, targetC92: f.targetC92}
	t.Cleanup(func() { target.cleanup(t) })
	args := []string{"--project-directory", target.work, "--project-name", target.project, "--archive", archive, "--identity-file", key}
	recoveryCLI(t, ctx, "pdf-restore-plan", true, restore, append([]string{"plan"}, args...)...)
	recoveryCLI(t, ctx, "pdf-restore-apply", true, restore, append([]string{"apply"}, args...)...)
	recoveryCLI(t, ctx, "pdf-restore-verify", true, restore, append([]string{"verify"}, args...)...)
	assertIdentity, assertUnwritten := recoverySameBuildIdentity(t, ctx, target, archive, key, candidate)
	recoveryCLI(t, ctx, "pdf-restore-replay", true, restore, append([]string{"apply"}, args...)...)
	assertUnwritten()
	assertIdentity()
	recoveryCLI(t, ctx, "pdf-restore-replay-verify", true, restore, append([]string{"verify"}, args...)...)
	assertUnwritten()
	assertIdentity()
	f.compose(t, "stop")
	target.origin, target.client, target.password = f.origin, f.client, f.password
	if err := os.MkdirAll(filepath.Join(target.work, "data", "clamav"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, filepath.Join(target.work, "data", "clamav", name), 0644)
	}
	target.compose(t, "up", "-d")
	target.waitHTTP(t)
	target.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	p8AssertRestoredOff(t, target, policy)
	targetDB := recoveryDatabase(t, target)
	for _, item := range []struct {
		record, operation, snapshot string
		body                        map[string]any
		headers                     map[string]string
	}{{record, operation, oldSnapshot, body, headers}, {freshRecord, freshOperation, freshSnapshot, freshBody, freshHeaders}} {
		if got := workerSnapshot(t, ctx, targetDB, item.operation); got != item.snapshot {
			t.Fatalf("restored receipts changed for %s: %s", item.operation, got)
		}
		status, result := p8Request(t, target, "POST", "/api/records/"+item.record+"/permanent-delete", item.body, item.headers)
		if status != 202 || result["operation_id"] != item.operation || result["state"] != "online_purged" {
			t.Fatalf("restored replay changed operation %s", item.operation)
		}
		if got := workerSnapshot(t, ctx, targetDB, item.operation); got != item.snapshot {
			t.Fatalf("replay changed receipts: %s", got)
		}
	}
	t.Logf("C89 pending PDF operation %s and fresh C92 operation %s retained receipts through backup and restore", operation, freshOperation)
}
