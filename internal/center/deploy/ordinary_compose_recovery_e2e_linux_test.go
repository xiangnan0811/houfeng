//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
	"golang.org/x/sys/unix"
	"houfeng/agent/syncqueue"
	"houfeng/internal/contracts/agentapi"
)

// This runs only inside the private nested Docker daemon created by the runner.
// The source and destination use the candidate's actual executables and assets.
func TestOrdinaryComposeRecoveryE2E(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_E2E") != "1" {
		t.Skip("requires the isolated ordinary Compose recovery fixture")
	}
	if os.Geteuid() != 0 {
		t.Fatal("fixture requires root in its owned nested Docker host")
	}
	candidate := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if !strings.HasPrefix(candidate, "sha256:") || len(candidate) != 71 {
		t.Fatal("fixture requires an immutable candidate image")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Minute)
	defer cancel()
	id := coldRandom(t, 8)
	parent := "/srv/houfeng-recovery-" + id
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0755); err != nil {
		t.Fatal(err)
	}
	source := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "source"), project: "hfrecoverys" + id, operation: "recoverys" + id, password: coldRandom(t, 24), overlay: "compose.proxy-network.yaml"}
	target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "target"), project: "hfrecoveryt" + id, operation: "recoveryt" + id, overlay: "compose.proxy-network.yaml"}
	t.Cleanup(func() { source.cleanup(t); target.cleanup(t) })
	for _, dir := range []string{source.work, source.work + "/data", source.work + "/data/clamav"} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chown(source.work, 0, 10001); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{source.work + "/optional-secrets", source.work + "/optional-secrets/comparison-keyring", source.work + "/optional-secrets/s3"} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(dir, 10001, 10001); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll("/root/fixture-evidence", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"compose.yaml", "compose.proxy-network.yaml", "compose.proxy-host.yaml"} {
		coldCopy(t, "/root/fixture-input/"+name, filepath.Join(source.work, name), 0644)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, source.work+"/data/clamav/"+name, 0644)
	}
	source.proxyNetwork = source.project + "-proxy"
	target.proxyNetwork = target.project + "-proxy"
	coldCommand(t, ctx, "/usr/bin/docker", "network", "create", "--label", "com.houfeng.fixture="+source.project, source.proxyNetwork)
	coldCommand(t, ctx, "/usr/bin/docker", "network", "create", "--label", "com.houfeng.fixture="+target.project, target.proxyNetwork)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	proxyName := source.project + "-proxy-client"
	coldCommand(t, ctx, "/usr/bin/docker", "run", "--detach", "--name", proxyName, "--label", "com.houfeng.fixture="+source.project, "--network", source.proxyNetwork, "--publish", fmt.Sprintf("127.0.0.1:%d:18080", port), "--mount", "type=bind,source=/usr/local/libexec/houfeng-fixture/deploy.test,destination=/fixture.test,readonly", "--env", "HOUFENG_ORDINARY_PROXY_HELPER=1", "--entrypoint", "/fixture.test", "postgres:16.12", "-test.run=^TestOrdinaryColdProxyHelper$", "-test.timeout=90m")
	upstream, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	source.proxy = httptest.NewUnstartedServer(httputil.NewSingleHostReverseProxy(upstream))
	source.proxy.StartTLS()
	defer source.proxy.Close()
	source.origin = source.proxy.URL
	roots := x509.NewCertPool()
	roots.AddCert(source.proxy.Certificate())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	source.client = &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	env := fmt.Sprintf("COMPOSE_PROJECT_NAME=%s\nHOUFENG_IMAGE=%s\nHOUFENG_PUBLIC_BASE_URL=%s\nHOUFENG_INITIAL_USERNAME=coldfixture\nCOMPOSE_FILE=compose.yaml:compose.proxy-network.yaml\nHOUFENG_PROXY_NETWORK=%s\n", source.project, candidate, source.origin, source.proxyNetwork)
	for _, key := range []string{"POSTGRES_BOOTSTRAP_PASSWORD", "HOUFENG_RUNTIME_PASSWORD", "HOUFENG_PLATFORM_ADMIN_PASSWORD", "HOUFENG_RECORD_DELETION_WORKER_PASSWORD", "HOUFENG_MIGRATOR_PASSWORD", "HOUFENG_SESSION_HMAC_KEY"} {
		env += key + "=" + coldRandom(t, 32) + "\n"
	}
	env += "HOUFENG_INITIAL_PASSWORD=" + source.password + "\n"
	coldWrite(t, source.work+"/.env", []byte(env), 0600)
	source.compose(t, "up", "-d")
	source.waitHTTP(t)
	source.login(t)
	subject := coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "recovery source", "lifecycle_status": "active"}, nil))
	subjectID := coldString(t, subject, "vps_id")
	body := "# Durable before recovery\n" + coldRandom(t, 16)
	recordID, attachmentID, content := recoveryCreateRecord(t, source, subjectID, body, "before", true)
	discardDraft, discardAttachment, discardContent := recoveryCreateRecord(t, source, subjectID, "# Restored draft to discard", "discard", false)
	agentDir, agentSession, agentToken, agentQueue := recoveryPrepareAgent(t, source, parent, subjectID)
	sourceDB := recoveryDatabase(t, source)
	discardKey := fmt.Sprintf("sha256/%x", sha256.Sum256(discardContent))
	// Set the age of only this synthetic, still-referenced object so the real
	// worker's orphan grace elapses before the target releases its final ref.
	aged := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, sourceDB, `begin;
alter table public.blob_objects disable trigger blob_objects_reject_update;
with aged as (update public.blob_objects set created_at=clock_timestamp()-interval '48 hours'
 where blob_key='`+discardKey+`' returning 1) select count(*) from aged;
set constraints all immediate;
alter table public.blob_objects enable trigger blob_objects_reject_update;
commit;`)))
	if aged != "1" {
		t.Fatal("could not age the single referenced fixture object")
	}
	sourceSystem := recoverySystemID(t, ctx, sourceDB)
	sourceMarker, err := os.ReadFile(source.work + "/data/attachments/.houfeng-local-namespace")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	keyPath, wrongPath, archive := parent+"/identity", parent+"/wrong-identity", parent+"/recovery.age"
	coldWrite(t, keyPath, []byte(identity.String()+"\n"), 0600)
	coldWrite(t, wrongPath, []byte(wrong.String()+"\n"), 0600)
	backup := recoveryExtractCLI(t, ctx, candidate, parent, "houfeng-backup")
	restore := recoveryExtractCLI(t, ctx, candidate, parent, "houfeng-restore")
	backupArgs := []string{"--project-directory", source.work, "--project-name", source.project, "--agent-state-directory", agentDir}
	recoveryCLI(t, ctx, "backup-plan", true, backup, append([]string{"plan"}, backupArgs...)...)
	createArgs := append(append([]string{"create"}, backupArgs...), "--archive", archive, "--recipient", identity.Recipient().String())
	recoveryCaptureWithLiveReads(t, ctx, source, attachmentID, content, backup, "backup-create", createArgs)
	recoveryCLI(t, ctx, "backup-verify", true, backup, "verify", "--project-directory", source.work, "--archive", archive, "--identity-file", keyPath)
	recoveryCLIFailure(t, ctx, "wrong-key", "invalid or inaccessible compose bundle", backup, "verify", "--archive", archive, "--identity-file", wrongPath)
	truncated, err := os.ReadFile(archive)
	coldWrite(t, parent+"/truncated-identity", []byte(identity.String()[:20]+"\n"), 0600)
	recoveryCLIFailure(t, ctx, "truncated-key", "invalid or inaccessible compose bundle", backup, "verify", "--archive", archive, "--identity-file", parent+"/truncated-identity")
	if err != nil || len(truncated) < 100 {
		t.Fatal("missing encrypted recovery archive")
	}
	coldWrite(t, parent+"/truncated.age", truncated[:len(truncated)/2], 0600)
	recoveryCLIFailure(t, ctx, "truncated", "invalid or inaccessible compose bundle", backup, "verify", "--archive", parent+"/truncated.age", "--identity-file", keyPath)
	args := []string{"--project-directory", target.work, "--project-name", target.project, "--archive", archive, "--identity-file", keyPath}
	nonempty := parent + "/nonempty"
	if err := os.Mkdir(nonempty, 0700); err != nil {
		t.Fatal(err)
	}
	coldWrite(t, nonempty+"/sentinel", []byte("untouched"), 0600)
	recoveryCLIFailure(t, ctx, "nonempty", "restore target is not a new empty directory", restore, "apply", "--project-directory", nonempty, "--project-name", "hfnonempty"+id, "--archive", archive, "--identity-file", keyPath)
	if b, err := os.ReadFile(nonempty + "/sentinel"); err != nil || string(b) != "untouched" {
		t.Fatal("nonempty target changed")
	}
	interrupted := parent + "/interrupted"
	interruptedArgs := []string{"--project-directory", interrupted, "--project-name", "hfinterrupted" + id, "--archive", parent + "/truncated.age", "--identity-file", keyPath}
	recoveryCLIFailure(t, ctx, "interrupted-apply", "invalid or inaccessible compose bundle", restore, append([]string{"apply"}, interruptedArgs...)...)
	operationBytes, err := os.ReadFile(interrupted + ".houfeng-restore/operation.json")
	var interruptedOperation struct {
		Target  string `json:"target"`
		Project string `json:"project"`
		Stage   string `json:"stage"`
	}
	if err != nil || json.Unmarshal(operationBytes, &interruptedOperation) != nil || interruptedOperation.Target != interrupted || interruptedOperation.Project != "hfinterrupted"+id || interruptedOperation.Stage != "created" {
		t.Fatal("failed restore did not retain its created operation at the archive boundary")
	}
	if _, err := os.Lstat(interrupted); !os.IsNotExist(err) {
		t.Fatal("failed restore published a target")
	}
	recoveryCLIFailure(t, ctx, "interrupted-refusal", "restore operation already exists or cannot be created; use a new empty target", restore, "apply", "--project-directory", interrupted, "--project-name", "hfinterrupted"+id, "--archive", archive, "--identity-file", keyPath)
	recoveryCLI(t, ctx, "restore-plan", true, restore, append([]string{"plan"}, args...)...)
	recoveryCLI(t, ctx, "restore-apply", true, restore, append([]string{"apply"}, args...)...)
	recoveryCLI(t, ctx, "restore-verify", true, restore, append([]string{"verify"}, args...)...)
	handoff := target.work + ".houfeng-restore/bundle/agents/" + agentSession
	handoffToken, err := os.ReadFile(handoff + "/sync-token")
	if err != nil {
		t.Fatal("restored Agent credentials unavailable")
	}
	var credentials struct {
		Instance string `json:"monitoring_instance_id"`
		Token    string `json:"sync_token"`
	}
	if json.Unmarshal(handoffToken, &credentials) != nil || credentials.Token != agentToken {
		t.Fatal("restored Agent credentials changed")
	}
	handoffQueue, err := os.ReadFile(handoff + "/sync-queue.json")
	if err != nil || !bytes.Equal(handoffQueue, agentQueue) {
		t.Fatal("restored Agent queue changed")
	}
	state, _, entries, err := syncqueue.DecodeRecoverySnapshot(handoffQueue)
	if err != nil || state.SessionID != agentSession || len(entries) != 1 || credentials.Instance != entries[0].Request.MonitoringInstanceID {
		t.Fatal("restored Agent queue is not replayable")
	}
	if ids := strings.Fields(string(coldCommand(t, ctx, "/usr/bin/docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+target.project))); len(ids) != 0 {
		t.Fatal("restore published a running deployment")
	}
	targetMarker, err := os.ReadFile(target.work + "/data/attachments/.houfeng-local-namespace")
	if err != nil || bytes.Equal(sourceMarker, targetMarker) {
		t.Fatal("restored local namespace was not rebound")
	}
	// The public URL and session key remain unchanged. Only fixture network and
	// project selection change so source and destination never share a proxy network.
	targetEnv, err := os.ReadFile(target.work + "/.env")
	if err != nil {
		t.Fatal(err)
	}
	targetEnv = bytes.ReplaceAll(targetEnv, []byte("COMPOSE_PROJECT_NAME="+source.project+"\n"), []byte("COMPOSE_PROJECT_NAME="+target.project+"\n"))
	targetEnv = bytes.ReplaceAll(targetEnv, []byte("HOUFENG_PROXY_NETWORK="+source.proxyNetwork+"\n"), []byte("HOUFENG_PROXY_NETWORK="+target.proxyNetwork+"\n"))
	if err := os.WriteFile(target.work+"/.env", targetEnv, 0600); err != nil {
		t.Fatal(err)
	}
	// The scanner database is an external fixture input, not part of the bundle.
	if err := os.MkdirAll(target.work+"/data/clamav", 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, target.work+"/data/clamav/"+name, 0644)
	}
	source.compose(t, "stop")
	coldCommand(t, ctx, "/usr/bin/docker", "network", "disconnect", source.proxyNetwork, proxyName)
	coldCommand(t, ctx, "/usr/bin/docker", "network", "connect", target.proxyNetwork, proxyName)
	target.origin, target.client, target.password = source.origin, source.client, source.password
	target.compose(t, "up", "-d")
	target.waitHTTP(t)
	target.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	old := coldJSON(t, target.requestHTTP(t, 200, "GET", "/api/records/"+recordID, nil, nil))
	current, ok := old["current"].(map[string]any)
	if !ok || coldString(t, current, "body_markdown") != body {
		t.Fatal("restored record differs from the source")
	}
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("restored attachment differs from source")
	}
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+discardAttachment+"/content", nil, nil), discardContent) {
		t.Fatal("restored draft attachment differs from source")
	}
	target.requestHTTP(t, 204, "DELETE", "/api/record-drafts/"+discardDraft, nil, nil)
	for _, route := range []string{"permanent-delete-preview", "permanent-delete"} {
		closed := coldJSON(t, target.requestHTTP(t, 503, "POST", "/api/records/"+recordID+"/"+route, map[string]any{}, nil))
		if coldString(t, closed, "code") != "deletion_safety_unavailable" {
			t.Fatal("permanent deletion is not closed")
		}
	}
	target.login(t)
	recoveryCreateRecord(t, target, subjectID, "# New restored attachment\n"+coldRandom(t, 8), "after", true)
	targetDB := recoveryDatabase(t, target)
	recoveryReplayAgent(t, target, targetDB, credentials.Token, entries[0].Request)
	if strings.Trim(discardAttachment, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		t.Fatal("invalid attachment identity")
	}
	remaining := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", targetDB, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", "select count(*) from public.record_attachments where attachment_id='"+discardAttachment+"'")))
	if remaining != "0" {
		t.Fatal("discarded restored draft retained its attachment reference")
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		// A single deletion can settle more than one write obligation for the
		// same content. Count persisted deletion tasks, rather than joined rows.
		completed := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, targetDB, `select count(distinct g.deletion_id)
from public.blob_gc_deletions g join public.local_blob_gc_obligations l using (deletion_id)
join public.record_write_obligations o using (obligation_id)
where g.blob_key='`+discardKey+`' and g.deletion_state='completed' and g.physical_delete_result='deleted'
 and g.incarnation_id<>o.incarnation_id and o.quota_settled_at is not null and g.receipt_digest=o.cleanup_receipt`)))
		if completed == "1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ordinary processor did not settle the discarded restored object: receipts=%s", completed)
		}
		time.Sleep(time.Second)
	}
	if _, err := os.Lstat(filepath.Join(target.work, "data", "attachments", discardKey)); !os.IsNotExist(err) {
		t.Fatal("ordinary processor left the discarded restored bytes on disk")
	}
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("ordinary cleanup changed the retained attachment")
	}
	t.Log("ordinary processor reclaimed the last-reference release after rebind and settled quota with the historical obligation")
	if targetDB == sourceDB || recoverySystemID(t, ctx, targetDB) == sourceSystem {
		t.Fatal("source and destination database identities are not distinct")
	}
	authority := strings.Fields(string(target.compose(t, "ps", "--quiet", "houfeng-record-authority")))
	if len(authority) != 1 {
		t.Fatal("restored authority is not running")
	}
	recoveryKillRestore(t, ctx, restore, parent+"/killed", "hfkill"+id, archive, keyPath)
}

