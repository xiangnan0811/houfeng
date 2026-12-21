package handlers

import (
	"errors"
	"net/http"
	"strings"

	"houfeng/internal/center/agentupgrade"
	au "houfeng/internal/contracts/agentupgrade"
)

// AgentUpgradeSetup is reachable without an administrator session; the grant
// and host signature authorize a claim, while the key is public.
func AgentUpgradeSetup(service *agentupgrade.Service, publicBaseURL string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !strings.HasPrefix(strings.TrimSpace(publicBaseURL), "https://") {
			writeCodedError(w, http.StatusConflict, "HTTPS is required", "upgrade_setup_https_required")
			return
		}
		if service.PublicKey() == "" {
			writeCodedError(w, http.StatusServiceUnavailable, "agent upgrade unavailable", "upgrade_unavailable")
			return
		}
		switch {
		case r.URL.Path == au.SourcePath && r.Method == http.MethodPost:
			var input au.SourceRequest
			if decodeJSONLimited(w, r, &input, 16384) != nil {
				writeCodedError(w, http.StatusForbidden, "invalid release source proof", "source_proof_invalid")
				return
			}
			result, err := service.AttemptSource(r.Context(), input)
			if err != nil {
				if errors.Is(err, agentupgrade.ErrGrant) || errors.Is(err, agentupgrade.ErrInvalid) || errors.Is(err, agentupgrade.ErrConflict) || errors.Is(err, agentupgrade.ErrNotFound) {
					writeCodedError(w, http.StatusForbidden, "invalid release source proof", "source_proof_invalid")
				} else {
					writeCodedError(w, http.StatusServiceUnavailable, "release source unavailable", "upgrade_unavailable")
				}
				return
			}
			writeJSON(w, http.StatusOK, result)
		case r.URL.Path == "/api/agent/upgrade-key" && r.Method == http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]string{"center_public_key": service.PublicKey()})
		case r.URL.Path == "/api/agent/upgrade-setup" && r.Method == http.MethodPost:
			var input struct {
				Grant   string              `json:"grant"`
				Proof   au.SignedHostReport `json:"proof"`
				Binding au.LocalAuthority   `json:"binding"`
			}
			r.Body = http.MaxBytesReader(w, r.Body, 16384)
			if decodeJSON(r, &input) != nil {
				writeCodedError(w, http.StatusForbidden, "invalid setup grant", "upgrade_setup_invalid")
				return
			}
			authorization := strings.Fields(r.Header.Get("Authorization"))
			if len(authorization) != 2 || !strings.EqualFold(authorization[0], "Bearer") {
				writeCodedError(w, http.StatusForbidden, "invalid setup grant", "upgrade_setup_invalid")
				return
			}
			err := service.ClaimSetup(r.Context(), input.Grant, input.Binding, authorization[1], input.Proof)
			switch {
			case err == nil:
				w.WriteHeader(http.StatusNoContent)
			case errors.Is(err, agentupgrade.ErrGrant):
				writeCodedError(w, http.StatusForbidden, "invalid setup grant", "upgrade_setup_invalid")
			case errors.Is(err, agentupgrade.ErrConflict):
				writeCodedError(w, http.StatusConflict, "upgrade setup not ready", "upgrade_conflict")
			default:
				writeCodedError(w, http.StatusServiceUnavailable, "agent upgrade unavailable", "upgrade_unavailable")
			}
		default:
			writeCodedError(w, http.StatusNotFound, "upgrade endpoint not found", "upgrade_not_found")
		}
	})
}
