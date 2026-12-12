//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"

	"houfeng/internal/center/recordbackup"
)

// recoveryForwardPostRenameReplay reconstructs the durable state immediately
// after rename and before the operation record was advanced to published.
// The deployment, sealed inventory, selection, and all other receipt fields
// are left in place. Call before any stopped-target fixture modifications.
func recoveryForwardPostRenameReplay(t *testing.T, ctx context.Context, binary, target string, verifyArgs, applyArgs []string, assertIdentity func()) {
	t.Helper()
	path := target + ".houfeng-restore/operation.json"
	published := coldSuccessorRead(t, path)
	var receipt struct {
		Version int    `json:"version"`
		Target  string `json:"target"`
		Stage   string `json:"stage"`
	}
	if json.Unmarshal(published, &receipt) != nil || (receipt.Version != 3 && receipt.Version != 4) || receipt.Target != target || receipt.Stage != "published" {
		t.Fatal("post-rename replay requires a published current operation")
	}
	if assertIdentity != nil {
		assertIdentity()
	}
	before := []byte(`"stage":"published"`)
	after := []byte(`"stage":"verified-private"`)
	if bytes.Count(published, before) != 1 {
		t.Fatal("published operation has no unique stage")
	}
	cut := bytes.Replace(published, before, after, 1)
	if err := os.WriteFile(path, cut, 0600); err != nil {
		t.Fatal(err)
	}
	// Mixed-image recovery requires an explicit matching target selection.
	if receipt.Version == 4 {
		recoveryCLIFailure(t, ctx, "forward-post-rename-unselected", "restore target selection differs from the operation", binary, append([]string{"apply"}, verifyArgs...)...)
		if !bytes.Equal(coldSuccessorRead(t, path), cut) {
			t.Fatal("refused post-rename replay changed the operation")
		}
	}
	recoveryCLI(t, ctx, "forward-post-rename-apply", true, binary, append([]string{"apply"}, applyArgs...)...)
	if !bytes.Equal(coldSuccessorRead(t, path), published) {
		t.Fatal("exact post-rename replay did not finish the original receipt")
	}
	if assertIdentity != nil {
		assertIdentity()
	}
	recoveryCLI(t, ctx, "forward-post-rename-verify", true, binary, append([]string{"verify"}, verifyArgs...)...)
	if assertIdentity != nil {
		assertIdentity()
	}
}

type recoveryForwardCutOperation struct {
	Target     string `json:"target"`
	Project    string `json:"project"`
	ID         string `json:"operation_id"`
	Stage      string `json:"stage"`
	Network    string `json:"network"`
	NetworkID  string `json:"network_id"`
	Database   string `json:"database"`
	DatabaseID string `json:"database_id"`
	Identity   struct {
		Build         string `json:"Build"`
		DatabaseImage string `json:"DatabaseImage"`
	} `json:"identity"`
}

