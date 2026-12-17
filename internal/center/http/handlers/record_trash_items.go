package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"houfeng/internal/center/accessadmin"
	"houfeng/internal/center/http/sessionctx"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/records"
	"houfeng/internal/center/store"
)

type RecordTrashActivationControl interface {
	SetTrashEnabled(context.Context, string, int64, bool, bool) (store.RecordTrashStatus, error)
}

type RecordTrashItemsPolicy interface {
	TrashItems(context.Context, string) ([]store.TrashItem, error)
}

func RecordTrashActivation(service *accessadmin.Service, control RecordTrashActivationControl) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if r.Method != http.MethodPut {
			writeCodedError(w, http.StatusMethodNotAllowed, "method not allowed", "method_not_allowed")
			return
		}
		actorID, ok := requireAccessAdminSupervisor(w, r, service)
		if !ok {
			return
		}
		if control == nil {
			writeCodedError(w, http.StatusServiceUnavailable, "record trash policy unavailable", "record_trash_unavailable")
			return
		}
		var input struct {
			Version      *int64 `json:"version"`
			Enabled      *bool  `json:"enabled"`
			Acknowledged *bool  `json:"acknowledged"`
		}
		if decodeJSON(r, &input) != nil || input.Version == nil || *input.Version < 1 || input.Enabled == nil || input.Acknowledged == nil {
			writeCodedError(w, http.StatusBadRequest, "invalid record trash activation", "invalid_record_trash_policy")
			return
		}
		status, err := control.SetTrashEnabled(r.Context(), actorID, *input.Version, *input.Enabled, *input.Acknowledged)
		writeRecordTrashResult(w, status, err)
	})
}

type recordTrashItemResponse struct {
	RecordID           string     `json:"record_id"`
	Title              string     `json:"title"`
	CurrentRevisionID  string     `json:"current_revision_id"`
	LockVersion        uint64     `json:"lock_version"`
	AuthorizationEpoch uint64     `json:"authorization_epoch"`
	TrashedAt          time.Time  `json:"trashed_at"`
	LogicalBytes       int64      `json:"logical_bytes"`
	Protected          bool       `json:"protected"`
	Overdue            bool       `json:"overdue"`
	GraceUntil         *time.Time `json:"grace_until"`
	EarliestCleanupAt  *time.Time `json:"earliest_cleanup_at"`
	Suggested          bool       `json:"suggested"`
}

func RecordTrashItems(service *accessadmin.Service, policy RecordTrashItemsPolicy, reader RecordTrashReader) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if r.Method != http.MethodGet {
			writeCodedError(w, http.StatusMethodNotAllowed, "method not allowed", "method_not_allowed")
			return
		}
		actorID, ok := requireAccessAdminSupervisor(w, r, service)
		if !ok {
			return
		}
		actor, present := sessionctx.ActorScopeFromContext(r.Context())
		if policy == nil || reader == nil || !present {
			writeCodedError(w, http.StatusServiceUnavailable, "record trash policy unavailable", "record_trash_unavailable")
			return
		}
		items, err := policy.TrashItems(r.Context(), actorID)
		if err != nil {
			writeRecordTrashResult(w, store.RecordTrashStatus{}, err)
			return
		}
		result := make([]recordTrashItemResponse, 0, len(items))
		for _, item := range items {
			record, err := reader.GetRecord(r.Context(), records.RecordGetRequest{Actor: actor, RecordID: item.RecordID})
			if err != nil {
				if errors.Is(err, recordauth.ErrDenied) || errors.Is(err, records.ErrRecordNotFound) || errors.Is(err, records.ErrRecordRevisionConflict) || errors.Is(err, records.ErrRecordDeletionReserved) {
					continue
				}
				writeCodedError(w, http.StatusServiceUnavailable, "record trash policy unavailable", "record_trash_unavailable")
				return
			}
			if record.RecordID != item.RecordID || record.Lifecycle != records.LifecycleTrashed || record.LockVersion != item.LockVersion {
				continue
			}
			result = append(result, recordTrashItemResponse{
				RecordID: record.RecordID, Title: record.Current.Input.Title(), CurrentRevisionID: record.CurrentRevisionID,
				LockVersion: record.LockVersion, AuthorizationEpoch: record.AuthorizationEpoch,
				TrashedAt: item.TrashedAt, LogicalBytes: item.LogicalBytes, Protected: item.Protected,
				Overdue: item.Overdue, GraceUntil: item.GraceUntil, EarliestCleanupAt: item.EarliestCleanupAt, Suggested: item.Suggested,
			})
		}
		writeJSON(w, http.StatusOK, struct {
			Items []recordTrashItemResponse `json:"items"`
		}{Items: result})
	})
}

func writeRecordTrashResult(w http.ResponseWriter, status store.RecordTrashStatus, err error) {
	switch {
	case errors.Is(err, store.ErrRecordTrashConflict):
		writeCodedError(w, http.StatusConflict, "record trash policy changed", "record_trash_conflict")
	case errors.Is(err, store.ErrRecordTrashUnavailable), errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable):
		writeCodedError(w, http.StatusServiceUnavailable, "record trash policy unavailable", "record_trash_unavailable")
	case err != nil:
		writeCodedError(w, http.StatusInternalServerError, "record trash policy failed", "record_trash_failed")
	default:
		writeJSON(w, http.StatusOK, status)
	}
}