// The predecessor is a locally loaded, immutable v1.31.0 release. Its CLEAN
// installation is enrolled by the candidate's real cold controller before the
// independently extracted backup and restore executables are exercised.
func TestManagedOrdinaryComposeRecoveryE2E(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_E2E") != "1" {
		t.Skip("requires the isolated ordinary Compose recovery fixture")
	}
	const release = "sha256:ef5fbf0e3e810832e1021d9e556cd1e371c9f60deb846fd93b903d9fbbff2938"
	candidate := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if os.Geteuid() != 0 || !strings.HasPrefix(candidate, "sha256:") || len(candidate) != 71 || candidate == release {
		t.Fatal("requires root and distinct immutable release and candidate images")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Minute)
	defer cancel()
	t.Setenv("HOUFENG_ORDINARY_COLD_RELEASE_IMAGE", release)
	source := newOrdinaryColdFixtureMode(t, ctx, release, candidate, "network")
	defer source.proxy.Close()
	// The generic cold fixture only needs empty bind mount points; recovery
	// also verifies the ordinary optional-secret directory ownership.
	for _, dir := range []string{"optional-secrets", "optional-secrets/comparison-keyring", "optional-secrets/s3"} {
		path := filepath.Join(source.work, dir)
		if err := os.Chown(path, 10001, 10001); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	source.login(t)
	// Set the target image before sealing the request's environment commitment.
	envPath := filepath.Join(source.work, ".env")
	env := coldSuccessorRead(t, envPath)
	updated := bytes.Replace(env, []byte("HOUFENG_IMAGE="+release+"\n"), []byte("HOUFENG_IMAGE="+candidate+"\n"), 1)
	if bytes.Equal(env, updated) {
		t.Fatal("could not select candidate image in fixture environment")
	}
	coldWrite(t, envPath, updated, 0600)
	request, err := ordinaryReadRequestFile(source.request)
	if err != nil {
		t.Fatal(err)
	}
	request.ManagedLocalBoot = true
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	coldWrite(t, source.request, append(body, '\n'), 0600)
	source.coldRunUpgrade(t, ctx, "recovery-managed-enrollment")
	source.waitHTTP(t)
	source.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	intent := source.coldIntent(t)
	if intent.ManagedBoot == nil || intent.Request.TargetImageID != candidate || coldDisposition(filepath.Join(source.work, "maintenance", "ordinary", "disposition.json")) != "COMMITTED_READY_FOR_RESTART" {
		t.Fatal("cold enrollment did not leave the candidate managed and READY")
	}
	id := coldRandom(t, 8)
	parent := "/srv/houfeng-managed-recovery-" + id
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "target"), project: "hfmanagedt" + id, operation: "managedt" + id, overlay: "compose.proxy-network.yaml"}
	target.proxyNetwork = target.project + "-proxy"
	t.Cleanup(func() { target.cleanup(t) })
	coldCommand(t, ctx, "/usr/bin/docker", "network", "create", "--label", "com.houfeng.fixture="+target.project, target.proxyNetwork)
	subject := coldString(t, coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "managed recovery source", "lifecycle_status": "active"}, nil)), "vps_id")
	recordBody := "# Managed recovery\n" + coldRandom(t, 16)
	recordID, attachmentID, content := recoveryCreateRecord(t, source, subject, recordBody, "managed", true)
	agentDir, session, token, queue := recoveryPrepareAgent(t, source, parent, subject)
	omittedSubject := coldString(t, coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "managed recovery omitted agent", "lifecycle_status": "active"}, nil)), "vps_id")
	omittedParent := filepath.Join(parent, "omitted-agent")
	if err := os.Mkdir(omittedParent, 0700); err != nil {
		t.Fatal(err)
	}
	omittedDir, omittedSession, _, _ := recoveryPrepareAgent(t, source, omittedParent, omittedSubject)
	if session == omittedSession {
		t.Fatal("fixture enrolled the same Agent session twice")
	}
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	key, archive := filepath.Join(parent, "identity"), filepath.Join(parent, "managed.age")
	coldWrite(t, key, []byte(identity.String()+"\n"), 0600)
	backup := recoveryExtractCLI(t, ctx, candidate, parent, "houfeng-backup")
	restore := recoveryExtractCLI(t, ctx, candidate, parent, "houfeng-restore")
	bootDir := filepath.Join(source.work, "maintenance", "ordinary-boot")
	opDir := filepath.Join(source.work, "maintenance", "ordinary-operations", source.operation)
	protected := map[string][]byte{}
	protectedInfo := map[string]os.FileInfo{}
	for _, path := range []string{filepath.Join(bootDir, "admission.json"), filepath.Join(bootDir, "ready.json"), filepath.Join(opDir, "intent.json"), filepath.Join(opDir, "ready.json"), filepath.Join(opDir, ordinaryManagedInventoryName), filepath.Join(source.work, "maintenance", "ordinary", "disposition.json")} {
		protected[path] = coldSuccessorRead(t, path)
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		protectedInfo[path] = info
	}
	assertProtected := func() {
		t.Helper()
		for path, want := range protected {
			if !bytes.Equal(coldSuccessorRead(t, path), want) {
				t.Fatalf("managed backup changed protected state %s", filepath.Base(path))
			}
		}
	}
	strictArgs := []string{"--project-directory", source.work, "--project-name", source.project, "--agent-state-directory", agentDir}
	strictArchive := filepath.Join(parent, "strict-refused.age")
	strictCreate := append(append([]string{"create"}, strictArgs...), "--archive", strictArchive, "--recipient", identity.Recipient().String())
	recoveryCLIFailure(t, ctx, "managed-strict-missing-agent", "Agent", backup, strictCreate...)
	if _, err := os.Lstat(strictArchive); !os.IsNotExist(err) {
		t.Fatal("strict backup with missing Agent state published an archive")
	}
	backupArgs := append(append([]string{}, strictArgs...), "--allow-missing-agent-state")
	halfDir := filepath.Join(agentDir, omittedSession)
	if err := os.Mkdir(halfDir, 0700); err != nil {
		t.Fatal(err)
	}
	halfToken := filepath.Join(halfDir, "sync-token")
	coldWrite(t, halfToken, coldSuccessorRead(t, filepath.Join(omittedDir, omittedSession, "sync-token")), 0600)
	halfArchive := filepath.Join(parent, "half-refused.age")
	halfCreate := append(append([]string{"create"}, backupArgs...), "--archive", halfArchive, "--recipient", identity.Recipient().String())
	recoveryCLIFailure(t, ctx, "managed-partial-half-agent", "expected exactly the sync token and queue", backup, halfCreate...)
	if _, err := os.Lstat(halfArchive); !os.IsNotExist(err) {
		t.Fatal("partial backup with a half pair published an archive")
	}
	if err := os.Remove(halfToken); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(halfDir); err != nil {
		t.Fatal(err)
	}
	emptyDir := filepath.Join(parent, "empty-agent-state")
	if err := os.Mkdir(emptyDir, 0700); err != nil {
		t.Fatal(err)
	}
	allOmitted := []string{session, omittedSession}
	slices.Sort(allOmitted)
	// Exercise the installed shared-network overlay against the live source.
	// Restore the same environment file even if a refusal assertion fails.
	func() {
		environment := coldSuccessorRead(t, envPath)
		original := []byte("HOUFENG_PROXY_NETWORK=" + source.proxyNetwork + "\n")
		if bytes.Count(environment, original) != 1 {
			t.Fatal("fixture environment does not select the source proxy network exactly once")
		}
		defer coldWrite(t, envPath, environment, 0600)
		planArgs := append([]string{"plan"}, backupArgs...)
		coldWrite(t, envPath, bytes.Replace(environment, original, []byte("HOUFENG_PROXY_NETWORK="+source.proxyNetwork+"-different\n"), 1), 0600)
		recoveryCLIFailure(t, ctx, "managed-backup-drifted-network", "live Center ingress differs from effective Compose configuration", backup, planArgs...)
		coldWrite(t, envPath, bytes.Replace(environment, original, []byte("HOUFENG_PROXY_NETWORK=\n"), 1), 0600)
		recoveryCLIFailure(t, ctx, "managed-backup-empty-network", "cannot resolve ordinary Compose configuration", backup, planArgs...)
	}()
	recoveryCLI(t, ctx, "managed-backup-empty-plan", true, backup, "plan", "--project-directory", source.work, "--project-name", source.project, "--agent-state-directory", emptyDir, "--allow-missing-agent-state")
	recoveryAssertAgentCoverage(t, "managed-backup-empty-plan", []string{}, allOmitted)
	recoveryCLI(t, ctx, "managed-backup-plan", true, backup, append([]string{"plan"}, backupArgs...)...)
	recoveryAssertAgentCoverage(t, "managed-backup-plan", []string{session}, []string{omittedSession})
	createArgs := append(append([]string{"create"}, backupArgs...), "--archive", archive, "--recipient", identity.Recipient().String())
	recoveryCaptureWithLiveReads(t, ctx, source, attachmentID, content, backup, "managed-backup-create", createArgs)
	recoveryAssertAgentCoverage(t, "managed-backup-create", []string{session}, []string{omittedSession})
	recoveryCLI(t, ctx, "managed-backup-verify", true, backup, "verify", "--project-directory", source.work, "--archive", archive, "--identity-file", key)
	recoveryAssertAgentCoverage(t, "managed-backup-verify", []string{session}, []string{omittedSession})
	assertProtected()
	for path, before := range protectedInfo {
		after, err := os.Lstat(path)
		if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
			t.Fatalf("managed backup replaced or changed protected file %s", filepath.Base(path))
		}
		prior, priorOK := before.Sys().(*syscall.Stat_t)
		current, currentOK := after.Sys().(*syscall.Stat_t)
		if !priorOK || !currentOK || prior.Uid != current.Uid || prior.Gid != current.Gid || prior.Nlink != current.Nlink {
			t.Fatalf("managed backup changed protected ownership of %s", filepath.Base(path))
		}
	}
	// Synthesize two durable interruption boundaries on the disposable source.
	// The disposition and operation READY receipt remain unchanged throughout.
	bootFD, err := unix.Open(bootDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(bootFD)
	if err := ordinaryRemoveManagedBootReady(bootFD); err != nil {
		t.Fatal(err)
	}
	refuse := func(label string) {
		t.Helper()
		path := filepath.Join(parent, label+".age")
		args := append(append([]string{"create"}, backupArgs...), "--archive", path, "--recipient", identity.Recipient().String())
		recoveryCLIFailure(t, ctx, label, "ordinary backup disposition closed", backup, args...)
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("refused backup published an archive")
		}
		if coldDisposition(filepath.Join(source.work, "maintenance", "ordinary", "disposition.json")) != "COMMITTED_READY_FOR_RESTART" || !bytes.Equal(coldSuccessorRead(t, filepath.Join(opDir, "ready.json")), protected[filepath.Join(opDir, "ready.json")]) {
			t.Fatal("refused backup changed operation READY")
		}
	}
	refuse("managed-missing-boot-ready")
	if err := ordinaryWriteManagedReady(bootFD, source.operation, protected[filepath.Join(bootDir, "ready.json")]); err != nil {
		t.Fatal(err)
	}
	assertProtected()
	handoff := ordinaryManagedHandoff{Version: 1, Previous: ordinaryIntentLink{OperationID: source.operation, IntentSHA256: ordinaryDigestHex(protected[filepath.Join(opDir, "intent.json")])}, Successor: ordinaryIntentLink{OperationID: "next" + coldRandom(t, 8), IntentSHA256: ordinaryDigestHex([]byte("synthetic successor intent"))}}
	if selected, err := ordinarySelectManagedHandoff(bootFD, handoff, true); err != nil || !selected {
		t.Fatal("could not publish synthetic successor handoff")
	}
	refuse("managed-handoff-old-boot-ready")
	assertProtected()
	args := []string{"--project-directory", target.work, "--project-name", target.project, "--archive", archive, "--identity-file", key}
	recoveryCLI(t, ctx, "managed-restore-plan", true, restore, append([]string{"plan"}, args...)...)
	recoveryAssertAgentCoverage(t, "managed-restore-plan", []string{session}, []string{omittedSession})
	recoveryCLI(t, ctx, "managed-restore-apply", true, restore, append([]string{"apply"}, args...)...)
	recoveryAssertAgentCoverage(t, "managed-restore-apply", []string{session}, []string{omittedSession})
	recoveryCLI(t, ctx, "managed-restore-verify", true, restore, append([]string{"verify"}, args...)...)
	recoveryAssertAgentCoverage(t, "managed-restore-verify", []string{session}, []string{omittedSession})
	omittedHandoff := filepath.Join(target.work+".houfeng-restore", "bundle", "agents", omittedSession)
	for _, path := range []string{omittedHandoff, filepath.Join(omittedHandoff, "sync-token"), filepath.Join(omittedHandoff, "sync-queue.json")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("omitted Agent handoff path exists or cannot be inspected: %s", path)
		}
	}
	handoffDir := target.work + ".houfeng-restore/bundle/agents/" + session
	if restored := coldSuccessorRead(t, filepath.Join(handoffDir, "sync-queue.json")); !bytes.Equal(restored, queue) {
		t.Fatal("managed recovery changed the pending Agent queue")
	}
	var credentials struct {
		Instance string `json:"monitoring_instance_id"`
		Token    string `json:"sync_token"`
	}
	if json.Unmarshal(coldSuccessorRead(t, filepath.Join(handoffDir, "sync-token")), &credentials) != nil || credentials.Token != token {
		t.Fatal("managed recovery changed Agent credentials")
	}
	state, _, entries, err := syncqueue.DecodeRecoverySnapshot(queue)
	if err != nil || state.SessionID != session || len(entries) != 1 || credentials.Instance != entries[0].Request.MonitoringInstanceID {
		t.Fatal("managed recovery Agent queue is not replayable")
	}
	if ids := strings.Fields(string(coldCommand(t, ctx, "/usr/bin/docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+target.project))); len(ids) != 0 {
		t.Fatal("managed restore published a running deployment")
	}
	targetEnv := coldSuccessorRead(t, filepath.Join(target.work, ".env"))
	targetEnv = bytes.ReplaceAll(targetEnv, []byte("COMPOSE_PROJECT_NAME="+source.project+"\n"), []byte("COMPOSE_PROJECT_NAME="+target.project+"\n"))
	targetEnv = bytes.ReplaceAll(targetEnv, []byte("HOUFENG_PROXY_NETWORK="+source.proxyNetwork+"\n"), []byte("HOUFENG_PROXY_NETWORK="+target.proxyNetwork+"\n"))
	coldWrite(t, filepath.Join(target.work, ".env"), targetEnv, 0600)
	if err := os.MkdirAll(filepath.Join(target.work, "data", "clamav"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, filepath.Join(target.work, "data", "clamav", name), 0644)
	}
	sourceDB := recoveryDatabase(t, source)
	sourceSystem := recoverySystemID(t, ctx, sourceDB)
	source.compose(t, "stop")
	proxyName := source.project + "-proxy-client"
	coldCommand(t, ctx, "/usr/bin/docker", "network", "disconnect", source.proxyNetwork, proxyName)
	// This source-owned proxy joins the target network, so remove it before
	// the target's cleanup runs, including when a later assertion fails.
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cleanupCancel()
		coldCommand(t, cleanupCtx, "/usr/bin/docker", "rm", "--force", proxyName)
	}()
	coldCommand(t, ctx, "/usr/bin/docker", "network", "connect", target.proxyNetwork, proxyName)
	target.origin, target.client, target.password = source.origin, source.client, source.password
	target.compose(t, "up", "-d")
	target.waitHTTP(t)
	target.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	record := coldJSON(t, target.requestHTTP(t, 200, "GET", "/api/records/"+recordID, nil, nil))
	current, ok := record["current"].(map[string]any)
	if !ok || coldString(t, current, "body_markdown") != recordBody || !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("managed restore changed the record or attachment")
	}
	targetDB := recoveryDatabase(t, target)
	if targetDB == sourceDB || recoverySystemID(t, ctx, targetDB) == sourceSystem {
		t.Fatal("managed restore did not create an independent database")
	}
	registrations := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, targetDB, "select count(*) from public.monitoring_agent_sessions where ended_at is null and session_id in ('"+session+"','"+omittedSession+"')")))
	if registrations != "2" {
		t.Fatal("restored database did not retain both active Agent registrations")
	}
	recoveryReplayAgent(t, target, targetDB, credentials.Token, entries[0].Request)
}