// recoveryForwardFailureCuts uses the release archive and candidate CLI from
// the clean mixed fixture. Every restore has its own target and project.
func recoveryForwardFailureCuts(t *testing.T, ctx context.Context, binary, parent, archive, key, candidate string) {
	t.Helper()
	id := coldRandom(t, 8)
	target, project := filepath.Join(parent, "forward-closed-"+id), "hfforwardclosed"+id
	args := []string{"--project-directory", target, "--project-name", project, "--archive", archive, "--identity-file", key}
	selected := recoverySelectedArgs(args, true, candidate)
	log, err := os.OpenFile(filepath.Join("/root/fixture-evidence", "forward-closed-sigkill.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.CommandContext(ctx, binary, append([]string{"apply"}, selected...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finished := false
	var op recoveryForwardCutOperation
	var dbID string
	var holder *exec.Cmd
	var holderDone chan error
	defer func() {
		if !finished {
			_ = cmd.Process.Kill()
			<-done
		}
		if holder != nil {
			_ = holder.Process.Kill()
			<-holderDone
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		run := func(args ...string) ([]byte, error) {
			c := exec.CommandContext(cleanupCtx, "/usr/bin/docker", args...)
			c.Env = cmd.Env
			return c.CombinedOutput()
		}
		if dbID == "" && op.Target == target && op.Project == project && len(op.ID) == 36 && strings.Trim(op.ID, "0123456789abcdef-") == "" {
			out, err := run("ps", "-aq", "--no-trunc", "--filter", "label=houfeng.restore.operation="+op.ID, "--filter", "name=^/"+op.Database+"$")
			ids := strings.Fields(string(out))
			if err == nil && len(ids) == 1 && fenceID.MatchString(ids[0]) {
				dbID = ids[0]
			}
		}
		if dbID != "" {
			out, err := run("inspect", "--format", `{{.Id}}|{{index .Config.Labels "houfeng.restore.operation"}}`, dbID)
			if err != nil || strings.TrimSpace(string(out)) != dbID+"|"+op.ID {
				t.Error("refusing unverified forward-cut database cleanup")
			} else if _, err := run("rm", "-f", dbID); err != nil {
				t.Error("could not remove forward-cut database")
			}
		}
		if op.Network != "" && op.ID != "" {
			out, err := run("network", "inspect", "--format", `{{.Id}}|{{index .Labels "houfeng.restore.operation"}}`, op.Network)
			if err == nil {
				parts := strings.Split(strings.TrimSpace(string(out)), "|")
				if len(parts) != 2 || parts[0] != op.NetworkID || !fenceID.MatchString(parts[0]) || parts[1] != op.ID {
					t.Error("refusing unverified forward-cut network cleanup")
				} else if _, err := run("network", "rm", parts[0]); err != nil {
					t.Error("could not remove forward-cut network")
				}
			}
		}
	}()
	readOp := func() {
		body, err := os.ReadFile(target + ".houfeng-restore/operation.json")
		if err == nil {
			var next recoveryForwardCutOperation
			if json.Unmarshal(body, &next) == nil && next.Target == target && next.Project == project && len(next.ID) == 36 && strings.Trim(next.ID, "0123456789abcdef-") == "" && next.Database == "houfeng-restore-db-"+next.ID && next.Network == "houfeng-restore-"+next.ID {
				op = next
			}
		}
	}
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			finished = true
			t.Fatalf("restore exited before forward cut: %v (see private evidence)", err)
		default:
		}
		readOp()
		if (op.Stage == "database-restored" || op.Stage == "namespace-rebound") && fenceID.MatchString(op.DatabaseID) && fenceID.MatchString(op.NetworkID) {
			out := coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", `{{.Id}}|{{index .Config.Labels "houfeng.restore.operation"}}|{{.State.Running}}`, op.DatabaseID)
			if strings.TrimSpace(string(out)) == op.DatabaseID+"|"+op.ID+"|true" {
				dbID = op.DatabaseID
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	if dbID == "" {
		t.Fatal("isolated database did not start for forward cut")
	}
	// The durable database-restored stage follows the complete dump load. The
	// holder's lock permits readers and writers but blocks the convergence
	// SHARE ROW EXCLUSIVE ledger lock after the predecessor launch is closed.
	const hold = `psql -X -qAt -v ON_ERROR_STOP=1 -U postgres -d houfeng <<'SQL'
begin;
lock table public.schema_migrations in share update exclusive mode;
select pg_sleep(600);
SQL`
	holder = exec.CommandContext(ctx, "/usr/bin/docker", "exec", "--user", "postgres", "--env", "PGAPPNAME=houfeng-forward-cut-holder", dbID, "sh", "-c", hold)
	holder.Env = cmd.Env
	holder.Stdout, holder.Stderr = log, log
	if err := holder.Start(); err != nil {
		holder = nil
		t.Fatal(err)
	}
	holderDone = make(chan error, 1)
	go func(c *exec.Cmd, ch chan error) { ch <- c.Wait() }(holder, holderDone)
	const blockedQuery = `select (not s.opened)::text || '|' || exists (
 select 1 from pg_stat_activity blocked join pg_stat_activity holder on holder.pid=any(pg_blocking_pids(blocked.pid))
 where blocked.usename='houfeng_migrator' and holder.application_name='houfeng-forward-cut-holder'
   and blocked.query ilike '%schema_migrations%')::text
from record_platform_internal.record_birth_launch_state s where s.singleton`
	observed := false
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			finished = true
			t.Fatalf("restore exited before closed launch and ledger block: %v (see private evidence)", err)
		case err := <-holderDone:
			holder = nil
			t.Fatalf("ledger holder exited before forward cut: %v (see private evidence)", err)
		default:
		}
		readOp()
		probe := exec.CommandContext(ctx, "/usr/bin/docker", "exec", "--user", "postgres", dbID, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", blockedQuery)
		probe.Env = cmd.Env
		out, err := probe.Output()
		if err == nil && strings.TrimSpace(string(out)) == "true|true" && op.Stage == "namespace-rebound" {
			observed = true
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if !observed {
		t.Fatal("did not observe the closed launch blocked on the real ledger")
	}
	containerJSON := coldCommand(t, ctx, "/usr/bin/docker", "inspect", dbID)
	var containers []struct {
		ID     string `json:"Id"`
		Image  string `json:"Image"`
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		HostConfig struct {
			PortBindings  map[string]json.RawMessage `json:"PortBindings"`
			RestartPolicy struct {
				Name string `json:"Name"`
			} `json:"RestartPolicy"`
		} `json:"HostConfig"`
		NetworkSettings struct {
			Networks map[string]json.RawMessage `json:"Networks"`
		} `json:"NetworkSettings"`
	}
	if json.Unmarshal(containerJSON, &containers) != nil || len(containers) != 1 || containers[0].ID != dbID || containers[0].Image != op.Identity.DatabaseImage || containers[0].Config.Labels["houfeng.restore.operation"] != op.ID || containers[0].HostConfig.RestartPolicy.Name != "no" || len(containers[0].HostConfig.PortBindings) != 0 || len(containers[0].NetworkSettings.Networks) != 1 || containers[0].NetworkSettings.Networks[op.Network] == nil {
		t.Fatal("forward-cut database identity or isolation changed")
	}
	networkJSON := coldCommand(t, ctx, "/usr/bin/docker", "network", "inspect", op.NetworkID)
	var networks []struct {
		ID       string            `json:"Id"`
		Internal bool              `json:"Internal"`
		Labels   map[string]string `json:"Labels"`
	}
	if json.Unmarshal(networkJSON, &networks) != nil || len(networks) != 1 || networks[0].ID != op.NetworkID || !networks[0].Internal || networks[0].Labels["houfeng.restore.operation"] != op.ID {
		t.Fatal("forward-cut network is not the isolated operation network")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err = <-done
	finished = true
	status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if err == nil || !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("forward restore was not killed at the observed boundary: %v", err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("closed-launch interruption published its target")
	}
	var durable recoveryForwardCutOperation
	body, err := os.ReadFile(target + ".houfeng-restore/operation.json")
	if err != nil || json.Unmarshal(body, &durable) != nil || durable.Target != target || durable.Project != project || durable.ID != op.ID || durable.Stage != "namespace-rebound" || durable.NetworkID != op.NetworkID || durable.DatabaseID != dbID {
		t.Fatal("closed-launch interruption did not retain its observed operation")
	}
	deadline = time.Now().Add(30 * time.Second)
	for {
		status := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", `{{.Id}}|{{.State.Running}}|{{.HostConfig.RestartPolicy.Name}}|{{index .Config.Labels "houfeng.restore.operation"}}`, dbID)))
		if status == dbID+"|false|no|"+op.ID {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("watchdog did not stop the exact closed-launch database without restart")
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
	recoveryCLIFailure(t, ctx, "forward-closed-reuse", "restore operation already exists or cannot be created; use a new empty target", binary, append([]string{"apply"}, selected...)...)

	fresh, freshProject := filepath.Join(parent, "forward-fresh-"+id), "hfforwardfresh"+id
	freshArgs := []string{"--project-directory", fresh, "--project-name", freshProject, "--archive", archive, "--identity-file", key}
	recoveryCLI(t, ctx, "forward-after-closed-apply", true, binary, append([]string{"apply"}, recoverySelectedArgs(freshArgs, true, candidate)...)...)
	recoveryCLI(t, ctx, "forward-after-closed-verify", true, binary, append([]string{"verify"}, freshArgs...)...)
	if ids := strings.Fields(string(coldCommand(t, ctx, "/usr/bin/docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+freshProject))); len(ids) != 0 {
		t.Fatal("fresh forward restore published a running deployment")
	}
	// The disposable successful destination isolates this deliberate disk edit
	// from the fixture's stopped-target inventory and later application checks.
	selectionPath := fresh + ".houfeng-restore/forward-selection.json"
	selection := coldSuccessorRead(t, selectionPath)
	if err := os.WriteFile(selectionPath, append(append([]byte(nil), selection...), ' '), 0440); err != nil {
		t.Fatal(err)
	}
	recoveryCLIFailure(t, ctx, "forward-selection-tampered", "forward restore selection changed", binary, append([]string{"verify"}, freshArgs...)...)

	// This archive and v1 receipt are both produced by the actual released
	// controller; the candidate independently verifies that stopped receipt.
	legacyBin := filepath.Join(parent, "legacy-cli-"+id)
	if err := os.Mkdir(legacyBin, 0700); err != nil {
		t.Fatal(err)
	}
	released := recoveryExtractCLI(t, ctx, recoverySourceImage, legacyBin, "houfeng-restore")
	legacy, legacyProject := filepath.Join(parent, "legacy-v1-"+id), "hflegacyv1"+id
	legacyArgs := []string{"--project-directory", legacy, "--project-name", legacyProject, "--archive", archive, "--identity-file", key}
	recoveryCLI(t, ctx, "forward-legacy-release-apply", true, released, append([]string{"apply"}, legacyArgs...)...)
	var legacyReceipt struct {
		Version int    `json:"version"`
		Stage   string `json:"stage"`
		Target  string `json:"target"`
	}
	if json.Unmarshal(coldSuccessorRead(t, legacy+".houfeng-restore/operation.json"), &legacyReceipt) != nil || legacyReceipt.Version != 1 || legacyReceipt.Stage != "published" || legacyReceipt.Target != legacy {
		t.Fatal("released restore did not produce a published v1 receipt")
	}
	recoveryForwardScopeArchives(t, ctx, binary, parent, archive, key, candidate)
	recoveryCLI(t, ctx, "forward-legacy-candidate-verify", true, binary, append([]string{"verify"}, legacyArgs...)...)
}

// recoveryForwardScopeArchives modifies only a private copy of the authenticated
// producer dump. Each bundle retains the producer's identity, assets and sidecars.
func recoveryForwardScopeArchives(t *testing.T, ctx context.Context, binary, parent, archive, key, candidate string) {
	t.Helper()
	id := coldRandom(t, 8)
	work := filepath.Join(parent, "forward-scope-"+id)
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	stage := filepath.Join(work, "stage")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	producer, err := recordbackup.OpenComposeBundle(ctx, archive, stage, key)
	if err != nil {
		t.Fatal(err)
	}
	keyBytes, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := age.ParseX25519Identity(strings.TrimSpace(string(keyBytes)))
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(work, "postgres")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	fixtureLabel := "forward-scope-" + id
	db := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "create", "--pull=never", "--network=none", "--label", "com.houfeng.fixture="+fixtureLabel, "--mount", "type=bind,src="+data+",dst=/var/lib/postgresql/data", "-e", "POSTGRES_HOST_AUTH_METHOD=trust", producer.Identity.DatabaseImage)))
	if !fenceID.MatchString(db) {
		t.Fatal("invalid scope fixture database identity")
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(cleanupCtx, "/usr/bin/docker", "inspect", "--format", `{{.Id}}|{{index .Config.Labels "com.houfeng.fixture"}}`, db).Output()
		if err != nil || strings.TrimSpace(string(out)) != db+"|"+fixtureLabel {
			t.Error("refusing unverified scope fixture cleanup")
			return
		}
		if err := exec.CommandContext(cleanupCtx, "/usr/bin/docker", "rm", "-f", db).Run(); err != nil {
			t.Error("could not remove scope fixture database")
		}
	})
	coldCommand(t, ctx, "/usr/bin/docker", "start", db)
	recoveryForwardWaitPostgres(t, ctx, db)
	roles, err := os.ReadFile(filepath.Join(stage, "roles.sql"))
	if err != nil || bytes.Count(roles, []byte("CREATE ROLE postgres;")) != 1 {
		t.Fatal("producer globals do not contain the expected postgres role")
	}
	// The fixture cluster already has postgres. All other globals are the
	// authenticated producer's real role definitions and password verifiers.
	roles = bytes.Replace(roles, []byte("CREATE ROLE postgres;"), nil, 1)
	recoveryForwardDockerStream(t, ctx, bytes.NewReader(roles), nil, "exec", "-i", db, "psql", "-X", "-U", "postgres", "-d", "postgres", "--set=ON_ERROR_STOP=1")
	dump, err := os.Open(filepath.Join(stage, "database.dump"))
	if err != nil {
		t.Fatal(err)
	}
	recoveryForwardDockerStream(t, ctx, dump, nil, "exec", "-i", db, "pg_restore", "-U", "postgres", "-d", "postgres", "--create", "--exit-on-error")
	if err := dump.Close(); err != nil {
		t.Fatal(err)
	}
	// These values also establish that the archived namespace and launch were
	// not rebound or transitioned before the ordinary-scope rejection.
	const stateSQL = `select (select count(*) from public.source_authority_admission)::text || '|' ||
 (select count(*) from record_platform_internal.record_birth_lineage)::text || '|' ||
 (select count(*) from public.record_platform_domain_identity)::text || '|' ||
 (select namespace_id::text || '|' || current_incarnation_id::text from public.local_blob_namespaces) || '|' ||
 (select count(*)::text from public.local_blob_restore_provenance) || '|' ||
 (select opened::text || '|' || revision::text || '|' || encode(manifest_digest,'hex') || '|' || md5(encode(center_binding,'hex') || encode(processor_binding,'hex')) from record_platform_internal.record_birth_launch_state where singleton) || '|' ||
 (select md5(row_to_json(s)::text) from record_platform_internal.compose_membership_transition s where singleton) || '|' ||
 (select max(name) from public.schema_migrations)`
	baseline := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, stateSQL)))
	if !strings.HasPrefix(baseline, "0|0|0|") || !strings.HasSuffix(baseline, "|0083_compose_local_restore.sql") {
		t.Fatal("producer dump is not an ordinary source")
	}
	cases := []struct {
		name, insert, remove, counts, refusal string
	}{
		{"source", `insert into public.source_authority_admission(deployment_id,witness_domain_id,witness_system_identifier,witness_database_oid,witness_database_name,witness_identity_epoch,generation,mode) select deployment_id,'rd-'||repeat('b',64),'1',1,'fixture',1,1,'closed' from public.deployment_contract_state where project_id='default'`, `delete from public.source_authority_admission`, "1|0|0|", "restore launch readback: Compose birth launch verification failed"},
		{"birth", `insert into record_platform_internal.record_birth_lineage(authority_id,lineage_id) values ('rd-'||repeat('a',64),'bl-'||repeat('b',64))`, "", "0|1|0|", "restore launch readback: Compose birth launch verification failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recoveryFixtureSQL(t, ctx, db, tc.insert)
			if tc.remove != "" {
				t.Cleanup(func() { recoveryFixtureSQL(t, ctx, db, tc.remove) })
			}
			wantState := tc.counts + strings.TrimPrefix(baseline, "0|0|0|")
			if got := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, stateSQL))); got != wantState {
				t.Fatal("fixture did not insert exactly the selected scope row")
			}
			f, err := os.OpenFile(filepath.Join(stage, "database.dump"), os.O_WRONLY|os.O_TRUNC, 0)
			if err != nil {
				t.Fatal(err)
			}
			recoveryForwardDockerStream(t, ctx, nil, f, "exec", "--user", "postgres", db, "pg_dump", "--format=custom", "--no-password", "-U", "postgres", "-d", "houfeng")
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			modified := filepath.Join(work, tc.name+".age")
			sealed, err := recordbackup.SealComposeBundle(ctx, stage, modified, identity.Recipient().String(), producer.Identity, producer.AgentState.OmittedActiveSessions...)
			if err != nil {
				t.Fatal(err)
			}
			verified, err := recordbackup.OpenComposeBundle(ctx, modified, "", key)
			if err != nil || verified.ManifestSHA256 != sealed.ManifestSHA256 || verified.Identity != producer.Identity || verified.Files != producer.Files || verified.ManifestSHA256 == producer.ManifestSHA256 {
				t.Fatal("modified bundle did not authenticate as a distinct producer archive")
			}
			target, project := filepath.Join(parent, "forward-scope-"+tc.name+"-"+id), "hfsc"+tc.name+id
			args := []string{"--project-directory", target, "--project-name", project, "--archive", modified, "--identity-file", key}
			selected := recoverySelectedArgs(args, true, candidate)
			recoveryCLI(t, ctx, "forward-scope-"+tc.name+"-plan", true, binary, append([]string{"plan"}, selected...)...)
			t.Cleanup(func() { recoveryForwardScopeCleanup(t, target, project) })
			recoveryCLIFailure(t, ctx, "forward-scope-"+tc.name+"-apply", "Docker run:", binary, append([]string{"apply"}, selected...)...)
			var op recoveryForwardCutOperation
			if err := json.Unmarshal(coldSuccessorRead(t, target+".houfeng-restore/operation.json"), &op); err != nil || op.Target != target || op.Project != project || op.Stage != "database-restored" || len(op.ID) != 36 || strings.Trim(op.ID, "0123456789abcdef-") != "" || op.Database != "houfeng-restore-db-"+op.ID || op.Network != "houfeng-restore-"+op.ID || !fenceID.MatchString(op.DatabaseID) || !fenceID.MatchString(op.NetworkID) || op.Identity.Build != producer.Identity.Build {
				t.Fatal("scope refusal did not retain the exact restored database operation")
			}
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				t.Fatal("scope refusal published the target")
			}
			if ids := strings.Fields(string(coldCommand(t, ctx, "/usr/bin/docker", "ps", "-aq", "--filter", "label=com.docker.compose.project="+project))); len(ids) != 0 {
				t.Fatal("scope refusal left a runnable Compose target")
			}
			status := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", `{{.Id}}|{{.State.Running}}|{{.HostConfig.RestartPolicy.Name}}|{{index .Config.Labels "houfeng.restore.operation"}}`, op.DatabaseID)))
			if status != op.DatabaseID+"|false|no|"+op.ID {
				t.Fatal("scope refusal did not stop the exact isolated database")
			}
			// The preceding Docker run prepares all four fence anchors. Their
			// presence distinguishes namespace refusal from that earlier step.
			for _, anchor := range []string{"intent", "effects", "center", "processor"} {
				path := filepath.Join(target+".houfeng-restore", "bundle", "deployment", "maintenance", "backup", anchor)
				info, err := os.Lstat(path)
				if err != nil || !info.Mode().IsRegular() {
					t.Fatal("scope refusal occurred before storage preparation")
				}
			}
			network := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "network", "inspect", "--format", `{{.Id}}|{{.Internal}}|{{index .Labels "houfeng.restore.operation"}}`, op.Network)))
			if network != op.NetworkID+"|true|"+op.ID {
				t.Fatal("scope refusal did not retain its isolated operation network")
			}
			coldCommand(t, ctx, "/usr/bin/docker", "start", op.DatabaseID)
			recoveryForwardWaitPostgres(t, ctx, op.DatabaseID)
			if got := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, op.DatabaseID, stateSQL))); got != wantState {
				t.Fatal("scope refusal changed the archived namespace or launch state")
			}
			recoveryForwardScopeQualification(t, ctx, target, op, tc.name, tc.refusal)
			if got := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, op.DatabaseID, stateSQL))); got != wantState {
				t.Fatal("scope qualification changed the archived namespace or launch state")
			}
		})
	}
}

