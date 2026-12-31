package settings

import (
	"errors"
	"math"
	"testing"
)

func TestIncidentTriggersValidateEffectiveThresholds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*IncidentTriggers)
	}{
		{"disabled swap keeps a valid threshold", func(p *IncidentTriggers) { p.Resource.SwapEnabled = false; p.Resource.SwapWarningPct = 0 }},
		{"steal order", func(p *IncidentTriggers) { p.Resource.StealWarningPct = p.Resource.StealAlertPct }},
		{"iowait range", func(p *IncidentTriggers) { p.Resource.IOWaitNoticeFloorPct = 101 }},
		{"memory MiB", func(p *IncidentTriggers) { p.Resource.MemCriticalAvailableMiB = -1 }},
		{"host metric count", func(p *IncidentTriggers) { p.HostTrend.AlertMetricCount = 4 }},
		{"host delta", func(p *IncidentTriggers) { p.HostTrend.IOWaitDeltaPct = math.NaN() }},
		{"host floor", func(p *IncidentTriggers) { p.HostTrend.Load5Floor = math.Inf(1) }},
		{"host ratio", func(p *IncidentTriggers) { p.HostTrend.Ratio = 1 }},
		{"tcp order", func(p *IncidentTriggers) { p.ProbeFailure.TCPCriticalCount = p.ProbeFailure.AlertCount }},
		{"probe order", func(p *IncidentTriggers) { p.ProbeFailure.CriticalCount = p.ProbeFailure.AlertCount }},
		{"multi item", func(p *IncidentTriggers) { p.ProbeFailure.HTTPCriticalItemCount = 0 }},
		{"expiry order", func(p *IncidentTriggers) { p.TLSExpiry.AlertDays = p.TLSExpiry.WarningDays }},
		{"expiry days", func(p *IncidentTriggers) { p.TLSExpiry.CriticalDays = 0 }},
		{"latency threshold", func(p *IncidentTriggers) { p.LatencyTrend.FloorMS = 0 }},
		{"latency ratio", func(p *IncidentTriggers) { p.LatencyTrend.Ratio = math.Inf(1) }},
		{"latency executors", func(p *IncidentTriggers) { p.LatencyTrend.AlertExecutorCount = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := Default().IncidentDefaults
			triggers := input.EffectiveTriggers()
			tc.change(&triggers)
			input.Triggers = &triggers
			if _, err := ValidateIncidentDefaults(input); !errors.Is(err, ErrInvalidSettings) {
				t.Fatalf("ValidateIncidentDefaults error = %v, want ErrInvalidSettings", err)
			}
		})
	}
}
