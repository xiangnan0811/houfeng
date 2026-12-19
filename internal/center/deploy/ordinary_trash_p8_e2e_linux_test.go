//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/backupfence"
)

func p8CreateRecord(t *testing.T, f *ordinaryColdFixture, subject, label string) string {
	t.Helper()
	draft := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{"payload": f.payload(subject, "# P8 fixture "+label, []string{})}, nil))
	created := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/records", map[string]any{"draft_id": coldString(t, draft, "draft_id"), "draft_etag": coldString(t, draft, "etag")}, map[string]string{"Idempotency-Key": "p8-create-" + label}))
	return coldString(t, created, "record_id")
}

func p8Policy(t *testing.T, f *ordinaryColdFixture) map[string]any {
	t.Helper()
	return coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/settings/record-trash", nil, nil))
}

func p8Toggle(t *testing.T, f *ordinaryColdFixture, enabled bool) map[string]any {
	t.Helper()
	policy := p8Policy(t, f)
	version, ok := policy["version"].(float64)
	if !ok || version < 1 {
		t.Fatal("missing trash policy version")
	}
	result := coldJSON(t, f.requestHTTP(t, 200, "PUT", "/api/settings/record-trash/activation", map[string]any{"version": version, "enabled": enabled, "acknowledged": true}, nil))
	if result["enabled"] != enabled || result["supported"] != true {
		t.Fatal("trash activation did not persist on supported ordinary runtime")
	}
	return result
}

