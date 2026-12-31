package settings

import "math"

// IncidentTriggers contains global trigger thresholds. Evidence requirements
// and the dormant label/type overrides are intentionally independent of it.
type IncidentTriggers struct {
	Resource     ResourceTriggers     `json:"resource"`
	HostTrend    HostTrendTriggers    `json:"host_trend"`
	ProbeFailure ProbeFailureTriggers `json:"probe_failure"`
	TLSExpiry    TLSExpiryTriggers    `json:"tls_expiry"`
	LatencyTrend LatencyTrendTriggers `json:"latency_trend"`
}

type ResourceTriggers struct {
	SwapEnabled             bool `json:"swap_enabled"`
	SwapWarningPct          int  `json:"swap_warning_pct"`
	StealWarningPct         int  `json:"steal_warning_pct"`
	StealAlertPct           int  `json:"steal_alert_pct"`
	IOWaitNoticeFloorPct    int  `json:"iowait_notice_floor_pct"`
	MemCriticalAvailableMiB int  `json:"mem_critical_available_mib"`
}

type HostTrendTriggers struct {
	Ratio            float64 `json:"ratio"`
	Load5Floor       float64 `json:"load5_floor"`
	Load5Delta       float64 `json:"load5_delta"`
	IOWaitFloorPct   float64 `json:"iowait_floor_pct"`
	IOWaitDeltaPct   float64 `json:"iowait_delta_pct"`
	StealFloorPct    float64 `json:"steal_floor_pct"`
	StealDeltaPct    float64 `json:"steal_delta_pct"`
	AlertMetricCount int     `json:"alert_metric_count"`
}

type ProbeFailureTriggers struct {
	WarningCount             int `json:"warning_count"`
	AlertCount               int `json:"alert_count"`
	CriticalCount            int `json:"critical_count"`
	TCPCriticalCount         int `json:"tcp_critical_count"`
	TCPCriticalExecutorCount int `json:"tcp_critical_executor_count"`
	HTTPCriticalItemCount    int `json:"http_critical_item_count"`
}

type TLSExpiryTriggers struct {
	WarningDays  int `json:"warning_days"`
	AlertDays    int `json:"alert_days"`
	CriticalDays int `json:"critical_days"`
}

type LatencyTrendTriggers struct {
	Ratio              float64 `json:"ratio"`
	DeltaMS            int     `json:"delta_ms"`
	FloorMS            int     `json:"floor_ms"`
	AlertItemCount     int     `json:"alert_item_count"`
	AlertExecutorCount int     `json:"alert_executor_count"`
}

func DefaultIncidentTriggers() IncidentTriggers {
	return IncidentTriggers{
		Resource: ResourceTriggers{
			SwapEnabled: true, SwapWarningPct: 10, StealWarningPct: 5, StealAlertPct: 10,
			IOWaitNoticeFloorPct: 10, MemCriticalAvailableMiB: 512,
		},
		HostTrend: HostTrendTriggers{
			Ratio: 1.8, Load5Floor: 1.6, Load5Delta: 0.6, IOWaitFloorPct: 8, IOWaitDeltaPct: 4,
			StealFloorPct: 3, StealDeltaPct: 2, AlertMetricCount: 2,
		},
		ProbeFailure: ProbeFailureTriggers{
			WarningCount: 2, AlertCount: 3, CriticalCount: 5, TCPCriticalCount: 6,
			TCPCriticalExecutorCount: 2, HTTPCriticalItemCount: 2,
		},
		TLSExpiry:    TLSExpiryTriggers{WarningDays: 30, AlertDays: 14, CriticalDays: 3},
		LatencyTrend: LatencyTrendTriggers{Ratio: 1.8, DeltaMS: 100, FloorMS: 250, AlertItemCount: 2, AlertExecutorCount: 2},
	}
}

func (d IncidentDefaults) EffectiveTriggers() IncidentTriggers {
	if d.Triggers == nil {
		return DefaultIncidentTriggers()
	}
	return *d.Triggers
}

func (t IncidentTriggers) validate() error {
	// Use the same integer range on every Center architecture. This also
	// keeps the conversion from MiB to int64 bytes within range.
	positive := func(n int) bool { return n > 0 && n <= math.MaxInt32 }
	percent := func(n int) bool { return n > 0 && n <= 100 }
	r := t.Resource
	if !percent(r.SwapWarningPct) || !percent(r.IOWaitNoticeFloorPct) || !percent(r.StealWarningPct) || !percent(r.StealAlertPct) {
		return invalidSettings("resource trigger percentages must be between 1 and 100")
	}
	if r.StealWarningPct >= r.StealAlertPct {
		return invalidSettings("steal thresholds must satisfy warning < alert")
	}
	if !positive(r.MemCriticalAvailableMiB) {
		return invalidSettings("critical available memory must be between 1 and 2147483647 MiB")
	}
	h := t.HostTrend
	for _, pct := range [...]float64{h.IOWaitFloorPct, h.IOWaitDeltaPct, h.StealFloorPct, h.StealDeltaPct} {
		if !(pct > 0 && pct <= 100) {
			return invalidSettings("host trend percentages must be positive and at most 100")
		}
	}
	if !(h.Load5Floor > 0 && h.Load5Floor <= math.MaxFloat64 && h.Load5Delta > 0 && h.Load5Delta <= math.MaxFloat64) {
		return invalidSettings("host trend load thresholds must be finite and positive")
	}
	if h.AlertMetricCount < 1 || h.AlertMetricCount > 3 {
		return invalidSettings("host trend alert metric count must be between 1 and 3")
	}
	p := t.ProbeFailure
	if !(0 < p.WarningCount && p.WarningCount < p.AlertCount && p.AlertCount < p.CriticalCount && p.AlertCount < p.TCPCriticalCount) ||
		!positive(p.CriticalCount) || !positive(p.TCPCriticalCount) || !positive(p.TCPCriticalExecutorCount) || !positive(p.HTTPCriticalItemCount) {
		return invalidSettings("probe failure counts must be positive 32-bit integers with warning < alert < each critical threshold")
	}
	e := t.TLSExpiry
	if !positive(e.WarningDays) || !(e.WarningDays > e.AlertDays && e.AlertDays > e.CriticalDays && e.CriticalDays > 0) {
		return invalidSettings("TLS expiry days must be positive 32-bit integers with warning > alert > critical")
	}
	l := t.LatencyTrend
	if !(h.Ratio > 1 && h.Ratio <= math.MaxFloat64 && l.Ratio > 1 && l.Ratio <= math.MaxFloat64) {
		return invalidSettings("trend ratios must be finite and greater than 1")
	}
	if !positive(l.DeltaMS) || !positive(l.FloorMS) || !positive(l.AlertItemCount) || !positive(l.AlertExecutorCount) {
		return invalidSettings("latency thresholds and counts must be positive 32-bit integers")
	}
	return nil
}