func recoveryForwardDockerStream(t *testing.T, ctx context.Context, input io.Reader, output *os.File, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	if input != nil {
		cmd.Stdin = input
	}
	if output != nil {
		cmd.Stdout = output
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		coldWrite(t, "/root/fixture-evidence/forward-scope-docker-error.log", stderr.Bytes(), 0600)
		t.Fatalf("scope fixture docker command failed: %v (see private evidence)", err)
	}
}

func recoveryForwardWaitPostgres(t *testing.T, ctx context.Context, db string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		cmd := exec.CommandContext(ctx, "/usr/bin/docker", "exec", db, "pg_isready", "-h", "127.0.0.1", "-U", "postgres", "-d", "postgres")
		if cmd.Run() == nil {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Second):
		}
	}
	t.Fatal("scope fixture PostgreSQL did not become ready")
}

// Repeat the released controller's exact namespace preflight against the
// stopped operation's database, retaining its diagnostic in private evidence.
func recoveryForwardScopeQualification(t *testing.T, ctx context.Context, target string, op recoveryForwardCutOperation, name, refusal string) {
	t.Helper()
	dir := filepath.Join(target+".houfeng-restore", "bundle", "deployment")
	data := filepath.Join(dir, "data")
	mount := func(source, dest string, readonly bool) string {
		value := "type=bind,src=" + source + ",dst=" + dest
		if readonly {
			value += ",readonly"
		}
		return value
	}
	args := []string{"run", "--rm", "--pull=never", "--network", op.Network, "--user", "0:0", "--cap-drop=ALL", "--cap-add=CHOWN", "--cap-add=DAC_OVERRIDE", "--cap-add=FOWNER", "--security-opt=no-new-privileges", "--read-only",
		"--mount", mount(filepath.Join(data, "attachments"), "/var/lib/houfeng/attachments", false),
		"--mount", mount(filepath.Join(data, "local-namespace-init"), "/var/lib/houfeng/local-namespace-init", false),
		"--mount", mount(filepath.Join(data, "records-authority"), "/var/lib/houfeng/records-authority", true),
		"--mount", mount(filepath.Join(data, "center-config"), "/var/lib/houfeng/center-config", true),
		"--mount", mount(filepath.Join(data, "secrets", "db-init"), "/run/houfeng-restore/db-init", true),
		"--mount", mount(filepath.Join(data, "secrets", "processor"), "/run/houfeng-restore/processor", true),
		"--mount", mount(filepath.Join(data, "secrets", "local-namespace-init"), "/run/houfeng-restore/local-namespace-init", true),
		"--mount", mount(filepath.Join(data, "secrets", "db-init", "houfeng_migrator_password"), "/run/secrets/houfeng_migrator_password", true),
		"--mount", mount(filepath.Join(data, "secrets", "local-namespace-init", "houfeng_platform_admin_password"), "/run/secrets/houfeng_platform_admin_password", true),
		"--mount", mount(filepath.Join(target+".houfeng-restore", "intent.json"), "/run/houfeng-restore/intent.json", true),
		"--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", op.Identity.Build, "deploy-restore-local-namespace", "--scope", "compose"}
	recoveryCLIFailure(t, ctx, "forward-scope-"+name+"-qualification", refusal, "/usr/bin/docker", args...)
}

