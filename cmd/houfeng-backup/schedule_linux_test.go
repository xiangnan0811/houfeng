package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/upgradebackup"
)

func TestRetirementKeepsPinnedArchiveUntilRelease(t *testing.T) {
	work := filepath.Join(t.TempDir(), "project")
	root := work + ".backups"
	export := filepath.Join(root, "export")
	if err := os.MkdirAll(export, 0700); err != nil {
		t.Fatal(err)
	}
	m := manager{root: root, export: export}
	a := newArchive(time.Now(), "daily")
	a.Bytes, a.SHA = 1, strings.Repeat("0", 64)
	a.evidence = upgradebackup.Evidence{Identity: recordbackup.ComposeBundleIdentity{DeploymentID: "dp-test"}}
	s := ledger{Policy: policy{true, "04:00", 1}}
	s.complete(a, "revision")
	if err := m.save(s); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(export, a.ID)
	if err := os.WriteFile(path, []byte("archive"), 0600); err != nil {
		t.Fatal(err)
	}
	pins := filepath.Join(root, "upgrade-pins")
	if err := os.Mkdir(pins, 0700); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(struct {
		Archive  archive                `json:"archive"`
		Evidence upgradebackup.Evidence `json:"evidence"`
	}{a, a.evidence})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pins, "op.json"), body, 0600); err != nil {
		t.Fatal(err)
	}
	other := newArchive(time.Now(), "manual")
	otherPath := filepath.Join(export, other.ID)
	if err := os.WriteFile(otherPath, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	s.Archives = nil
	s.Retiring = []string{a.ID, other.ID}
	if err := m.save(s); err != nil {
		t.Fatal(err)
	}
	if err := m.retire(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil || len(m.state.Retiring) != 1 {
		t.Fatalf("pinned archive retired: %v", err)
	}
	if _, err := os.Stat(otherPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unrelated retirement blocked: %v", err)
	}
	if err := upgradebackup.Release(work, "op"); err != nil {
		t.Fatal(err)
	}
	if err := m.retire(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || len(m.state.Retiring) != 0 {
		t.Fatalf("retirement after release: %v", err)
	}
}

func TestCaptureEvidenceStaysPrivate(t *testing.T) {
	a := newArchive(time.Now(), "manual")
	a.evidence = upgradebackup.Evidence{Identity: recordbackup.ComposeBundleIdentity{DeploymentID: "dp-test"}}
	s := ledger{Policy: policy{true, "04:00", 1}}
	s.complete(a, "revision")
	body, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored ledger
	if err := json.Unmarshal(body, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.UpgradeEvidence[a.ID].Identity.DeploymentID != "dp-test" {
		t.Fatal("missing catalog evidence")
	}
	public, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), "dp-test") {
		t.Fatal("deployment evidence leaked into management API")
	}
}

func TestBackupCalendarAndIdentityChanges(t *testing.T) {
	now := time.Date(2026, 12, 18, 19, 59, 0, 0, time.UTC)
	s := ledger{Policy: policy{true, "04:00", 3}, Covered: "a", Daily: "2026-12-17"}
	if s.due(now, "a") != "daily" {
		t.Fatal("missed yesterday before today's slot")
	}
	s.complete(archive{Kind: "daily", Created: now}, "a")
	if s.due(now, "a") != "" || !s.next(now).Equal(now.Add(time.Minute)) {
		t.Fatal("incorrect Beijing schedule")
	}
	now = now.Add(time.Minute)
	if s.due(now, "b") != "daily" {
		t.Fatal("missed daily")
	}
	s.complete(archive{Kind: "daily", Created: now}, "b")
	if s.due(now, "b") != "" || s.due(now, "c") != "" || s.due(now.Add(4*time.Minute), "d") != "" || s.due(now.Add(5*time.Minute), "e") != "identity" {
		t.Fatal("burst did not coalesce")
	}
	s.complete(archive{Kind: "identity", Created: now}, "e")
	if s.due(now, "f") != "" || s.PendingSince.IsZero() {
		t.Fatal("change during cut was lost")
	}
	s.RetryAt = now.Add(10 * time.Minute)
	if s.due(now.Add(8*time.Minute), "f") != "" || s.due(now.Add(11*time.Minute), "f") != "identity" {
		t.Fatal("retry timing")
	}
	if s.due(now.Add(3*24*time.Hour), "g") != "daily" {
		t.Fatal("catch-up missed")
	}
	s.Policy.Enabled = false
	if s.due(now.Add(4*24*time.Hour), "g") != "" {
		t.Fatal("disabled schedule ran")
	}
	s.Manual = true
	if s.due(now.Add(4*24*time.Hour), "g") != "manual" {
		t.Fatal("disabled schedule prevented manual backup")
	}
}
func TestInterruptedPublicationPreservesPriorCutAndRetries(t *testing.T) {
	m := manager{root: t.TempDir(), export: t.TempDir()}
	a := newArchive(time.Now(), "daily")
	a.Bytes = 1
	a.SHA = strings.Repeat("0", 64)
	id := newArchive(time.Now(), "manual").ID
	if err := m.save(ledger{Policy: policy{true, "04:00", 3}, Manual: true, Publishing: id, Archives: []archive{a}}); err != nil {
		t.Fatal(err)
	}
	paths := []string{id + ".images", id + ".sha256", id}
	for _, name := range append(paths, a.ID) {
		if err := os.WriteFile(filepath.Join(m.export, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(m.root, ".cut-"+id), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.load(); err != nil {
		t.Fatal(err)
	}
	if !m.state.Manual || m.state.Publishing != "" || m.state.Archives[0].ID != a.ID {
		t.Fatal("interrupted manual capture not retried")
	}
	for _, name := range paths {
		if _, err := os.Stat(filepath.Join(m.export, name)); !os.IsNotExist(err) {
			t.Fatal("uncommitted export left after restart")
		}
	}
	if _, err := os.Stat(filepath.Join(m.export, a.ID)); err != nil {
		t.Fatal("previous backup lost")
	}
}

func TestBackupManagerDurableControls(t *testing.T) {
	m := &manager{root: t.TempDir(), export: t.TempDir(), project: t.TempDir(), wake: make(chan struct{}, 1)}
	if err := os.MkdirAll(filepath.Join(m.project, "maintenance/backup"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := m.load(); err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string, code int) string {
		t.Helper()
		w := httptest.NewRecorder()
		m.handle(w, httptest.NewRequest(method, managementPath+path, strings.NewReader(body)))
		if w.Code != code {
			t.Fatalf("%s %s got %d", method, path, w.Code)
		}
		return w.Body.String()
	}
	for _, bad := range []string{`{"time":"01:20","keep":3}`, `{"enabled":true,"time":"04:00","keep":0}`, `{"enabled":true,"time":"25:05","keep":3}`, `{"enabled":true,"time":"04:00","keep":3,"path":"/"}`} {
		send("PUT", "", bad, 400)
	}
	send("PUT", "", `{"enabled":true,"time":"05:12","keep":2}`, 200)
	marker := filepath.Join(m.project, "maintenance/backup/automatic.enabled")
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("missing enabled marker")
	}
	send("PUT", "", `{"enabled":false,"time":"05:12","keep":2}`, 200)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("paused policy still marked enabled")
	}
	send("POST", "/run", "{}", 202)
	send("POST", "/run", "{}", 409)
	restarted := manager{root: m.root, export: m.export}
	if err := restarted.load(); err != nil || !restarted.state.Manual || restarted.state.Policy.Time != "05:12" {
		t.Fatal("restart lost queued request or policy")
	}
	special := filepath.Join(m.export, "special.age")
	if err := os.WriteFile(special, []byte("protected"), 0600); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i, kind := range []string{"daily", "daily", "daily", "manual", "identity", "identity"} {
		id := fmt.Sprintf("houfeng-202612%02dT000000Z-%s-%016x.age", i+1, kind, i)
		path := filepath.Join(m.root, id)
		ids = append(ids, id)
		if err := os.WriteFile(path, []byte("encrypted bytes"), 0600); err != nil {
			t.Fatal(err)
		}
		a, err := publish(path, m.export, archive{ID: id, Kind: kind, Created: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		next := m.state
		next.complete(a, "a")
		if err = m.save(next); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.retire(); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 3} {
		send("GET", "/"+ids[i]+"/download", "", 404)
		if _, err := os.Stat(filepath.Join(m.export, ids[i])); !os.IsNotExist(err) {
			t.Fatal("expired file remains")
		}
	}
	for _, i := range []int{1, 2, 4, 5} {
		if send("GET", "/"+ids[i]+"/download", "", 200) != "encrypted bytes" {
			t.Fatal("wrong download")
		}
	}
	if _, err := os.Stat(special); err != nil {
		t.Fatal("special backup removed")
	}
	send("GET", "/special.age/download", "", 404)
	var status managementStatus
	if err := json.Unmarshal([]byte(send("GET", "", "", 200)), &status); err != nil || len(status.Archives) != 4 || status.Pending {
		t.Fatal("wrong status after manual completion")
	}
	w := httptest.NewRecorder()
	m.authorized(w, httptest.NewRequest("GET", managementPath, nil))
	if w.Code != 403 {
		t.Fatal("unknown peer accepted")
	}
}