func p8Request(t *testing.T, f *ordinaryColdFixture, method, path string, body any, headers map[string]string) (int, map[string]any) {
	t.Helper()
	var input io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		input = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(f.ctx, method, f.origin+path, input)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", f.origin)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	response, err := f.client.Do(req)
	if err != nil {
		t.Fatalf("HTTP %s %s failed: %v", method, path, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode == http.StatusAccepted && response.Header.Get("Retry-After") == "" {
		t.Fatal("pending deletion omitted Retry-After")
	}
	return response.StatusCode, coldJSON(t, data)
}

func p8WaitOperation(t *testing.T, f *ordinaryColdFixture, operation string) {
	t.Helper()
	p8WaitOperationUntil(t, f, operation, time.Now().Add(4*time.Minute))
}

func p8WaitOperationUntil(t *testing.T, f *ordinaryColdFixture, operation string, deadline time.Time) {
	t.Helper()
	for {
		code, result := p8Request(t, f, "GET", "/api/record-deletions/"+operation, nil, nil)
		if code == 200 && result["operation_id"] == operation && result["state"] == "online_purged" {
			return
		}
		if code != 202 || result["operation_id"] != operation || result["state"] != "online_purging" {
			t.Fatalf("unexpected operation status %d: %#v", code, result)
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not finish public deletion")
		}
		select {
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func p8AwaitPreview(t *testing.T, f *ordinaryColdFixture, record string) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		code, result := p8Request(t, f, "POST", "/api/records/"+record+"/permanent-delete-preview", map[string]any{}, nil)
		if code == 200 && result["completion_scope"] == "online_only" {
			return
		}
		if code != 503 || result["code"] != "deletion_safety_unavailable" || time.Now().After(deadline) {
			t.Fatalf("worker recovery preview returned %d", code)
		}
		select {
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func p8ManualAndOutage(t *testing.T, f *ordinaryColdFixture, subject string) {
	t.Helper()
	id := coldRandom(t, 8)
	archived := p8CreateRecord(t, f, subject, "archive-"+id)
	f.requestHTTP(t, 200, "POST", "/api/records/"+archived+"/archive", nil, map[string]string{"Idempotency-Key": "p8-archive-" + id})
	f.requestHTTP(t, 409, "POST", "/api/records/"+archived+"/permanent-delete-preview", map[string]any{}, nil)
	f.requestHTTP(t, 200, "POST", "/api/records/"+archived+"/restore", nil, map[string]string{"Idempotency-Key": "p8-unarchive-" + id})
	ordinaryAssertPublicDeletionAvailable(t, f, archived)

	record := p8CreateRecord(t, f, subject, "manual-"+id)
	preview := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/records/"+record+"/permanent-delete-preview", map[string]any{}, nil))
	reservation := coldString(t, preview, "reservation_id")
	token := coldString(t, preview, "deletion_request_token")
	scopes, ok := preview["online_purge_scopes"].([]any)
	backup, backupOK := preview["backup_inventory"].(map[string]any)
	if !ok || len(scopes) != 9 || preview["completion_scope"] != "online_only" || !backupOK || backup["availability"] != "unavailable" || backup["managed_backup"] != nil {
		t.Fatal("invalid online-only manual preview")
	}
	f.requestHTTP(t, 400, "POST", "/api/records/"+record+"/permanent-delete", map[string]any{"reservation_id": reservation}, map[string]string{"Idempotency-Key": token})
	body := map[string]any{"reservation_id": reservation, "confirmed": true}
	headers := map[string]string{"Idempotency-Key": token}
	code, accepted := p8Request(t, f, "POST", "/api/records/"+record+"/permanent-delete", body, headers)
	if code != 202 {
		t.Fatalf("manual confirmation returned %d", code)
	}
	operation := coldString(t, accepted, "operation_id")
	p8WaitOperation(t, f, operation)
	db := recoveryDatabase(t, f)
	if snapshot := workerSnapshot(t, f.ctx, db, operation); !strings.HasPrefix(snapshot, "online_purged|9|") {
		t.Fatal("manual worker did not retain nine terminal receipts")
	}
	recoveryAssertPurgedRecordAbsent(t, f.ctx, db, record)
	newRecord := p8CreateRecord(t, f, subject, "offline-"+id)
	f.compose(t, "stop", "houfeng-record-deletion-worker")
	stopped := true
	defer func() {
		if stopped {
			f.compose(t, "start", "houfeng-record-deletion-worker")
		}
	}()
	ordinaryAssertPublicDeletionClosed(t, f, newRecord)
	code, replay := p8Request(t, f, "POST", "/api/records/"+record+"/permanent-delete", body, headers)
	if code != 202 || replay["operation_id"] != operation || replay["state"] != "online_purged" {
		t.Fatal("bound manual replay changed while worker was offline")
	}
	p8WaitOperation(t, f, operation)
	f.compose(t, "start", "houfeng-record-deletion-worker")
	stopped = false
	workerWaitParticipant(t, f.ctx, f.work+"/maintenance/backup/deletion-worker")
	p8AwaitPreview(t, f, newRecord)
}

// The test advances only its disposable database's timestamps to model three
// elapsed days. Production clocks and schedules are never changed.
func p8AutomaticAndRestoreSource(t *testing.T, f *ordinaryColdFixture, subject, db string) map[string]any {
	t.Helper()
	id := coldRandom(t, 8)
	policy := p8Policy(t, f)
	if policy["enabled"] != false || policy["supported"] != true {
		t.Fatal("ordinary policy did not start OFF")
	}
	policy = coldJSON(t, f.requestHTTP(t, 200, "PUT", "/api/settings/record-trash", map[string]any{"version": policy["version"], "retention_days": 1, "capacity_bytes": 1000000000}, nil))
	record := p8CreateRecord(t, f, subject, "automatic-"+id)
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]+$`).MatchString(record) {
		t.Fatal("invalid fixture record identity")
	}
	detail := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/records/"+record, nil, nil))
	f.requestHTTP(t, 200, "POST", "/api/records/"+record+"/trash", map[string]any{"current_revision_id": detail["current_revision_id"], "lock_version": detail["lock_version"], "authorization_epoch": detail["authorization_epoch"]}, map[string]string{"Idempotency-Key": "p8-trash-" + id})
	enabled := p8Toggle(t, f, true)
	if enabled["version"] != policy["version"].(float64)+1 {
		t.Fatal("enabling did not advance policy version")
	}
	graceSQL := `select (g.grace_until>=a.enabled_at+interval '1 day')::text || '|' || extract(epoch from g.grace_until)::text from record_platform_internal.record_trash_grace g cross join record_platform_internal.record_trash_automation a where g.record_id='` + record + `'`
	first := strings.Split(strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, graceSQL))), "|")
	if len(first) != 2 || first[0] != "true" {
		t.Fatal("first enable did not freeze full retention")
	}
	same := p8Toggle(t, f, true)
	if same["version"] != enabled["version"] || strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, graceSQL))) != strings.Join(first, "|") {
		t.Fatal("same-state request renewed grace")
	}
	p8Toggle(t, f, false)
	again := p8Toggle(t, f, true)
	second := strings.Split(strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, graceSQL))), "|")
	if len(second) != 2 || second[0] != "true" {
		t.Fatal("re-enable did not freeze full retention")
	}
	firstEpoch, firstErr := strconv.ParseFloat(first[1], 64)
	secondEpoch, secondErr := strconv.ParseFloat(second[1], 64)
	if firstErr != nil || secondErr != nil || secondEpoch < firstEpoch {
		t.Fatal("re-enable shortened grace")
	}
	count := `select count(*) from public.record_purge_operations p join public.deletion_reservations r using(reservation_id) where r.object_id='` + record + `'`
	if strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, count))) != "0" {
		t.Fatal("grace-protected record was issued")
	}
	activation := map[string]any{"version": again["version"], "enabled": true, "acknowledged": true}
	center := ordinaryCenterID(t, f)
	if err := backupfence.WithFreeze(f.ctx, f.work+"/maintenance/backup", func(ctx context.Context) error {
		recoveryFixtureSQL(t, ctx, db, `begin; update public.records set trashed_at=clock_timestamp()-interval '3 days' where record_id='`+record+`'; update record_platform_internal.record_trash_grace set trashed_at=(select trashed_at from public.records where record_id='`+record+`'),grace_until=clock_timestamp()-interval '1 day' where record_id='`+record+`'; update record_platform_internal.record_trash_policy_settings set first_enabled_at=clock_timestamp()-interval '3 days' where singleton; commit`)
		f.requestHTTP(t, 503, "PUT", "/api/settings/record-trash/activation", activation, nil)
		coldCommand(t, ctx, "/usr/bin/docker", "restart", center)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
		if strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, count))) != "0" {
			t.Fatal("automatic issuance crossed backup freeze and Center restart")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	resumed := coldJSON(t, f.requestHTTP(t, 200, "PUT", "/api/settings/record-trash/activation", activation, nil))
	if resumed["version"] != again["version"] || resumed["enabled"] != true {
		t.Fatal("same activation did not resume after backup freeze")
	}
	if current := p8Policy(t, f); current["enabled"] != true || current["version"] != again["version"] {
		t.Fatal("restart changed enabled policy or minted a new activation")
	}
	query := `select p.operation_id || '|' || p.operation_state from public.record_purge_operations p join public.deletion_reservations r using(reservation_id) where r.object_id='` + record + `'`
	deadline := time.Now().Add(4 * time.Minute)
	for {
		parts := strings.Split(strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, query))), "|")
		if len(parts) == 2 && parts[1] == "online_purged" {
			if !strings.HasPrefix(workerSnapshot(t, f.ctx, db, parts[0]), "online_purged|9|") {
				t.Fatal("automatic operation lacks terminal worker receipts")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("automatic policy did not settle after restart: %v", parts)
		}
		select {
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		case <-time.After(time.Second):
		}
	}
	recoveryAssertPurgedRecordAbsent(t, f.ctx, db, record)
	// Opting out remains possible while the worker is down; a new opt-in
	// requires a fresh healthy observation after the worker returns.
	probe := p8CreateRecord(t, f, subject, "policy-outage-"+id)
	f.compose(t, "stop", "houfeng-record-deletion-worker")
	stopped := true
	defer func() {
		if stopped {
			f.compose(t, "start", "houfeng-record-deletion-worker")
		}
	}()
	disabled := p8Toggle(t, f, false)
	f.requestHTTP(t, 503, "PUT", "/api/settings/record-trash/activation", map[string]any{"version": disabled["version"], "enabled": true, "acknowledged": true}, nil)
	if p8Policy(t, f)["enabled"] != false {
		t.Fatal("failed opt-in changed persisted policy")
	}
	f.compose(t, "start", "houfeng-record-deletion-worker")
	stopped = false
	workerWaitParticipant(t, f.ctx, f.work+"/maintenance/backup/deletion-worker")
	p8AwaitPreview(t, f, probe)
	p8Toggle(t, f, true)
	t.Log("automatic test advanced disposable database timestamps to model elapsed retention")
	return p8Policy(t, f)
}

func p8AssertRestoredOff(t *testing.T, f *ordinaryColdFixture, source map[string]any) {
	t.Helper()
	actual := p8Policy(t, f)
	if actual["enabled"] != false || actual["status"] != "disabled" || actual["retention_days"] != source["retention_days"] || actual["capacity_bytes"] != source["capacity_bytes"] || actual["version"] != source["version"].(float64)+1 {
		t.Fatalf("restored opt-in/settings mismatch: %s", fmt.Sprint(actual))
	}
}