func recoveryForwardScopeCleanup(t *testing.T, target, project string) {
	t.Helper()
	body, err := os.ReadFile(target + ".houfeng-restore/operation.json")
	if os.IsNotExist(err) {
		return
	}
	var op recoveryForwardCutOperation
	if err != nil || json.Unmarshal(body, &op) != nil || op.Target != target || op.Project != project || len(op.ID) != 36 || strings.Trim(op.ID, "0123456789abcdef-") != "" || op.Database != "houfeng-restore-db-"+op.ID || op.Network != "houfeng-restore-"+op.ID {
		t.Error("refusing unverified scope operation cleanup")
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !fenceID.MatchString(op.DatabaseID) {
		out, err := exec.CommandContext(cleanupCtx, "/usr/bin/docker", "ps", "-aq", "--no-trunc", "--filter", "label=houfeng.restore.operation="+op.ID, "--filter", "name=^/"+op.Database+"$").Output()
		ids := strings.Fields(string(out))
		if err == nil && len(ids) == 1 && fenceID.MatchString(ids[0]) {
			op.DatabaseID = ids[0]
		}
	}
	if !fenceID.MatchString(op.NetworkID) {
		out, err := exec.CommandContext(cleanupCtx, "/usr/bin/docker", "network", "inspect", "--format", `{{.Id}}|{{index .Labels "houfeng.restore.operation"}}`, op.Network).Output()
		parts := strings.Split(strings.TrimSpace(string(out)), "|")
		if err == nil && len(parts) == 2 && fenceID.MatchString(parts[0]) && parts[1] == op.ID {
			op.NetworkID = parts[0]
		}
	}
	if fenceID.MatchString(op.DatabaseID) {
		out, err := exec.CommandContext(cleanupCtx, "/usr/bin/docker", "inspect", "--format", `{{.Id}}|{{index .Config.Labels "houfeng.restore.operation"}}`, op.DatabaseID).Output()
		if err != nil || strings.TrimSpace(string(out)) != op.DatabaseID+"|"+op.ID {
			t.Error("refusing unverified scope database cleanup")
		} else if err := exec.CommandContext(cleanupCtx, "/usr/bin/docker", "rm", "-f", op.DatabaseID).Run(); err != nil {
			t.Error("could not remove scope database")
		}
	}
	if fenceID.MatchString(op.NetworkID) {
		out, err := exec.CommandContext(cleanupCtx, "/usr/bin/docker", "network", "inspect", "--format", `{{.Id}}|{{index .Labels "houfeng.restore.operation"}}`, op.NetworkID).Output()
		if err != nil || strings.TrimSpace(string(out)) != op.NetworkID+"|"+op.ID {
			t.Error("refusing unverified scope network cleanup")
		} else if err := exec.CommandContext(cleanupCtx, "/usr/bin/docker", "network", "rm", op.NetworkID).Run(); err != nil {
			t.Error("could not remove scope network")
		}
	}
}
