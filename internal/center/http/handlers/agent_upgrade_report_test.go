package handlers

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"houfeng/internal/contracts/agentupgrade"
)

func TestUpgradeReportHeaderDoesNotTreatMalformedInputAsControl(t *testing.T) {
	report := agentupgrade.SignedHostReport{
		Body:      agentupgrade.HostReport{Challenge: agentupgrade.LiveChallenge("session", "producer", 9), State: "idle"},
		Signature: "signature-validated-after-authentication",
	}
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	valid := encode(body)
	if got := upgradeReportFromHeader([]string{valid}); got == nil || *got != report {
		t.Fatalf("failed to parse a structurally valid report: %v", got)
	}
	for _, headers := range [][]string{
		nil,
		{valid, valid},
		{"!!!"},
		{strings.Repeat("a", agentupgrade.MaxReportHeader+1)},
		{encode(append(body, []byte(` {}`)...))},
		{encode([]byte(`{"body":{"unknown":1},"signature":"signature"}`))},
	} {
		if got := upgradeReportFromHeader(headers); got != nil {
			t.Fatalf("malformed report admitted: %v", got)
		}
	}
}
