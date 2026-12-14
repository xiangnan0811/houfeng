package handlers

import (
	"context"
	"errors"
	"net/http"

	"houfeng/internal/center/accessadmin"
	"houfeng/internal/center/http/sessionctx"
	"houfeng/internal/center/records"
	"houfeng/internal/center/store"
)

type RecordTrashPolicy interface {
	Read(context.Context, string) (store.RecordTrashStatus, error)
	Update(context.Context, string, int64, int64, int64) (store.RecordTrashStatus, error)
}

type RecordTrashReader interface {
	GetRecord(context.Context, records.RecordGetRequest) (records.Record, error)
}

func RecordTrashSettings(service *accessadmin.Service, policy RecordTrashPolicy, reader RecordTrashReader) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodPut {
			writeCodedError(w, http.StatusMethodNotAllowed, "method not allowed", "method_not_allowed")
			return
		}
		actorID, ok := requireAccessAdminSupervisor(w, r, service)
		if !ok {
			return
		}
		if policy == nil {
			writeCodedError(w, http.StatusServiceUnavailable, "record trash policy unavailable", "record_trash_unavailable")
			return
		}
		var status store.RecordTrashStatus
		var err error
		if r.Method == http.MethodGet {
			recordID := r.URL.Query().Get("record_id")
			if recordID != "" {
				actor, present := sessionctx.ActorScopeFromContext(r.Context())
				if !present || reader == nil {
					recordID = ""
				} else if _, readErr := reader.GetRecord(r.Context(), records.RecordGetRequest{Actor: actor, RecordID: recordID}); readErr != nil {
					recordID = ""
				}
			}
			status, err = policy.Read(r.Context(), recordID)
		} else {
			var input struct {
				Version       *int64 `json:"version"`
				RetentionDays *int64 `json:"retention_days"`
				CapacityBytes *int64 `json:"capacity_bytes"`
			}
			if decodeJSON(r, &input) != nil || input.Version == nil || input.RetentionDays == nil || input.CapacityBytes == nil || *input.Version < 1 || *input.RetentionDays < 1 || *input.RetentionDays > 36500 || *input.CapacityBytes < 1_000_000 || *input.CapacityBytes > 1_000_000_000_000_000 || *input.CapacityBytes%1_000_000 != 0 {
				writeCodedError(w, http.StatusBadRequest, "invalid record trash policy", "invalid_record_trash_policy")
				return
			}
			status, err = policy.Update(r.Context(), actorID, *input.Version, *input.RetentionDays, *input.CapacityBytes)
		}
		switch {
		case errors.Is(err, store.ErrRecordTrashConflict):
			writeCodedError(w, http.StatusConflict, "record trash policy changed", "record_trash_conflict")
		case errors.Is(err, store.ErrRecordTrashUnavailable):
			writeCodedError(w, http.StatusServiceUnavailable, "record trash policy unavailable", "record_trash_unavailable")
		case err != nil:
			writeCodedError(w, http.StatusInternalServerError, "record trash policy failed", "record_trash_failed")
		default:
			writeJSON(w, http.StatusOK, status)
		}
	})
}
