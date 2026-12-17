//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

type ordinaryObservedMatrix struct {
	PermanentDelete string `json:"permanent_delete"`
	Rows            []struct {
		Kind    string `json:"kind"`
		Family  string `json:"family"`
		Healthy bool   `json:"healthy"`
		Reason  string `json:"reason"`
		Version int    `json:"version"`
	} `json:"rows"`
}

var ordinaryExpectedCapabilityKinds = []string{
	"deletion.record_core", "deletion.record_attachments", "deletion.record_evidence",
	"deletion.record_markdown_client", "deletion.record_search", "deletion.record_activity_projection",
	"deletion.record_comparison", "deletion.record_collaboration", "deletion.record_portability",
	"recovery.record_core", "recovery.record_attachments", "recovery.record_evidence",
	"recovery.record_search", "recovery.record_activity_projection", "recovery.record_collaboration",
	"recovery.record_portability", "authority.deployment_membership", "authority.source_deletion_witness",
	"backup.orchestration", "restore.replay",
}

// Read the actual Center's transition logs, not an evaluator in the test process.
// The normal image uses slog's text handler and the matrix is its quoted final attribute.
func ordinaryCapabilityLogs(t *testing.T, f *ordinaryColdFixture, center string) []ordinaryObservedMatrix {
	t.Helper()
	logs := string(coldCommand(t, f.ctx, "/usr/bin/docker", "logs", center))
	var matrices []ordinaryObservedMatrix
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `msg="record deletion capability matrix unavailable"`) {
			// Unavailability supersedes an earlier green matrix even though it
			// has no matrix payload of its own.
			matrices = append(matrices, ordinaryObservedMatrix{})
			continue
		}
		if !strings.Contains(line, `msg="record deletion capability matrix"`) {
			continue
		}
		_, encoded, found := strings.Cut(line, " matrix=")
		if !found {
			t.Fatal("capability transition has no matrix attribute")
		}
		payload, err := strconv.Unquote(strings.TrimSpace(encoded))
		if err != nil {
			t.Fatal("capability transition has invalid quoted matrix")
		}
		var matrix ordinaryObservedMatrix
		if err := json.Unmarshal([]byte(payload), &matrix); err != nil {
			t.Fatal("capability transition has invalid matrix JSON")
		}
		matrices = append(matrices, matrix)
	}
	return matrices
}

func ordinaryCenterID(t *testing.T, f *ordinaryColdFixture) string {
	t.Helper()
	ids := strings.Fields(string(f.compose(t, "ps", "--quiet", "houfeng")))
	if len(ids) != 1 || !fenceID.MatchString(ids[0]) {
		t.Fatal("expected one fixture Center container")
	}
	return ids[0]
}

func ordinaryMatrixMatches(matrix ordinaryObservedMatrix, healthy bool, failedKind string) bool {
	if len(matrix.Rows) != len(ordinaryExpectedCapabilityKinds) {
		return false
	}
	if healthy && matrix.PermanentDelete != "enabled" || !healthy && matrix.PermanentDelete != "disabled" {
		return false
	}
	seen := make(map[string]bool, len(matrix.Rows))
	failed := false
	for _, row := range matrix.Rows {
		if seen[row.Kind] || row.Version != 1 || row.Family != strings.SplitN(row.Kind, ".", 2)[0] {
			return false
		}
		seen[row.Kind] = true
		if healthy && (!row.Healthy || row.Reason != "present") {
			return false
		}
		if row.Kind == failedKind && !row.Healthy && row.Reason == "unhealthy" {
			failed = true
		}
	}
	for _, kind := range ordinaryExpectedCapabilityKinds {
		if !seen[kind] {
			return false
		}
	}
	return healthy || failed
}

