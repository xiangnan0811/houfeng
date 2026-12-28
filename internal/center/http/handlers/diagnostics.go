package handlers

import (
	"net/http"

	"houfeng/internal/center/accessadmin"
)

// CenterDiagnostics rechecks management access before reading any process data.
func CenterDiagnostics[T any](service *accessadmin.Service, snapshot func() T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if r.Method != http.MethodGet {
			writeCodedError(w, http.StatusMethodNotAllowed, "method not allowed", "method_not_allowed")
			return
		}
		if _, ok := requireAccessAdminSupervisorWithUnavailableStatus(w, r, service, http.StatusInternalServerError); !ok {
			return
		}
		writeJSON(w, http.StatusOK, snapshot())
	})
}
