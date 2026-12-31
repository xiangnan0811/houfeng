package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"houfeng/internal/center/http/handlers"
	centersettings "houfeng/internal/center/settings"
)

func settingsBodyWithTriggerPatch(t *testing.T, patch string) string {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(fullSettingsBody(t, nil)), &body); err != nil {
		t.Fatal(err)
	}
	var incident map[string]json.RawMessage
	if err := json.Unmarshal(body["incident_defaults"], &incident); err != nil {
		t.Fatal(err)
	}
	incident["triggers"] = json.RawMessage(patch)
	var err error
	body["incident_defaults"], err = json.Marshal(incident)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestSettingsTriggerPatchPreservesLatestValuesAndResets(t *testing.T) {
	repo := &fakeSettingsRepository{getSettingsResult: centersettings.FreshInstallDefaults()}
	handler := handlers.Settings(repo, nil, centersettings.DeploymentDefaults{})

	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	response := decodeSettingsResponse(t, get)
	if get.Code != http.StatusOK || response.IncidentDefaults.Triggers == nil || *response.IncidentDefaults.Triggers != centersettings.DefaultIncidentTriggers() {
		t.Fatalf("GET defaults: status=%d triggers=%#v", get.Code, response.IncidentDefaults.Triggers)
	}

	custom := centersettings.DefaultIncidentTriggers()
	custom.HostTrend.Ratio = 2.5
	repo.getSettingsResult.IncidentDefaults.Triggers = &custom
	put := serveSettingsPut(handler, settingsBodyWithTriggerPatch(t, `{"resource":{"swap_enabled":false,"swap_warning_pct":12}}`))
	if put.Code != http.StatusOK {
		t.Fatalf("partial patch status=%d body=%s", put.Code, put.Body.String())
	}
	want := custom
	want.Resource.SwapEnabled = false
	want.Resource.SwapWarningPct = 12
	if got := repo.getSettingsResult.IncidentDefaults.EffectiveTriggers(); got != want {
		t.Fatalf("partial patch = %#v, want %#v", got, want)
	}
	if got := decodeSettingsResponse(t, put).IncidentDefaults.Triggers; got == nil || *got != want {
		t.Fatalf("PUT response triggers = %#v, want %#v", got, want)
	}

	put = serveSettingsPut(handler, fullSettingsBody(t, nil))
	if put.Code != http.StatusOK || repo.getSettingsResult.IncidentDefaults.EffectiveTriggers() != want {
		t.Fatalf("legacy update changed triggers: status=%d body=%s", put.Code, put.Body.String())
	}

	defaults, err := json.Marshal(centersettings.DefaultIncidentTriggers())
	if err != nil {
		t.Fatal(err)
	}
	put = serveSettingsPut(handler, settingsBodyWithTriggerPatch(t, string(defaults)))
	if put.Code != http.StatusOK || repo.getSettingsResult.IncidentDefaults.Triggers != nil {
		t.Fatalf("reset: status=%d triggers=%#v body=%s", put.Code, repo.getSettingsResult.IncidentDefaults.Triggers, put.Body.String())
	}
	if got := decodeSettingsResponse(t, put).IncidentDefaults.Triggers; got == nil || *got != centersettings.DefaultIncidentTriggers() {
		t.Fatalf("reset response = %#v", got)
	}
}

func TestSettingsTriggerPatchRejectsInvalidValuesAtomically(t *testing.T) {
	cases := []struct{ name, patch string }{
		{"null block", `null`},
		{"null group", `{"resource":null}`},
		{"null leaf", `{"resource":{"swap_enabled":null}}`},
		{"null in repeated group", `{"resource":{"swap_enabled":null},"resource":{}}`},
		{"unknown group", `{"other":{}}`},
		{"unknown leaf", `{"resource":{"unknown":1}}`},
		{"wrong group type", `{"resource":[]}`},
		{"wrong leaf type", `{"resource":{"swap_enabled":1}}`},
		{"zero percentage", `{"resource":{"swap_warning_pct":0}}`},
		{"percentage too large", `{"resource":{"swap_warning_pct":101}}`},
		{"ratio boundary", `{"host_trend":{"ratio":1}}`},
		{"integer overflow", `{"latency_trend":{"delta_ms":2147483648}}`},
		{"invalid ordering", `{"probe_failure":{"warning_count":5}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initial := centersettings.FreshInstallDefaults()
			custom := centersettings.DefaultIncidentTriggers()
			custom.Resource.SwapEnabled = false
			initial.IncidentDefaults.Triggers = &custom
			repo := &fakeSettingsRepository{getSettingsResult: initial}
			handler := handlers.Settings(repo, nil, centersettings.DeploymentDefaults{})
			put := serveSettingsPut(handler, settingsBodyWithTriggerPatch(t, tc.patch))
			if put.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", put.Code, put.Body.String())
			}
			if got := repo.getSettingsResult.IncidentDefaults.EffectiveTriggers(); got != custom {
				t.Fatalf("invalid patch changed state: %#v", got)
			}
		})
	}
}
