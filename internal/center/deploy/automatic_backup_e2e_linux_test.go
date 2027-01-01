package deploy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"testing"
	"time"

	"filippo.io/age"
	"houfeng/agent/syncqueue"
	"houfeng/internal/contracts/agentapi"
)

// Only run in the isolated nested daemon owned by the Compose fixture.
func TestAutomaticBackupRecoveryE2E(t *testing.T) {
	if os.Getenv("HOUFENG_BACKUP_RECOVERY_E2E") != "1" {
		t.Skip("requires isolated backup fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 28*time.Minute)
	defer cancel()
	image := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	id := coldRandom(t, 6)
	parent := "/fixture-restores/dr-" + id
	source := &ordinaryColdFixture{ctx: ctx, work: parent + "/source", project: "hfdrs" + id, operation: "drs" + id, password: coldRandom(t, 24), overlay: "compose.proxy-host.yaml", targetC88: true, targetC89: true, targetC90: true, targetC91: true, targetC92: true}
	target := &ordinaryColdFixture{ctx: ctx, work: parent + "/target", project: "hfdrt" + id, operation: "drt" + id, overlay: source.overlay, targetC88: true, targetC89: true, targetC90: true, targetC91: true, targetC92: true}
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0755); err != nil {
		t.Fatal(err)
	}
	recoveryStartOrdinarySource(t, ctx, source, target, image, "host", false)
	subject := coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "offline recovery", "lifecycle_status": "active"}, nil))
	vps := coldString(t, subject, "vps_id")
	_, attachment, content := recoveryCreateRecord(t, source, vps, "# Automatic backup", "dr", true)
	survivor := recoveryPrepareAgentContinuity(t, source, parent, vps, recoveryDatabase(t, source))
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	root := source.work + ".backups"
	if err = os.MkdirAll(root+"/export", 0700); err != nil {
		t.Fatal(err)
	}
	coldWrite(t, root+"/recipient", []byte(key.Recipient().String()), 0600)
	coldWrite(t, root+"/schedule.json", []byte(`{"Policy":{"enabled":false,"keep":3,"time":"04:00"},"Archives":[]}`), 0600)
	backup := recoveryExtractCLI(t, ctx, image, parent, "houfeng-backup")
	restore := recoveryExtractCLI(t, ctx, image, parent, "houfeng-restore")
	manager := exec.CommandContext(ctx, backup, "manage", "--project-directory", source.work)
	manager.Stderr = os.Stderr
	if err = manager.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if manager.ProcessState == nil {
			_ = manager.Process.Kill()
			_ = manager.Wait()
		}
	}()
	for range 100 {
		if _, err = os.Stat(source.work + "/maintenance/backup/manage.sock"); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	const api = "/api/settings/backups"
	source.requestHTTP(t, 202, "POST", api+"/run", map[string]any{}, nil)
	var status struct {
		Error    string
		Archives []struct {
			ID, SHA256 string
			Bytes      int64
		}
	}
	for len(status.Archives) == 0 {
		time.Sleep(time.Second)
		if err = json.Unmarshal(source.requestHTTP(t, 200, "GET", api, nil, nil), &status); err != nil || status.Error != "" {
			t.Fatalf("capture failed: %s %v", status.Error, err)
		}
	}
	a := status.Archives[0]
	raw := source.requestHTTP(t, 200, "GET", api+"/"+a.ID+"/download", nil, nil)
	if int64(len(raw)) != a.Bytes || fmt.Sprintf("%x", sha256.Sum256(raw)) != a.SHA256 {
		t.Fatal("download checksum mismatch")
	}
	if err = manager.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err = manager.Wait(); err != nil {
		t.Fatal(err)
	}
	// The verifier has no running-source requirement. Use a distinct identity
	// file outside the directory which would be replicated to the new host.
	coldWrite(t, parent+"/verifier-key", []byte(key.String()+"\n"), 0600)
	coldCommand(t, ctx, backup, "offsite", "--directory", root+"/export", "--identity-file", parent+"/verifier-key")
	coldWrite(t, root+"/houfeng-backup", []byte("previous controller"), 0700)
	installed, err := ordinaryRefreshBackupExecutable(ctx, ordinaryUpgradeRequest{WorkingDirectory: source.work, Project: source.project, OperationID: source.operation, TargetImageID: image})
	if err != nil || !installed || !bytes.Equal(coldSuccessorRead(t, root+"/houfeng-backup"), coldSuccessorRead(t, backup)) {
		t.Fatalf("backup controller refresh failed: %v", err)
	}
	source.compose(t, "down")
	target.origin, target.client, target.password = source.origin, source.client, source.password
	// Remove the fixture images only in the dedicated nested daemon. Do not
	// remove arbitrary tags from a developer's Docker installation.
	if _, err := os.Stat("/.dockerenv"); err != nil || os.Geteuid() != 0 {
		t.Fatal("requires owned nested daemon")
	}
	owner := os.Getenv("HOUFENG_BACKUP_FIXTURE_OWNER")
	label := bytes.TrimSpace(coldCommand(t, ctx, "/usr/bin/docker", "image", "inspect", "--format", `{{index .Config.Labels "com.houfeng.records.owner"}}`, image))
	if owner == "" || string(label) != owner {
		t.Fatal("unexpected fixture owner")
	}
	for _, ref := range []string{image, "postgres:16.12", "clamav/clamav:1.4.7"} {
		id := string(bytes.TrimSpace(coldCommand(t, ctx, "/usr/bin/docker", "image", "inspect", "--format", "{{.Id}}", ref)))
		coldCommand(t, ctx, "/usr/bin/docker", "image", "rm", "--no-prune", ref)
		if exec.CommandContext(ctx, "/usr/bin/docker", "image", "inspect", id).Run() == nil {
			t.Fatal("image still available before restore")
		}
	}
	t.Log("Center-only encrypted capture, independent verification and authenticated download succeeded; source stopped and recovery images removed")
	wizard := exec.CommandContext(ctx, restore, "wizard", "--project-directory", target.work, "--project-name", target.project, "--archive-directory", root+"/export")
	wizard.Stderr = os.Stderr
	out, err := wizard.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = wizard.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = wizard.Process.Signal(os.Interrupt); _ = wizard.Wait() }()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(http://127\.0\.0\.1:[0-9]+)/#([a-f0-9]+)`).FindStringSubmatch(line)
	if match == nil {
		t.Fatal("missing recovery capability")
	}
	request := func(path, contentType string, body io.Reader) []byte {
		t.Helper()
		method := "GET"
		code := 200
		if body != nil {
			method = "POST"
			code = 202
		}
		req, err := http.NewRequestWithContext(ctx, method, match[1]+"/api/"+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+match[2])
		req.Header.Set("Origin", match[1])
		req.Header.Set("Content-Type", contentType)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != code {
			t.Fatalf("wizard %s HTTP %d", path, resp.StatusCode)
		}
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	waitStage := func(want string) {
		t.Helper()
		for {
			state := coldJSON(t, request("status", "", nil))
			if msg, _ := state["error"].(string); msg != "" {
				t.Fatal(msg)
			}
			if state["stage"] == want {
				return
			}
			time.Sleep(time.Second)
		}
	}
	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	archivePart, err := form.CreateFormFile("archive", a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = archivePart.Write(raw); err != nil {
		t.Fatal(err)
	}
	part, err := form.CreateFormFile("identity", "identity.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(part, key.String()+"\n"); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	request("inspect", form.FormDataContentType(), &upload)
	waitStage("ready")
	request("restore", "application/json", bytes.NewBufferString(`{"isolated":true,"excluded_sessions":[]}`))
	waitStage("verified")
	if err = os.MkdirAll(target.work+"/data/clamav", 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, target.work+"/data/clamav/"+name, 0644)
	}
	request("start", "application/json", bytes.NewBufferString(`{}`))
	waitStage("started")
	target.waitHTTP(t)
	target.login(t)
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+attachment+"/content", nil, nil), content) {
		t.Fatal("restored attachment changed")
	}
	_, _, entries, err := syncqueue.DecodeRecoverySnapshot(survivor.queue)
	if err != nil {
		t.Fatal(err)
	}
	batch := entries[1].Request
	batch.BatchSequence = 200001
	batch.RetiredThrough = 200000
	batch.AllocatedThrough = batch.BatchSequence
	batch.Heartbeats[0].SyncBatchID = batch.ProducerID + ":200001"
	batch.HostSamples[0].SyncBatchID = batch.Heartbeats[0].SyncBatchID
	batch.LiveSignal = &agentapi.LiveSignal{Sequence: 200001, Fingerprint: batch.Heartbeats[0].Fingerprint}
	for _, want := range []string{agentapi.SyncDispositionRecorded, agentapi.SyncDispositionExactDuplicate} {
		res := coldJSON(t, target.requestHTTP(t, 200, "POST", "/api/agent/sync", batch, map[string]string{"Authorization": "Bearer " + survivor.token, agentapi.SyncProtocolHeader: "2"}))
		if res["disposition"] != want {
			t.Fatalf("expected %s", want)
		}
	}
	t.Log("verified stopped restore, startup, attachment and surviving Agent beyond replay window")
}
