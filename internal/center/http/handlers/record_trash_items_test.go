package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/accessadmin"
	"houfeng/internal/center/http/sessionctx"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/records"
	"houfeng/internal/center/store"
)

type trashActivationStub struct {
	called                bool
	actor                 string
	version               int64
	enabled, acknowledged bool
	err                   error
}

func (s *trashActivationStub) SetTrashEnabled(_ context.Context, actor string, version int64, enabled, acknowledged bool) (store.RecordTrashStatus, error) {
	s.called, s.actor, s.version, s.enabled, s.acknowledged = true, actor, version, enabled, acknowledged
	return store.RecordTrashStatus{Version: version + 1}, s.err
}

type trashItemsStub struct {
	items []store.TrashItem
	err   error
}

func (s trashItemsStub) TrashItems(context.Context, string) ([]store.TrashItem, error) {
	return s.items, s.err
}

type trashItemsReader struct {
	records  map[string]records.Record
	failures map[string]error
}

func (r trashItemsReader) GetRecord(_ context.Context, request records.RecordGetRequest) (records.Record, error) {
	if err := r.failures[request.RecordID]; err != nil {
		return records.Record{}, err
	}
	return r.records[request.RecordID], nil
}

func TestRecordTrashActivationValidatesAndPropagatesConflicts(t *testing.T) {
	for _, tc := range []struct {
		name, body           string
		supervisor, storeErr error
		want                 int
		called               bool
	}{
		{"missing acknowledgement", `{"version":1,"enabled":true}`, nil, nil, 400, false},
		{"unknown field", `{"version":1,"enabled":true,"acknowledged":true,"actor_id":"other"}`, nil, nil, 400, false},
		{"invalid version", `{"version":0,"enabled":true,"acknowledged":true}`, nil, nil, 400, false},
		{"non supervisor", `{"version":1,"enabled":true,"acknowledged":true}`, accessadmin.ErrManagementForbidden, nil, 403, false},
		{"stale boundary", `{"version":3,"enabled":true,"acknowledged":false}`, nil, store.ErrRecordTrashConflict, 409, true},
		{"readiness unavailable", `{"version":3,"enabled":false,"acknowledged":false}`, nil, recorddeletion.ErrDeletionSafetyUnavailable, 503, true},
		{"disable", `{"version":3,"enabled":false,"acknowledged":false}`, nil, nil, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control := &trashActivationStub{err: tc.storeErr}
			svc := accessadmin.New(&accessAdminHandlerRepository{supervisorErr: tc.supervisor}, accessadmin.Options{})
			req := httptest.NewRequest(http.MethodPut, "/api/settings/record-trash/activation", strings.NewReader(tc.body))
			req = req.WithContext(sessionctx.WithUserID(req.Context(), "u"))
			res := httptest.NewRecorder()
			RecordTrashActivation(svc, control).ServeHTTP(res, req)
			if res.Code != tc.want || control.called != tc.called || res.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("status=%d called=%v body=%s", res.Code, control.called, res.Body.String())
			}
			if tc.called && (control.actor != "u" || control.version != 3 || control.acknowledged || control.enabled != (tc.name == "stale boundary")) {
				t.Fatalf("incorrect activation args: %+v", control)
			}
		})
	}
}

func TestRecordTrashItemsFiltersUnauthorizedAndChangedCycles(t *testing.T) {
	actor := mustRecordsHandlerActor(t)
	record := mustRecordsHandlerRecord(t, actor)
	record.Lifecycle = records.LifecycleTrashed
	trashedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	items := []store.TrashItem{
		{RecordID: "hidden", LockVersion: 1, TrashedAt: trashedAt},
		{RecordID: "changed", LockVersion: 1, TrashedAt: trashedAt},
		{RecordID: record.RecordID, LockVersion: record.LockVersion, TrashedAt: trashedAt, LogicalBytes: 123, Overdue: true},
	}
	changed := record
	changed.RecordID = "changed"
	reader := trashItemsReader{records: map[string]records.Record{"changed": changed, record.RecordID: record}, failures: map[string]error{"hidden": recordauth.ErrDenied}}
	svc := accessadmin.New(&accessAdminHandlerRepository{}, accessadmin.Options{})
	req := httptest.NewRequest(http.MethodGet, "/api/settings/record-trash/items", nil)
	ctx := sessionctx.WithUserID(req.Context(), "u")
	ctx = sessionctx.WithActorScope(ctx, actor)
	res := httptest.NewRecorder()
	RecordTrashItems(svc, trashItemsStub{items: items}, reader).ServeHTTP(res, req.WithContext(ctx))
	var body struct {
		Items []recordTrashItemResponse `json:"items"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != 200 {
		t.Fatalf("status=%d body=%s err=%v", res.Code, res.Body.String(), err)
	}
	if len(body.Items) != 1 || body.Items[0].RecordID != record.RecordID || body.Items[0].Title != record.Current.Input.Title() || body.Items[0].LockVersion != record.LockVersion || body.Items[0].AuthorizationEpoch != record.AuthorizationEpoch || body.Items[0].LogicalBytes != 123 || !body.Items[0].Overdue {
		t.Fatalf("unexpected items: %+v", body.Items)
	}
	if strings.Contains(res.Body.String(), "hidden") || strings.Contains(res.Body.String(), "changed") {
		t.Fatalf("leaked filtered rows: %s", res.Body.String())
	}
}

func TestRecordTrashItemsRequiresSupervisorAndActorScope(t *testing.T) {
	for _, tc := range []struct {
		name       string
		user       string
		scope      bool
		supervisor error
		want       int
	}{
		{"anonymous", "", false, nil, http.StatusUnauthorized},
		{"non supervisor", "u", true, accessadmin.ErrManagementForbidden, http.StatusForbidden},
		{"missing actor scope", "u", false, nil, http.StatusServiceUnavailable},
		{"empty list", "u", true, nil, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := accessadmin.New(&accessAdminHandlerRepository{supervisorErr: tc.supervisor}, accessadmin.Options{})
			req := httptest.NewRequest(http.MethodGet, "/api/settings/record-trash/items", nil)
			ctx := req.Context()
			if tc.user != "" {
				ctx = sessionctx.WithUserID(ctx, tc.user)
			}
			if tc.scope {
				ctx = sessionctx.WithActorScope(ctx, recordauth.ActorScope{})
			}
			res := httptest.NewRecorder()
			RecordTrashItems(svc, trashItemsStub{}, trashItemsReader{}).ServeHTTP(res, req.WithContext(ctx))
			if res.Code != tc.want || (tc.want == http.StatusOK && strings.TrimSpace(res.Body.String()) != `{"items":[]}`) {
				t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
			}
		})
	}
}

func TestRecordTrashItemsDoesNotHideReadFailure(t *testing.T) {
	svc := accessadmin.New(&accessAdminHandlerRepository{}, accessadmin.Options{})
	req := httptest.NewRequest(http.MethodGet, "/api/settings/record-trash/items", nil)
	ctx := sessionctx.WithUserID(req.Context(), "u")
	ctx = sessionctx.WithActorScope(ctx, recordauth.ActorScope{})
	res := httptest.NewRecorder()
	RecordTrashItems(svc, trashItemsStub{items: []store.TrashItem{{RecordID: "x"}}}, trashItemsReader{failures: map[string]error{"x": errors.New("read failed")}}).ServeHTTP(res, req.WithContext(ctx))
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
}
