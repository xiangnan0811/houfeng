package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"houfeng/internal/center/agentupgrade"
	au "houfeng/internal/contracts/agentupgrade"
)

var errReleaseHTTPS = errors.New("Center downloads require HTTPS")

func updateReleaseSource(w http.ResponseWriter, r *http.Request, service *agentupgrade.Service, instance, actor, publicBaseURL string) (agentupgrade.PolicyView, error) {
	var input struct {
		Revision *int64          `json:"revision"`
		Policy   json.RawMessage `json:"policy"`
	}
	if decodeJSONLimited(w, r, &input, 4096) != nil || input.Revision == nil || *input.Revision < 0 || input.Policy == nil {
		return agentupgrade.PolicyView{}, agentupgrade.ErrInvalid
	}
	var policy *au.ReleaseSource
	if !bytes.Equal(input.Policy, []byte("null")) {
		var source au.ReleaseSource
		if decodeJSONValue(bytes.NewReader(input.Policy), &source) != nil || source.Mode == "" {
			return agentupgrade.PolicyView{}, agentupgrade.ErrInvalid
		}
		normalized, err := source.Normalize()
		if err != nil {
			return agentupgrade.PolicyView{}, agentupgrade.ErrInvalid
		}
		if normalized.Mode == "center" && !strings.HasPrefix(publicBaseURL, "https://") {
			return agentupgrade.PolicyView{}, errReleaseHTTPS
		}
		policy = &normalized
	} else if instance == "" {
		return agentupgrade.PolicyView{}, agentupgrade.ErrInvalid
	}
	return service.SaveSourcePolicy(r.Context(), instance, actor, *input.Revision, policy)
}

func releaseSourceArgs(view agentupgrade.PolicyView) string {
	// No operator decision yet. Preserve the existing host's local selection.
	if view.Revision == 0 {
		return ""
	}
	args := " --release-source " + shellQuote(view.Effective.Mode)
	if view.Effective.Mode == "proxy" {
		args += " --release-proxy " + shellQuote(view.Effective.Proxy)
	}
	return args
}
