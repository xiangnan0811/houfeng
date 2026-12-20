package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"houfeng/internal/center/agentupgrade"
	"houfeng/internal/center/http/sessionctx"
	au "houfeng/internal/contracts/agentupgrade"
)

// AgentUpgrades is protected by the router's authenticated admin middleware.
func AgentUpgrades(service *agentupgrade.Service, publicBaseURL, version, repo string) http.Handler {
	publicBaseURL = strings.TrimRight(strings.TrimSpace(publicBaseURL), "/")
	if repo == "" {
		repo = defaultAgentReleaseRepo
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
		// Leave time to unwind a transaction and respond before the server's
		// 30-second write deadline, even when discovery precedes a cold fill.
		ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		path := strings.TrimPrefix(r.URL.Path, "/api/agent-upgrades/")
		parts := strings.Split(path, "/")
		var result any
		var err error
		status := http.StatusOK
		switch {
		case path == "release-source" || len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "release-source":
			instance := ""
			if len(parts) == 3 {
				instance = parts[1]
			}
			switch r.Method {
			case http.MethodGet:
				result, err = service.SourcePolicy(r.Context(), instance)
			case http.MethodPut:
				result, err = updateReleaseSource(w, r, service, instance, actor, publicBaseURL)
			default:
				w.Header().Set("Allow", "GET, PUT")
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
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
		case len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "setup-command" && r.Method == http.MethodPost:
			if !strings.HasPrefix(publicBaseURL, "https://") {
				writeCodedError(w, http.StatusConflict, "HTTPS is required", "upgrade_setup_https_required")
				return
			}
			if !au.ValidVersion(version) {
				err = agentupgrade.ErrConflict
				break
			}
			var view agentupgrade.PolicyView
			view, err = service.SourcePolicy(r.Context(), parts[1])
			if err != nil {
				break
			}
			var grant, current string
			var binding au.LocalAuthority
			var expiresAt time.Time
			grant, expiresAt, current, binding, err = service.RetrofitGrant(r.Context(), parts[1], actor)
			if err != nil {
				break
			}
			result = map[string]any{
				"command":                 retrofitSetupCommand(publicBaseURL, repo, binding, current, version, grant, view),
				"expires_at":              expiresAt,
				"release_source_revision": view.Revision,
			}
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
			case errors.Is(err, errReleaseHTTPS):
				writeCodedError(w, http.StatusBadRequest, "HTTPS is required", "upgrade_setup_https_required")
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

func retrofitSetupCommand(publicBaseURL, repo string, binding au.LocalAuthority, current, version, grant string, view agentupgrade.PolicyView) string {
	flags := "--version " + shellQuote(current) + " --upgrade-updater-version " + shellQuote(version)
	if au.CompareVersions(current, "v1.30.0") < 0 {
		flags = "--version " + shellQuote(version) + " --upgrade-from-version " + shellQuote(current)
	}
	return fmt.Sprintf("tmp_installer=\"$(mktemp)\" && curl -fsSL %s -o \"$tmp_installer\" && sudo sh \"$tmp_installer\" --install-missing-deps --enable-online-upgrades-existing --upgrade-setup-stdin --upgrade-expected-instance %s --upgrade-expected-session %s --upgrade-expected-producer %s --release-repo %s %s <<'HOUFENG_UPGRADE_SETUP'\n%s\nHOUFENG_UPGRADE_SETUP\nstatus=$?; rm -f \"$tmp_installer\"; test \"$status\" -eq 0", shellQuote(publicBaseURL+"/api/agent/install.sh"), shellQuote(binding.InstanceID), shellQuote(binding.SessionID), shellQuote(binding.ProducerID), shellQuote(repo), flags+releaseSourceArgs(view), grant)
}
