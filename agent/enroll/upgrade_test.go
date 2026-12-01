package enroll_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"houfeng/agent/enroll"
	"houfeng/internal/contracts/agentapi"
	au "houfeng/internal/contracts/agentupgrade"
)

func TestUpgradeReportUsesLiveHeaderOnly(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if _, ok := body["upgrade_report"]; ok {
			t.Error("report leaked into durable sync payload")
		}
		header := r.Header.Get(au.ReportHeader)
		if calls == 1 {
			payload, err := base64.RawURLEncoding.DecodeString(header)
			if err != nil {
				t.Error(err)
			}
			var report au.SignedHostReport
			if err := json.Unmarshal(payload, &report); err != nil || report.Body.Challenge != "challenge" {
				t.Errorf("wrong signed report: %s %v", payload, err)
			}
		} else if header != "" {
			t.Error("unexpected upgrade report")
		}
		_ = json.NewEncoder(w).Encode(agentapi.SyncResponse{Upgrade: &au.SyncDirective{Offer: &au.Offer{AttemptID: "attempt"}}})
	}))
	defer server.Close()
	client := enroll.NewClient(server.URL)
	request := agentapi.SyncRequest{SyncToken: "s.secret", LiveSignal: &agentapi.LiveSignal{Sequence: 1}, UpgradeReport: &au.SignedHostReport{Body: au.HostReport{Challenge: "challenge"}}}
	response, err := client.Sync(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if response.Upgrade == nil || response.Upgrade.Offer == nil || response.Upgrade.Offer.AttemptID != "attempt" {
		t.Fatal("upgrade directive lost")
	}
	request.LiveSignal = nil
	if _, err := client.Sync(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	request.LiveSignal = &agentapi.LiveSignal{Sequence: 2}
	request.UpgradeReport.Body.Reason = strings.Repeat("x", au.MaxReportHeader)
	if _, err := client.Sync(context.Background(), request); err != nil {
		t.Fatal(err)
	}
}