func recoveryFixtureSQL(t *testing.T, ctx context.Context, db, query string) []byte {
	t.Helper()
	return coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", db, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", query)
}

func recoveryExtractCLI(t *testing.T, ctx context.Context, image, parent, name string) string {
	t.Helper()
	id := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "create", "--network", "none", "--entrypoint", "/bin/false", image)))
	if !fenceID.MatchString(id) {
		t.Fatal("invalid extraction container identity")
	}
	path := filepath.Join(parent, name)
	coldCommand(t, ctx, "/usr/bin/docker", "cp", id+":/usr/local/bin/"+name, path)
	coldCommand(t, ctx, "/usr/bin/docker", "rm", id)
	if err := os.Chmod(path, 0500); err != nil {
		t.Fatal(err)
	}
	return path
}

func recoveryCaptureWithLiveReads(t *testing.T, ctx context.Context, source *ordinaryColdFixture, attachment string, content []byte, binary, label string, args []string) {
	t.Helper()
	dir := filepath.Join(source.work, "maintenance", "backup")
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

	// Hold one in-flight effect open at the actual shared gate. The production
	// controller must close admission before waiting to finish the cut.
	commandCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(commandCtx, binary, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin"}
	logFile, err := os.OpenFile(filepath.Join("/root/fixture-evidence", label+".log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(45 * time.Second)
	for {
		if err := unix.Flock(int(intent.Fd()), unix.LOCK_SH|unix.LOCK_NB); errors.Is(err, unix.EWOULDBLOCK) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if err := unix.Flock(int(intent.Fd()), unix.LOCK_UN); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("backup exited before its write gate closed: %v (private %s.log)", err, label)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("backup write gate did not close")
		}
		time.Sleep(20 * time.Millisecond)
	}
	source.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	if !bytes.Equal(source.requestHTTP(t, 200, "GET", "/api/attachments/"+attachment+"/content", nil, nil), content) {
		t.Fatal("attachment could not be read during the write cut")
	}
	source.requestHTTP(t, 503, "POST", "/api/vps", map[string]any{"display_name": "must wait for backup", "lifecycle_status": "active"}, nil)
	if err := unix.Flock(int(effect.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("backup create: %v (private %s.log)", err, label)
	}
	t.Log("live backup allowed authenticated reads and attachment download while it refused a new mutation")
}

func recoveryAssertAgentCoverage(t *testing.T, label string, included, omitted []string) {
	t.Helper()
	var report struct {
		AgentState *struct {
			IncludedSessions      []string `json:"included_sessions"`
			OmittedActiveSessions []string `json:"omitted_active_sessions"`
		} `json:"agent_state"`
	}
	if err := json.Unmarshal(coldSuccessorRead(t, filepath.Join("/root/fixture-evidence", label+".log")), &report); err != nil {
		t.Fatalf("%s did not produce a JSON report: %v", label, err)
	}
	if report.AgentState == nil || report.AgentState.IncludedSessions == nil || report.AgentState.OmittedActiveSessions == nil ||
		!slices.Equal(report.AgentState.IncludedSessions, included) || !slices.Equal(report.AgentState.OmittedActiveSessions, omitted) {
		t.Fatalf("%s reported unexpected Agent state coverage: %+v", label, report.AgentState)
	}
}

func recoveryCLI(t *testing.T, ctx context.Context, label string, success bool, binary string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	out, err := cmd.CombinedOutput()
	coldWrite(t, "/root/fixture-evidence/"+label+".log", out, 0600)
	if (err == nil) != success {
		t.Fatalf("%s unexpected command result: %v (see private evidence)", label, err)
	}
}

func recoveryCLIFailure(t *testing.T, ctx context.Context, label, expected, binary string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	out, err := cmd.CombinedOutput()
	coldWrite(t, "/root/fixture-evidence/"+label+".log", out, 0600)
	if _, ok := err.(*exec.ExitError); !ok || !bytes.Contains(out, []byte(expected)) {
		t.Fatalf("%s did not fail at the expected boundary %q: %v (see private evidence)", label, expected, err)
	}
}

func recoveryDatabase(t *testing.T, f *ordinaryColdFixture) string {
	t.Helper()
	ids := strings.Fields(string(f.compose(t, "ps", "--all", "--quiet", "db")))
	if len(ids) != 1 {
		t.Fatal("expected one database")
	}
	return strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "inspect", "--format", "{{.Id}}", ids[0])))
}

