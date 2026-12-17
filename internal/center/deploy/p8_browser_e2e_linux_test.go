//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestP8BrowserTCPBridge forwards a single browser connection into the
// network-isolated fixture host. It is invoked only by the private runner.
func TestP8BrowserTCPBridge(t *testing.T) {
	port, err := strconv.Atoi(os.Getenv("HOUFENG_P8_BRIDGE_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Skip("requires the private browser bridge")
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 10*time.Second)
	if err != nil {
		os.Exit(2)
	}
	defer conn.Close()
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		if tcp, ok := conn.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
	}()
	_, err = io.Copy(os.Stdout, conn)
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// TestP8BrowserComposeE2E uses the installed candidate and a real worker. The
// external Chromium process communicates only through the fixture host bridge.
func TestP8BrowserComposeE2E(t *testing.T) {
	if os.Getenv("HOUFENG_P8_BROWSER_E2E") != "1" {
		t.Skip("requires isolated packaged browser fixture")
	}
	image := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if os.Geteuid() != 0 || !strings.HasPrefix(image, "sha256:") || len(image) != 71 {
		t.Fatal("requires root and an immutable candidate image")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Minute)
	defer cancel()
	id := coldRandom(t, 8)
	parent := filepath.Join("/fixture-restores", "p8-browser-"+id)
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	source := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "source"), project: "hfp8browser" + id, operation: "p8browser" + id, password: coldRandom(t, 24), overlay: "compose.proxy-network.yaml", targetC88: true}
	target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "unused"), project: "hfp8unused" + id, operation: "p8unused" + id, overlay: source.overlay, targetC88: true}
	recoveryStartOrdinarySource(t, ctx, source, target, image, "network", false)
	ordinaryAssertPackagedPrograms(t, source)
	ordinaryWaitCapability(t, source, ordinaryCenterID(t, source), 0, true, "")
	subject := coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "browser fixture", "lifecycle_status": "active"}, nil))
	subjectID := coldString(t, subject, "vps_id")
	create := func(title string, trash bool) string {
		t.Helper()
		payload := source.payload(subjectID, "# "+title, []string{})
		payload["title"] = title
		draft := coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{"payload": payload}, nil))
		created := coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/records", map[string]any{"draft_id": coldString(t, draft, "draft_id"), "draft_etag": coldString(t, draft, "etag")}, map[string]string{"Idempotency-Key": "p8-" + coldRandom(t, 12)}))
		recordID := coldString(t, created, "record_id")
		if trash {
			detail := coldJSON(t, source.requestHTTP(t, 200, "GET", "/api/records/"+recordID, nil, nil))
			basis := map[string]any{"current_revision_id": detail["current_revision_id"], "lock_version": detail["lock_version"], "authorization_epoch": detail["authorization_epoch"]}
			source.requestHTTP(t, 200, "POST", "/api/records/"+recordID+"/trash", basis, map[string]string{"Idempotency-Key": "p8-trash-" + coldRandom(t, 12)})
		}
		return recordID
	}
	manual := create("P8 browser manual", false)
	oldOne := create("P8 browser overdue one", true)
	oldTwo := create("P8 browser overdue two", true)
	db := recoveryDatabase(t, source)
	result := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, fmt.Sprintf(`with changed as (update public.records set trashed_at=clock_timestamp()-interval '90 days' where record_id in ('%s','%s') and lifecycle='trashed' returning 1) select count(*) from changed`, oldOne, oldTwo))))
	if result != "2" {
		t.Fatal("could not establish overdue fixture records")
	}
	base, err := url.Parse(source.origin)
	if err != nil || base.Scheme != "https" || base.Hostname() != "127.0.0.1" {
		t.Fatal("unexpected browser fixture origin")
	}
	control := struct {
		Base     string `json:"base"`
		Username string `json:"username"`
		Password string `json:"password"`
		Manual   string `json:"manual"`
		OldOne   string `json:"old_one"`
		OldTwo   string `json:"old_two"`
	}{source.origin, "coldfixture", source.password, manual, oldOne, oldTwo}
	encoded, err := json.Marshal(control)
	if err != nil {
		t.Fatal(err)
	}
	controlPath := "/fixture-restores/p8-browser-control.json"
	resultPath := "/fixture-restores/p8-browser-result.json"
	defer os.Remove(controlPath)
	defer os.Remove(resultPath)
	coldWrite(t, controlPath+".tmp", encoded, 0600)
	if err := os.Rename(controlPath+".tmp", controlPath); err != nil {
		t.Fatal(err)
	}
	for {
		data, err := os.ReadFile(resultPath)
		if err == nil {
			var report struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(data, &report) != nil || report.Status != "PASS" {
				t.Fatal("packaged Chromium scenario failed")
			}
			break
		}
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("packaged Chromium scenario did not complete")
		case <-time.After(200 * time.Millisecond):
		}
	}
}