// Trigger fresh supervisor reads until the actual Center logs the requested state.
// after excludes earlier transitions when proving a failure and recovery.
func ordinaryWaitCapability(t *testing.T, f *ordinaryColdFixture, center string, after int, healthy bool, failedKind string) int {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		policy := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/settings/record-trash", nil, nil))
		if policy["status"] != "disabled" {
			t.Fatal("public trash policy was enabled")
		}
		matrices := ordinaryCapabilityLogs(t, f, center)
		if len(matrices) > after && ordinaryMatrixMatches(matrices[len(matrices)-1], healthy, failedKind) {
			return len(matrices)
		}
		if time.Now().After(deadline) {
			t.Fatalf("Center did not publish requested capability state (healthy=%t, failed kind=%s, transitions=%d, last=%+v)", healthy, failedKind, len(matrices), func() any {
				if len(matrices) == 0 {
					return nil
				}
				return matrices[len(matrices)-1]
			}())
		}
		select {
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func ordinaryAssertPublicDeletionClosed(t *testing.T, f *ordinaryColdFixture, record string) {
	t.Helper()
	response := f.requestHTTP(t, 503, "POST", "/api/records/"+record+"/permanent-delete-preview", map[string]any{}, nil)
	if coldString(t, coldJSON(t, response), "code") != "deletion_safety_unavailable" {
		t.Fatal("new deletion was not refused during outage")
	}
}

func ordinaryAssertPublicDeletionAvailable(t *testing.T, f *ordinaryColdFixture, record string) {
	t.Helper()
	preview := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/records/"+record+"/permanent-delete-preview", map[string]any{}, nil))
	if coldString(t, preview, "reservation_id") == "" || coldString(t, preview, "deletion_request_token") == "" || preview["completion_scope"] != "online_only" {
		t.Fatal("ordinary deletion preview did not return its online-only reservation")
	}
}

// Check the six actual installed bytes and their protection in the live image.
func ordinaryAssertPackagedPrograms(t *testing.T, f *ordinaryColdFixture) {
	t.Helper()
	center := ordinaryCenterID(t, f)
	programs := []string{"houfeng-center", "houfeng-content-processor", "houfeng-record-deletion-worker", "houfeng-record-platform-admin", "houfeng-backup", "houfeng-restore"}
	result := string(coldCommand(t, f.ctx, "/usr/bin/docker", "exec", center, "sh", "-c", "cd /usr/local/bin && sha256sum -c /usr/share/houfeng/ordinary-programs.sha256"))
	lines := strings.Split(strings.TrimSpace(result), "\n")
	if len(lines) != len(programs) {
		t.Fatal("packaged program manifest does not contain six entries")
	}
	for i, name := range programs {
		if lines[i] != name+": OK" {
			t.Fatalf("packaged program digest failed for %s", name)
		}
		mode := strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "exec", center, "stat", "-c", "%u:%g:%a", "/usr/local/bin/"+name)))
		if mode != "0:0:755" {
			t.Fatalf("packaged program %s has unexpected ownership or mode %s", name, mode)
		}
	}
	mode := strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "exec", center, "stat", "-c", "%u:%g:%a", "/usr/share/houfeng/ordinary-programs.sha256")))
	if mode != "0:0:444" {
		t.Fatalf("packaged program manifest has unexpected ownership or mode %s", mode)
	}
}

// The worker transition is separate from the worker-cut fixture: that fixture
// deliberately freezes the worker while using its low-level issuer.
func ordinaryAssertWorkerCapabilityTransition(t *testing.T, f *ordinaryColdFixture, record string) {
	t.Helper()
	center := ordinaryCenterID(t, f)
	before := ordinaryWaitCapability(t, f, center, 0, true, "")
	ordinaryAssertPublicDeletionAvailable(t, f, record)
	f.compose(t, "stop", "houfeng-record-deletion-worker")
	restart := true
	defer func() {
		if restart {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/usr/bin/docker", "compose", "--project-directory", f.work, "--project-name", f.project, "start", "houfeng-record-deletion-worker")
			cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
			if err := cmd.Run(); err != nil {
				t.Errorf("restore fixture worker: %v", err)
			}
		}
	}()
	stopped := ordinaryWaitCapability(t, f, center, before, false, "deletion.record_markdown_client")
	ordinaryAssertPublicDeletionClosed(t, f, record)
	f.compose(t, "start", "houfeng-record-deletion-worker")
	restart = false
	ordinaryWaitCapability(t, f, center, stopped, true, "")
	ordinaryAssertPublicDeletionAvailable(t, f, record)
}

// The same Center must remeasure a repaired package. A subsequent restart
// must also establish its own proof without relying on earlier observations.
func ordinaryAssertManifestInvalidation(t *testing.T, f *ordinaryColdFixture, record string) {
	t.Helper()
	center := ordinaryCenterID(t, f)
	before := ordinaryWaitCapability(t, f, center, 0, true, "")
	const manifest = "/usr/share/houfeng/ordinary-programs.sha256"
	const saved = "/usr/share/houfeng/ordinary-programs.sha256.fixture-saved"
	coldCommand(t, f.ctx, "/usr/bin/docker", "exec", "--user", "0", center, "mv", manifest, saved)
	restore := true
	defer func() {
		if restore {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/usr/bin/docker", "exec", "--user", "0", center, "mv", saved, manifest)
			if err := cmd.Run(); err != nil {
				t.Errorf("restore fixture manifest: %v", err)
			}
		}
	}()
	failed := ordinaryWaitCapability(t, f, center, before, false, "backup.orchestration")
	ordinaryAssertPublicDeletionClosed(t, f, record)
	coldCommand(t, f.ctx, "/usr/bin/docker", "exec", "--user", "0", center, "mv", saved, manifest)
	restore = false
	repaired := ordinaryWaitCapability(t, f, center, failed, true, "")
	coldCommand(t, f.ctx, "/usr/bin/docker", "restart", center)
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	// Snapshot after the old process has stopped, so a late asynchronous
	// transition from it cannot be mistaken for the restarted Center's proof.
	afterRestart := len(ordinaryCapabilityLogs(t, f, center))
	if afterRestart < repaired {
		t.Fatal("Center restart lost earlier transition logs")
	}
	ordinaryWaitCapability(t, f, center, afterRestart, true, "")
	ordinaryAssertPublicDeletionAvailable(t, f, record)
	t.Log(fmt.Sprintf("packaged proof invalidation and process requalification observed for %s", f.project))
}