func recoverySystemID(t *testing.T, ctx context.Context, db string) string {
	t.Helper()
	id := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", db, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", "select system_identifier::text from pg_control_system()")))
	if id == "" {
		t.Fatal("missing PostgreSQL system identity")
	}
	return id
}

func recoveryCreateRecord(t *testing.T, f *ordinaryColdFixture, subject, body, label string, publish bool) (string, string, []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	marker := sha256.Sum256([]byte(label))
	img.Set(0, 0, color.RGBA{R: marker[0], G: marker[1], B: marker[2], A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	content := encoded.Bytes()
	digest := sha256.Sum256(content)
	draft := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{"payload": f.payload(subject, body, []string{})}, nil))
	draftID := coldString(t, draft, "draft_id")
	upload := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/attachment-uploads", map[string]any{"draft_id": draftID, "display_name": "recovery.png", "media_type": "image/png", "declared_size_bytes": len(content)}, nil))
	uploadID, attachmentID := coldString(t, upload, "upload_id"), coldString(t, upload, "attachment_id")
	f.requestHTTP(t, 200, "PUT", "/api/attachment-uploads/"+uploadID+"/content", content, map[string]string{"Content-Type": "application/octet-stream", "X-Houfeng-Draft-ID": draftID, "X-Content-SHA256": hex.EncodeToString(digest[:])})
	f.requestHTTP(t, 202, "POST", "/api/attachment-uploads/"+uploadID+"/complete", map[string]any{"draft_id": draftID}, nil)
	deadline := time.Now().Add(3 * time.Minute)
	for {
		metadata := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID, nil, nil))
		state := coldString(t, metadata, "state")
		if state == "available" {
			if metadata["preview_available"] != true {
				t.Fatal("processor did not produce a preview")
			}
			break
		}
		if state == "rejected" || state == "expired" || time.Now().After(deadline) {
			t.Fatalf("attachment processing failed: %s", state)
		}
		select {
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
	if !bytes.Equal(f.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("uploaded attachment differs")
	}
	draft = coldJSON(t, f.requestHTTP(t, 200, "PATCH", "/api/record-drafts/"+draftID, map[string]any{"payload": f.payload(subject, body, []string{attachmentID})}, map[string]string{"If-Match": coldString(t, draft, "etag")}))
	if !publish {
		return draftID, attachmentID, content
	}
	record := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/records", map[string]any{"draft_id": draftID, "draft_etag": coldString(t, draft, "etag")}, map[string]string{"Idempotency-Key": "ordinary-recovery-" + label}))
	return coldString(t, record, "record_id"), attachmentID, content
}

