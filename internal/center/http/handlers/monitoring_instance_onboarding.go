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
	"houfeng/internal/center/monitoringinstances"
)

func MonitoringInstanceOnboarding(repo monitoringinstances.OnboardingRepository) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		monitoringInstanceID, ok := monitoringInstanceIDFromActionPath(r.URL.Path, "/onboarding")
		if !ok {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}

		state, err := repo.GetMonitoringInstanceOnboarding(r.Context(), monitoringInstanceID)
		if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}

		writeJSON(w, http.StatusOK, state)
	})
}

func MonitoringInstanceEnrollmentToken(repo monitoringinstances.OnboardingRepository) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		monitoringInstanceID, ok := monitoringInstanceIDFromActionPath(r.URL.Path, "/enrollment-token")
		if !ok {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}

		issue, err := repo.IssueMonitoringInstanceEnrollmentToken(r.Context(), monitoringInstanceID)
		if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}
		if errors.Is(err, monitoringinstances.ErrArchivedMonitoringInstance) {
			writeError(w, http.StatusConflict, "archived monitoring instance")
			return
		}
		if errors.Is(err, monitoringinstances.ErrRetiredMonitoringInstance) {
			writeCodedError(w, http.StatusConflict, "retired monitoring instance", "monitoring_instance_retired")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}

		writeJSON(w, http.StatusOK, issue)
	})
}

type InstallCommandOptions struct {
	PublicBaseURL  string
	AgentVersion   string
	ReleaseRepo    string
	UpgradeService interface {
		EnrollmentGrant(context.Context, string, string, time.Time, string) (string, time.Time, error)
		SourcePolicy(context.Context, string) (agentupgrade.PolicyView, error)
	}
}

const defaultAgentReleaseRepo = "xiangnan0811/houfeng"

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func MonitoringInstanceInstallCommand(repo monitoringinstances.OnboardingRepository, opts InstallCommandOptions) http.Handler {
	publicBaseURL := strings.TrimRight(strings.TrimSpace(opts.PublicBaseURL), "/")
	agentVersion := strings.TrimSpace(opts.AgentVersion)
	releaseRepo := strings.TrimSpace(opts.ReleaseRepo)
	if releaseRepo == "" {
		releaseRepo = defaultAgentReleaseRepo
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if publicBaseURL == "" {
			writeCodedError(w, http.StatusConflict, "public base URL is not configured", "install_command_unconfigured")
			return
		}
		if agentVersion == "" || agentVersion == "dev" {
			writeCodedError(w, http.StatusConflict, "agent release version is not configured", "install_command_unconfigured")
			return
		}

		monitoringInstanceID, ok := monitoringInstanceIDFromActionPath(r.URL.Path, "/install-command")
		if !ok {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}
		var view agentupgrade.PolicyView
		if opts.UpgradeService != nil {
			var err error
			view, err = opts.UpgradeService.SourcePolicy(r.Context(), monitoringInstanceID)
			if errors.Is(err, agentupgrade.ErrNotFound) {
				writeError(w, http.StatusNotFound, "monitoring instance not found")
				return
			}
			if err != nil {
				writeCodedError(w, http.StatusServiceUnavailable, "release source unavailable", "upgrade_unavailable")
				return
			}
			if view.Effective.Mode == "center" && !strings.HasPrefix(publicBaseURL, "https://") {
				writeCodedError(w, http.StatusConflict, "HTTPS is required", "upgrade_setup_https_required")
				return
			}
		}

		issue, err := repo.IssueMonitoringInstanceEnrollmentToken(r.Context(), monitoringInstanceID)
		if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}
		if errors.Is(err, monitoringinstances.ErrArchivedMonitoringInstance) {
			writeCodedError(w, http.StatusConflict, "archived monitoring instance", "monitoring_instance_archived")
			return
		}
		if errors.Is(err, monitoringinstances.ErrRetiredMonitoringInstance) {
			writeCodedError(w, http.StatusConflict, "retired monitoring instance", "monitoring_instance_retired")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}
		setupFlag, stdin := "", issue.Token
		if strings.HasPrefix(publicBaseURL, "https://") && opts.UpgradeService != nil {
			actor, ok := sessionctx.UserIDFromContext(r.Context())
			if !ok || actor == "" {
				writeCodedError(w, http.StatusUnauthorized, "authentication required", "unauthenticated")
				return
			}
			grant, _, err := opts.UpgradeService.EnrollmentGrant(r.Context(), monitoringInstanceID, actor, issue.IssuedAt, issue.TokenHash)
			if err != nil {
				writeCodedError(w, http.StatusConflict, "upgrade setup unavailable", "upgrade_conflict")
				return
			}
			setupFlag, stdin = " --upgrade-setup-stdin", grant+"\n"+issue.Token
		}
		w.Header().Set("Cache-Control", "private, no-store")

		installerURL := publicBaseURL + "/api/agent/install.sh"
		insecureHTTPFlag := ""
		if strings.HasPrefix(publicBaseURL, "http://") {
			insecureHTTPFlag = " --insecure-allow-http"
		}
		// This endpoint explicitly creates an enrollment command, including for
		// a fresh instance replacing a retired instance on the same host. Host
		// credentials cannot be inferred from the new instance's session history.
		command := fmt.Sprintf(
			"tmp_installer=\"$(mktemp)\" && curl -fsSL %s -o \"$tmp_installer\" && sudo sh \"$tmp_installer\" --server-url %s --enrollment-token-stdin%s --reenroll --install-missing-deps --version %s --release-repo %s%s <<'HOUFENG_ENROLLMENT_TOKEN'\n%s\nHOUFENG_ENROLLMENT_TOKEN\nstatus=$?; rm -f \"$tmp_installer\"; test \"$status\" -eq 0",
			shellQuote(installerURL),
			shellQuote(publicBaseURL),
			setupFlag,
			shellQuote(agentVersion),
			shellQuote(releaseRepo),
			insecureHTTPFlag+releaseSourceArgs(view),
			stdin,
		)

		writeJSON(w, http.StatusOK, monitoringinstances.InstallCommandIssue{
			ReleaseSourceRevision: view.Revision,
			Command:               command,
			IssuedAt:              issue.IssuedAt,
			ExpiresAt:             issue.ExpiresAt,
			InstallerURL:          installerURL,
			PublicBaseURL:         publicBaseURL,
			AgentVersion:          agentVersion,
			ReleaseRepo:           releaseRepo,
		})
	})
}

