package handlers

import (
	"errors"
	"net/http"
	"strings"

	"houfeng/internal/center/agentupgrade"
	"houfeng/internal/center/http/sessionctx"
)

// AgentUpgrades is protected by the router's authenticated admin middleware.
func AgentUpgrades(service *agentupgrade.Service, operatorIDs string) http.Handler {
	allowed := make(map[string]struct{})
	for _, id := range strings.Split(operatorIDs, ",") {
		if id = strings.TrimSpace(id); id != "" {
			allowed[id] = struct{}{}
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := sessionctx.UserIDFromContext(r.Context())
		if !ok || actor == "" {
			writeCodedError(w, http.StatusUnauthorized, "authentication required", "unauthenticated")
			return
		}
		if service.PublicKey() == "" {
			writeCodedError(w, http.StatusServiceUnavailable, "agent upgrade unavailable", "upgrade_unavailable")
			return
		}
		if _, ok = allowed[actor]; !ok {
			writeCodedError(w, http.StatusForbidden, "upgrade operator permission required", "upgrade_forbidden")
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/api/agent-upgrades/")
		parts := strings.Split(path, "/")
		var result any
		var err error
		status := http.StatusOK
		switch {
		case path == "center-key" && r.Method == http.MethodGet:
			key := service.PublicKey()
			if key == "" {
				err = agentupgrade.ErrUnavailable
			} else {
				result = map[string]string{"center_public_key": key}
			}
		case path == "releases" && r.Method == http.MethodGet:
			result, err = service.Releases(r.Context(), r.URL.Query().Get("version"))
		case path == "preview" && r.Method == http.MethodPost:
			var input agentupgrade.Selection
			if decodeJSON(r, &input) != nil {
				writeCodedError(w, http.StatusBadRequest, "invalid request", "invalid_request")
				return
			}
			result, err = service.Preview(r.Context(), input)
		case path == "batches" && r.Method == http.MethodPost:
			var input agentupgrade.CreateInput
			if decodeJSON(r, &input) != nil {
				writeCodedError(w, http.StatusBadRequest, "invalid request", "invalid_request")
				return
			}
			result, err = service.Create(r.Context(), input, r.Header.Get("Idempotency-Key"), actor)
			status = http.StatusCreated
		case path == "batches" && r.Method == http.MethodGet:
			var batches []agentupgrade.Batch
			batches, err = service.List(r.Context(), r.URL.Query().Get("instance_id"))
			result = map[string]any{"batches": batches}
		case len(parts) == 2 && parts[0] == "batches" && parts[1] != "" && r.Method == http.MethodGet:
			result, err = service.Get(r.Context(), parts[1])
		case len(parts) == 3 && parts[0] == "batches" && parts[1] != "" && parts[2] == "actions" && r.Method == http.MethodPost:
			var input agentupgrade.Action
			if decodeJSON(r, &input) != nil {
				writeCodedError(w, http.StatusBadRequest, "invalid request", "invalid_request")
				return
			}
			result, err = service.Act(r.Context(), parts[1], input, r.Header.Get("Idempotency-Key"), actor)
		case len(parts) == 2 && parts[0] == "hosts" && parts[1] != "" && r.Method == http.MethodPut:
			var input struct {
				PublicKey string `json:"public_key"`
			}
			if decodeJSON(r, &input) != nil {
				writeCodedError(w, http.StatusBadRequest, "invalid request", "invalid_request")
				return
			}
			var key string
			key, err = service.RegisterHost(r.Context(), parts[1], input.PublicKey, actor)
			result = map[string]string{"center_public_key": key}
		default:
			writeCodedError(w, http.StatusNotFound, "upgrade endpoint not found", "upgrade_not_found")
			return
		}
		if err != nil {
			switch {
			case errors.Is(err, agentupgrade.ErrUnavailable):
				writeCodedError(w, http.StatusServiceUnavailable, "agent upgrade unavailable", "upgrade_unavailable")
			case errors.Is(err, agentupgrade.ErrReleaseLookup):
				writeCodedError(w, http.StatusBadGateway, "release lookup failed", "release_lookup_failed")
			case errors.Is(err, agentupgrade.ErrInvalid):
				writeCodedError(w, http.StatusBadRequest, "invalid request", "invalid_request")
			case errors.Is(err, agentupgrade.ErrConflict):
				writeCodedError(w, http.StatusConflict, "agent upgrade conflict", "upgrade_conflict")
			case errors.Is(err, agentupgrade.ErrNotFound):
				writeCodedError(w, http.StatusNotFound, "agent upgrade not found", "upgrade_not_found")
			default:
				writeCodedError(w, http.StatusServiceUnavailable, "agent upgrade unavailable", "upgrade_unavailable")
			}
			return
		}
		writeJSON(w, status, result)
	})
}
