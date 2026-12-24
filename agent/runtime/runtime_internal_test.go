package runtime

import (
	"testing"
	"time"

	"houfeng/internal/contracts/agentapi"
)

func TestHostSampleScheduleDoesNotDrift(t *testing.T) {
	base := time.Date(2026, time.May, 18, 8, 0, 0, 0, time.UTC)
	host := &offlineHost{}
	r := &Runtime{hostSampleProvider: host, currentPlan: &agentapi.SyncPlan{HostSampleFrequencyTier: agentapi.FrequencyTier5s}, offlineSince: base}
	for i := range 21 {
		jitter := time.Duration(i%3-1) * 20 * time.Millisecond
		if got := r.collectHostSample(base.Add(time.Duration(i)*3*time.Second+jitter), "fp", "batch"); got == nil {
			t.Fatalf("high tier skipped tick %d", i)
		}
	}
	if host.calls != 21 {
		t.Fatalf("host calls = %d, want 21", host.calls)
	}

	r.currentPlan.HostSampleFrequencyTier = agentapi.FrequencyTier1m
	if sample := r.collectHostSample(base.Add(90*time.Second), "fp", "batch"); sample != nil {
		t.Fatal("slower tier sampled before one minute")
	}
	if sample := r.collectHostSample(base.Add(120*time.Second), "fp", "batch"); sample == nil {
		t.Fatal("slower tier failed to sample after one minute")
	}
}

func TestHostSampleDueSupportsHighTierAndJitter(t *testing.T) {
	t.Parallel()

	firstAt := time.Date(2026, time.May, 18, 8, 0, 0, 0, time.UTC)
	if !hostSampleDue(agentapi.FrequencyTier5s, time.Time{}, firstAt) {
		t.Fatal("first sample must be due")
	}
	if hostSampleDue(agentapi.FrequencyTier5s, firstAt, firstAt.Add(2*time.Second)) {
		t.Fatal("high-tier sample is not due after 2s")
	}
	if !hostSampleDue(agentapi.FrequencyTier5s, firstAt, firstAt.Add(3*time.Second-20*time.Millisecond)) {
		t.Fatal("small tick jitter must not skip a high-tier sample")
	}
	if hostSampleDue(agentapi.FrequencyTier1m, firstAt, firstAt.Add(3*time.Second)) {
		t.Fatal("slower tier must retain its configured cadence")
	}
}
