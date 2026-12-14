package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"houfeng/internal/center/accessadmin"
	"houfeng/internal/center/http/sessionctx"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/records"
	"houfeng/internal/center/store"
)

type trashPolicyTestStore struct {
	readID  string
	updated bool
	err     error
}

func (p *trashPolicyTestStore) Read(_ context.Context, id string) (store.RecordTrashStatus, error) {
	p.readID = id
	return store.RecordTrashStatus{Version: 1, RetentionDays: 30, CapacityBytes: 1_000_000_000, Status: "disabled"}, p.err
}
func (p *trashPolicyTestStore) Update(_ context.Context, _ string, _, _, _ int64) (store.RecordTrashStatus, error) {
	p.updated = true
	return store.RecordTrashStatus{Version: 2, RetentionDays: 30, CapacityBytes: 1_000_000_000, Status: "disabled"}, p.err
}

type trashPolicyTestReader struct{ err error }

func (r trashPolicyTestReader) GetRecord(context.Context, records.RecordGetRequest) (records.Record, error) {
	return records.Record{}, r.err
}

func TestRecordTrashSettingsAuthorizationAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name, method, actor, body string
		supervisor                error
		want                      int
	}{
		{"unauthenticated", "GET", "", "", nil, 401},
		{"non-supervisor", "GET", "u", "", accessadmin.ErrManagementForbidden, 403},
		{"wrong method", "POST", "u", "", nil, 405},
		{"missing version", "PUT", "u", `{"retention_days":30,"capacity_bytes":1000000}`, nil, 400},
		{"fractional capacity", "PUT", "u", `{"version":1,"retention_days":30,"capacity_bytes":1000001}`, nil, 400},
		{"retention out of range", "PUT", "u", `{"version":1,"retention_days":36501,"capacity_bytes":1000000}`, nil, 400},
		{"valid update", "PUT", "u", `{"version":1,"retention_days":30,"capacity_bytes":1000000}`, nil, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &trashPolicyTestStore{}
			svc := accessadmin.New(&accessAdminHandlerRepository{supervisorErr: tc.supervisor}, accessadmin.Options{})
			req := httptest.NewRequest(tc.method, "/api/settings/record-trash", strings.NewReader(tc.body))
			if tc.actor != "" {
				req = req.WithContext(sessionctx.WithUserID(req.Context(), tc.actor))
			}
			res := httptest.NewRecorder()
			RecordTrashSettings(svc, p, nil).ServeHTTP(res, req)
			if res.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", res.Code, tc.want, res.Body.String())
			}
			if res.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal("missing private cache control")
			}
			if p.updated != (tc.name == "valid update") {
				t.Fatalf("update called: %v", p.updated)
			}
		})
	}
}

func TestRecordTrashSettingsRecordReadAndConflict(t *testing.T) {
	svc := accessadmin.New(&accessAdminHandlerRepository{}, accessadmin.Options{})
	for _, tc := range []struct {
		name   string
		reader RecordTrashReader
		wantID string
	}{
		{"authorized", trashPolicyTestReader{}, "rec_example"},
		{"denied", trashPolicyTestReader{err: errors.New("denied")}, ""},
		{"unavailable", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &trashPolicyTestStore{}
			req := httptest.NewRequest(http.MethodGet, "/api/settings/record-trash?record_id=rec_example", nil)
			ctx := sessionctx.WithUserID(req.Context(), "u")
			ctx = sessionctx.WithActorScope(ctx, recordauth.ActorScope{})
			req = req.WithContext(ctx)
			res := httptest.NewRecorder()
			RecordTrashSettings(svc, p, tc.reader).ServeHTTP(res, req)
			if res.Code != 200 || p.readID != tc.wantID {
				t.Fatalf("status %d, record %q", res.Code, p.readID)
			}
			var response map[string]any
			if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil || response["status"] != "disabled" {
				t.Fatalf("unexpected response %s", res.Body.String())
			}
		})
	}
	p := &trashPolicyTestStore{err: store.ErrRecordTrashConflict}
	req := httptest.NewRequest(http.MethodPut, "/api/settings/record-trash", strings.NewReader(`{"version":1,"retention_days":30,"capacity_bytes":1000000}`))
	req = req.WithContext(sessionctx.WithUserID(req.Context(), "u"))
	res := httptest.NewRecorder()
	RecordTrashSettings(svc, p, nil).ServeHTTP(res, req)
	if res.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409", res.Code)
	}
}