// The session is created by the real enrollment endpoint; only the stopped
// Agent's own durable credential and queue files are staged for the cut.
func recoveryPrepareAgent(t *testing.T, f *ordinaryColdFixture, parent, subject string) (string, string, string, []byte) {
	t.Helper()
	created := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps/"+subject+"/monitoring-instances", map[string]any{}, map[string]string{"Idempotency-Key": "ordinary-recovery-agent-" + subject}))
	instance := coldString(t, created, "monitoring_instance_id")
	issued := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/monitoring-instances/"+instance+"/enrollment-token", map[string]any{}, nil))
	fingerprint := "recovery-fixture-" + coldRandom(t, 8)
	enrolled := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/enroll", agentapi.EnrollmentRequest{Token: coldString(t, issued, "token"), Fingerprint: fingerprint}, nil))
	session, token := coldString(t, enrolled, "session_id"), coldString(t, enrolled, "sync_token")
	if coldString(t, enrolled, "monitoring_instance_id") != instance || coldString(t, enrolled, "capability") != "full" || !strings.HasPrefix(session, "mas_") || strings.Trim(session, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		t.Fatal("invalid enrolled Agent identity")
	}
	stateDir := filepath.Join(parent, "agent-ready")
	sessionDir := filepath.Join(stateDir, session)
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		t.Fatal(err)
	}
	credentials, err := json.Marshal(map[string]string{"monitoring_instance_id": instance, "sync_token": token})
	if err != nil {
		t.Fatal(err)
	}
	coldWrite(t, filepath.Join(sessionDir, "sync-token"), credentials, 0600)
	queuePath := filepath.Join(sessionDir, "sync-queue.json")
	queue := syncqueue.NewFileStore(queuePath, syncqueue.Options{})
	if err := queue.OpenSession(f.ctx, session); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	request := agentapi.SyncRequest{SessionID: session, MonitoringInstanceID: instance, SyncToken: token, Heartbeats: []agentapi.MonitoringInstanceHeartbeat{{ObservedAt: now, AgentVersion: "recovery-fixture", Fingerprint: fingerprint}}, HostSamples: []agentapi.HostSamplePayload{{ObservedAt: now, AgentVersion: "recovery-fixture", Fingerprint: fingerprint, CPUUsagePct: 12.5}}}
	if _, err := queue.Enqueue(f.ctx, request); err != nil {
		_ = queue.Close()
		t.Fatal(err)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(queuePath + ".lock"); err != nil {
		t.Fatal(err)
	}
	bytes, err := os.ReadFile(queuePath)
	if err != nil {
		t.Fatal(err)
	}
	return stateDir, session, token, bytes
}

