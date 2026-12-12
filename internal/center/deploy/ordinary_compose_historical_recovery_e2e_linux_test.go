//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
)

// The image and Compose assets are independently verified release inputs supplied
// only by the isolated fixture runner. The restore executable comes from the candidate.
func TestHistoricalOrdinaryComposeRecoveryE2E(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_E2E") != "1" {
		t.Skip("requires the isolated ordinary Compose recovery fixture")
	}
	historical := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_HISTORICAL_IMAGE")
	if historical == "" {
		t.Skip("requires the independently verified historical release fixture")
	}
	const officialImage = "sha256:b045625bb3ad5e6819877105e5390f27120f56284b07d2f9a8eef1c95bb7a235"
	if os.Geteuid() != 0 || historical != officialImage {
		t.Fatal("fixture requires root and the immutable official v1.37.2 image")
	}
	candidate := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if !strings.HasPrefix(candidate, "sha256:") || len(candidate) != 71 || candidate == historical {
		t.Fatal("fixture requires a distinct immutable candidate image")
	}
	_, mode := recoveryFixtureMode(t)
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Minute)
	defer cancel()
	id := coldRandom(t, 8)
	parent := "/fixture-restores/houfeng-historical-" + id
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	source := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "source"), project: "hfhistoricalsource" + id, operation: "historicals" + id, password: coldRandom(t, 24), overlay: "compose.proxy-" + mode + ".yaml"}
	target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "target"), project: "hfhistoricaltarget" + id, operation: "historicalt" + id, overlay: source.overlay}
	_, proxyName := recoveryStartOrdinarySource(t, ctx, source, target, historical, mode, false)
	assertImage := func(f *ordinaryColdFixture) {
		t.Helper()
		ids := strings.Fields(string(f.compose(t, "ps", "--all", "--quiet", "houfeng")))
		if len(ids) != 1 || strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.Image}}", ids[0]))) != officialImage {
			t.Fatal("application container is not the official v1.37.2 image")
		}
	}
	assertImage(source)
	subject := coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "historical recovery source", "lifecycle_status": "active"}, nil))
	body := "# Historical record\n" + coldRandom(t, 16)
	recordID, attachmentID, content := recoveryCreateRecord(t, source, coldString(t, subject, "vps_id"), body, "historical", true)
	readRecord := func(f *ordinaryColdFixture) string {
		t.Helper()
		var record struct {
			RecordID string `json:"record_id"`
			Current  struct {
				RecordID    string   `json:"record_id"`
				RevisionID  string   `json:"revision_id"`
				Body        string   `json:"body_markdown"`
				Attachments []string `json:"attachment_ids"`
			} `json:"current"`
		}
		if err := json.Unmarshal(f.requestHTTP(t, 200, "GET", "/api/records/"+recordID, nil, nil), &record); err != nil {
			t.Fatal(err)
		}
		if record.RecordID != recordID || record.Current.RecordID != recordID || record.Current.RevisionID == "" || record.Current.Body != body || !slices.Equal(record.Current.Attachments, []string{attachmentID}) {
			t.Fatalf("historical record changed: %+v", record)
		}
		return record.Current.RevisionID
	}
	revision := readRecord(source)
	sourceDB := recoveryDatabase(t, source)
	sourceSystem := recoverySystemID(t, ctx, sourceDB)
	sourceMarker := coldSuccessorRead(t, filepath.Join(source.work, "data/attachments/.houfeng-local-namespace"))
	// An empty historical source has no evidence payload to claim was recovered.
	payloadState := func(db string) string {
		t.Helper()
		exists := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, `select to_regclass('public.evidence_payloads') is not null`)))
		if exists == "f" {
			return "absent"
		}
		if exists != "t" {
			t.Fatalf("could not inspect evidence payload relation: %s", exists)
		}
		count := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, `select count(*) from public.evidence_payloads`)))
		if count != "0" {
			t.Fatalf("historical fixture unexpectedly contains evidence payloads: %s", count)
		}
		return "empty"
	}
	sourcePayload := payloadState(sourceDB)
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	key, wrongKey, archive := parent+"/identity", parent+"/wrong-identity", parent+"/historical.age"
	coldWrite(t, key, []byte(identity.String()+"\n"), 0600)
	coldWrite(t, wrongKey, []byte(wrong.String()+"\n"), 0600)
	backup := recoveryExtractCLI(t, ctx, historical, parent, "houfeng-backup")
	restore := recoveryExtractCLI(t, ctx, candidate, parent, "houfeng-restore")
	backupArgs := []string{"--project-directory", source.work, "--project-name", source.project}
	recoveryCLI(t, ctx, "historical-backup-plan", true, backup, append([]string{"plan"}, backupArgs...)...)
	create := append(append([]string{"create"}, backupArgs...), "--archive", archive, "--recipient", identity.Recipient().String())
	recoveryCaptureWithLiveReads(t, ctx, source, attachmentID, content, backup, "historical-backup-create", create, nil)
	recoveryCLI(t, ctx, "historical-backup-verify", true, backup, "verify", "--project-directory", source.work, "--archive", archive, "--identity-file", key)
	recoveryAssertSourceReport(t, historical, "historical-backup-create", "historical-backup-verify")
	recoveryCLIFailure(t, ctx, "historical-wrong-key", "invalid or inaccessible compose bundle", backup, "verify", "--archive", archive, "--identity-file", wrongKey)
	args := []string{"--project-directory", target.work, "--project-name", target.project, "--archive", archive, "--identity-file", key}
	nonempty := filepath.Join(parent, "nonempty")
	if err := os.Mkdir(nonempty, 0700); err != nil {
		t.Fatal(err)
	}
	coldWrite(t, filepath.Join(nonempty, "sentinel"), []byte("untouched"), 0600)
	recoveryCLIFailure(t, ctx, "historical-nonempty", "restore target is not a new empty directory", restore, "apply", "--project-directory", nonempty, "--project-name", "hfnonempty"+id, "--archive", archive, "--identity-file", key)
	if string(coldSuccessorRead(t, filepath.Join(nonempty, "sentinel"))) != "untouched" {
		t.Fatal("nonempty target changed")
	}
	recoveryCLI(t, ctx, "historical-restore-plan", true, restore, append([]string{"plan"}, args...)...)
	recoveryCLI(t, ctx, "historical-restore-apply", true, restore, append([]string{"apply"}, args...)...)
	recoveryCLI(t, ctx, "historical-restore-verify", true, restore, append([]string{"verify"}, args...)...)
	operationPath := target.work + ".houfeng-restore/operation.json"
	operation := coldSuccessorRead(t, operationPath)
	var receipt struct {
		Stage   string `json:"stage"`
		Target  string `json:"target"`
		Project string `json:"project"`
	}
	if json.Unmarshal(operation, &receipt) != nil || receipt.Stage != "published" || receipt.Target != target.work || receipt.Project != target.project {
		t.Fatal("historical restore did not publish the expected operation")
	}
	oldCLIDir := filepath.Join(parent, "historical-restore-cli")
	if err := os.Mkdir(oldCLIDir, 0700); err != nil {
		t.Fatal(err)
	}
	oldRestore := recoveryExtractCLI(t, ctx, historical, oldCLIDir, "houfeng-restore")
	recoveryCLIFailure(t, ctx, "historical-old-controller-refusal", "", oldRestore, append([]string{"apply"}, args...)...)
	if !bytes.Equal(operation, coldSuccessorRead(t, operationPath)) {
		t.Fatal("historical controller changed the candidate operation receipt")
	}
	recoveryCLI(t, ctx, "historical-restore-replay", true, restore, append([]string{"apply"}, args...)...)
	if !bytes.Equal(operation, coldSuccessorRead(t, operationPath)) {
		t.Fatal("historical exact replay changed the operation receipt")
	}
	if !bytes.Equal(coldSuccessorRead(t, "/root/fixture-evidence/historical-restore-apply.log"), coldSuccessorRead(t, "/root/fixture-evidence/historical-restore-replay.log")) {
		t.Fatal("historical exact replay changed the applied report")
	}
	recoveryAssertSameBuildReports(t, historical, "historical-restore-plan", "historical-restore-apply", "historical-restore-verify", "historical-restore-replay")
	for _, label := range []string{"historical-restore-apply", "historical-restore-verify", "historical-restore-replay"} {
		var report map[string]json.RawMessage
		if err := json.Unmarshal(coldSuccessorRead(t, filepath.Join("/root/fixture-evidence", label+".log")), &report); err != nil {
			t.Fatal(err)
		}
		if _, present := report["evidence_recovery"]; present {
			t.Fatalf("%s claimed an evidence recovery outcome the historical runtime cannot attest", label)
		}
	}
	wrongReplay := append([]string(nil), args...)
	wrongReplay[len(wrongReplay)-1] = wrongKey
	recoveryCLIFailure(t, ctx, "historical-replay-wrong-key", "", restore, append([]string{"apply"}, wrongReplay...)...)
	recoveryCLI(t, ctx, "historical-after-refusal-verify", true, restore, append([]string{"verify"}, args...)...)
	if !bytes.Equal(operation, coldSuccessorRead(t, operationPath)) {
		t.Fatal("refused replay changed the operation receipt")
	}
	recoveryAssertStoppedRecipe(t, ctx, source, target, historical)
	if ids := strings.Fields(string(coldCommand(t, ctx, "/usr/bin/docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+target.project))); len(ids) != 0 {
		t.Fatal("restore published a running deployment")
	}
	if bytes.Equal(sourceMarker, coldSuccessorRead(t, filepath.Join(target.work, "data/attachments/.houfeng-local-namespace"))) {
		t.Fatal("restored local namespace was not rebound")
	}
	envPath := filepath.Join(target.work, ".env")
	coldWrite(t, envPath, append(coldSuccessorRead(t, envPath), "# synthetic stopped drift\n"...), 0600)
	recoveryCLIFailure(t, ctx, "historical-stopped-drift", "restored deployment or Agent handoff changed", restore, append([]string{"verify"}, args...)...)
	recoverySwitchProxy(t, target)
	if err := os.MkdirAll(target.work+"/data/clamav", 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, target.work+"/data/clamav/"+name, 0644)
	}
	source.compose(t, "stop")
	if mode == "network" {
		coldCommand(t, ctx, "/usr/bin/docker", "network", "disconnect", source.proxyNetwork, proxyName)
		coldCommand(t, ctx, "/usr/bin/docker", "network", "connect", target.proxyNetwork, proxyName)
	}
	target.origin, target.client, target.password = source.origin, source.client, source.password
	target.compose(t, "up", "-d")
	target.waitHTTP(t)
	assertImage(target)
	target.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	if readRecord(target) != revision {
		t.Fatal("restored record revision changed")
	}
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("restored attachment differs from historical source")
	}
	targetDB := recoveryDatabase(t, target)
	if targetDB == sourceDB || recoverySystemID(t, ctx, targetDB) == sourceSystem {
		t.Fatal("source and destination database identities are not distinct")
	}
	if payloadState(targetDB) != sourcePayload {
		t.Fatal("historical evidence payload state changed during restore")
	}
	target.compose(t, "restart", "houfeng")
	target.waitHTTP(t)
	assertImage(target)
	if readRecord(target) != revision || !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("historical record or attachment changed after application restart")
	}
}