func MonitoringInstanceBindingConfirmRebind(repo monitoringinstances.OnboardingRepository) http.Handler {
	return monitoringInstanceBindingAction(repo, "/binding/confirm-rebind", repo.ConfirmMonitoringInstanceRebind)
}

func MonitoringInstanceBindingRejectPending(repo monitoringinstances.OnboardingRepository) http.Handler {
	return monitoringInstanceBindingAction(repo, "/binding/reject-pending", repo.RejectPendingFingerprint)
}

func MonitoringInstanceBindingReset(repo monitoringinstances.OnboardingRepository) http.Handler {
	return monitoringInstanceBindingAction(repo, "/binding/reset", repo.ResetMonitoringInstanceBinding)
}

func monitoringInstanceBindingAction(repo monitoringinstances.OnboardingRepository, suffix string, action func(context.Context, string) (monitoringinstances.Record, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		monitoringInstanceID, ok := monitoringInstanceIDFromActionPath(r.URL.Path, suffix)
		if !ok {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}

		_, err := action(r.Context(), monitoringInstanceID)
		switch {
		case errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound):
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		case errors.Is(err, monitoringinstances.ErrArchivedMonitoringInstance):
			writeError(w, http.StatusConflict, "archived monitoring instance")
			return
		case errors.Is(err, monitoringinstances.ErrRetiredMonitoringInstance):
			writeError(w, http.StatusConflict, "retired monitoring instance")
			return
		case errors.Is(err, monitoringinstances.ErrInvalidBindingTransition):
			writeError(w, http.StatusConflict, "invalid binding transition")
			return
		case err != nil:
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}

		state, err := repo.GetMonitoringInstanceOnboarding(r.Context(), monitoringInstanceID)
		if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) {
			writeError(w, http.StatusNotFound, "monitoring instance not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}

		writeJSON(w, http.StatusOK, state)
	})
}

func monitoringInstanceIDFromActionPath(path, suffix string) (string, bool) {
	trimmed := strings.Trim(strings.TrimPrefix(path, "/api/monitoring-instances/"), "/")
	if trimmed == "" || !strings.HasSuffix(trimmed, suffix) {
		return "", false
	}

	monitoringInstanceID := strings.Trim(strings.TrimSuffix(trimmed, suffix), "/")
	if monitoringInstanceID == "" || strings.Contains(monitoringInstanceID, "/") {
		return "", false
	}
	return monitoringInstanceID, true
}