func recoveryReplayAgent(t *testing.T, f *ordinaryColdFixture, database, token string, request agentapi.SyncRequest) {
	t.Helper()
	if !agentapi.ValidSyncProducerID(request.ProducerID) || request.BatchSequence != 1 || strings.Trim(request.SessionID, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		t.Fatal("invalid restored Agent batch")
	}
	batchID := request.ProducerID + ":1"
	query := "select (select count(*) from public.agent_batch_receipts where session_id='" + request.SessionID + "' and batch_sequence=1)::text || '|' || (select count(*) from public.monitoring_instance_heartbeats where sync_batch_id='" + batchID + "')::text || '|' || (select count(*) from public.host_samples where sync_batch_id='" + batchID + "')::text"
	counts := func() string {
		return strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "exec", "--user", "postgres", database, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", query)))
	}
	if counts() != "0|0|0" {
		t.Fatal("pending Agent batch was already present before replay")
	}
	headers := map[string]string{"Authorization": "Bearer " + token, agentapi.SyncProtocolHeader: "2"}
	first := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/sync", request, headers))
	if coldString(t, first, "disposition") != agentapi.SyncDispositionRecorded || counts() != "1|1|1" {
		t.Fatal("restored Agent batch did not commit exactly once")
	}
	second := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/sync", request, headers))
	if coldString(t, second, "disposition") != agentapi.SyncDispositionExactDuplicate || counts() != "1|1|1" {
		t.Fatal("duplicate Agent replay changed durable facts")
	}
}

func recoveryKillRestore(t *testing.T, ctx context.Context, binary, target, project, archive, identity string) {
	t.Helper()
	log, err := os.OpenFile("/root/fixture-evidence/restore-sigkill.log", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.CommandContext(ctx, binary, "apply", "--project-directory", target, "--project-name", project, "--archive", archive, "--identity-file", identity)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finished := false
	type operation struct {
		Target     string `json:"target"`
		Project    string `json:"project"`
		ID         string `json:"operation_id"`
		Stage      string `json:"stage"`
		Network    string `json:"network"`
		Database   string `json:"database"`
		DatabaseID string `json:"database_id"`
	}
	var op operation
	var dbID string
	// Cleanup is restricted to the exact IDs and operation label observed below.
	defer func() {
		if !finished {
			_ = cmd.Process.Kill()
			<-done
			finished = true
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		run := func(args ...string) ([]byte, error) {
			c := exec.CommandContext(cleanupCtx, "/usr/bin/docker", args...)
			c.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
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
				t.Error("refusing unverified interrupted database cleanup")
			} else if _, err := run("rm", "-f", dbID); err != nil {
				t.Error("could not remove owned interrupted database")
			}
		}
		if op.Network != "" && op.ID != "" {
			out, err := run("network", "inspect", "--format", `{{.Id}}|{{index .Labels "houfeng.restore.operation"}}`, op.Network)
			if err == nil {
				parts := strings.Split(strings.TrimSpace(string(out)), "|")
				if len(parts) != 2 || !fenceID.MatchString(parts[0]) || parts[1] != op.ID {
					t.Error("refusing unverified interrupted network cleanup")
				} else if _, err := run("network", "rm", parts[0]); err != nil {
					t.Error("could not remove owned interrupted network")
				}
			}
		}
	}()
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			finished = true
			t.Fatalf("restore exited before crash boundary: %v (private restore-sigkill.log)", err)
		default:
		}
		body, err := os.ReadFile(target + ".houfeng-restore/operation.json")
		if err == nil && json.Unmarshal(body, &op) == nil && (op.Stage == "database-created" || op.Stage == "database-running") && op.Target == target && op.Project == project && len(op.ID) == 36 && strings.Trim(op.ID, "0123456789abcdef-") == "" && op.Database == "houfeng-restore-db-"+op.ID && fenceID.MatchString(op.DatabaseID) {
			probe := exec.CommandContext(ctx, "/usr/bin/docker", "ps", "--quiet", "--no-trunc", "--filter", "label=houfeng.restore.operation="+op.ID, "--filter", "name=^/"+op.Database+"$")
			probe.Env = cmd.Env
			out, err := probe.Output()
			ids := strings.Fields(string(out))
			if err == nil && len(ids) == 1 && ids[0] == op.DatabaseID {
				dbID = ids[0]
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if dbID == "" {
		t.Fatal("isolated running database did not reach the SIGKILL boundary")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		finished = true
		t.Fatal("killed restore unexpectedly succeeded")
	}
	finished = true
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("killed restore published its target")
	}
	body, err := os.ReadFile(target + ".houfeng-restore/operation.json")
	var durable operation
	if err != nil || json.Unmarshal(body, &durable) != nil || durable.ID != op.ID || durable.Target != target || durable.Project != project || durable.Database != op.Database || durable.DatabaseID != dbID || (durable.Stage != "database-created" && durable.Stage != "database-running") {
		t.Fatal("killed restore operation is not attributable to the observed boundary")
	}
	deadline = time.Now().Add(30 * time.Second)
	for {
		status := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", `{{.State.Running}}|{{.HostConfig.RestartPolicy.Name}}|{{index .Config.Labels "houfeng.restore.operation"}}`, dbID)))
		if status == "false|no|"+op.ID {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("killed restore left its isolated database running or restart-enabled")
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
	recoveryCLIFailure(t, ctx, "sigkill-refusal", "restore operation already exists or cannot be created; use a new empty target", binary, "apply", "--project-directory", target, "--project-name", project, "--archive", archive, "--identity-file", identity)
}
