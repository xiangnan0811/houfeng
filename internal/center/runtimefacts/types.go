package runtimefacts

import (
	"context"
	"time"

	"houfeng/internal/center/telemetry"
	"houfeng/internal/contracts/agentapi"
)

type HostSample struct {
	MonitoringInstanceID string                   `json:"monitoring_instance_id"`
	ObservedAt           time.Time                `json:"observed_at"`
	ReceivedAt           time.Time                `json:"received_at"`
	AgentVersion         string                   `json:"agent_version"`
	Fingerprint          string                   `json:"fingerprint"`
	CPUUsagePct          float64                  `json:"cpu_usage_pct"`
	CPURatesValid        *bool                    `json:"cpu_rates_valid,omitempty"`
	Load1                float64                  `json:"load_1"`
	Load5                float64                  `json:"load_5"`
	Load15               float64                  `json:"load_15"`
	MemUsedPct           float64                  `json:"mem_used_pct"`
	MemAvailableBytes    int64                    `json:"mem_available_bytes"`
	MemTotalBytes        int64                    `json:"mem_total_bytes"`
	SwapUsedPct          float64                  `json:"swap_used_pct"`
	DiskUsedPct          float64                  `json:"disk_used_pct"`
	DiskTotalBytes       int64                    `json:"disk_total_bytes"`
	InodeUsedPct         float64                  `json:"inode_used_pct"`
	NetInBytesPerSec     int64                    `json:"net_in_bytes_per_sec"`
	NetOutBytesPerSec    int64                    `json:"net_out_bytes_per_sec"`
	NetworkRatesValid    *bool                    `json:"network_rates_valid,omitempty"`
	CPUIOWaitPct         float64                  `json:"cpu_iowait_pct"`
	CPUStealPct          float64                  `json:"cpu_steal_pct"`
	DiskReadBytesPerSec  int64                    `json:"disk_read_bytes_per_sec"`
	DiskWriteBytesPerSec int64                    `json:"disk_write_bytes_per_sec"`
	DiskBusyPct          float64                  `json:"disk_busy_pct"`
	DiskAwaitMS          *float64                 `json:"disk_await_ms"`
	DiskQueueDepth       *float64                 `json:"disk_queue_depth"`
	IOPSISomePct         *float64                 `json:"io_psi_some_pct"`
	IOPSIFullPct         *float64                 `json:"io_psi_full_pct"`
	UptimeSeconds        int64                    `json:"uptime_seconds"`
	MaintenanceContext   bool                     `json:"maintenance_context"`
	IsBackfilled         bool                     `json:"is_backfilled"`
	SyncBatchID          string                   `json:"sync_batch_id"`
	Containers           []agentapi.ContainerInfo `json:"containers,omitempty"`
}

type WindowRequest struct {
	Key            string
	StartedAt      time.Time
	EndedAt        time.Time
	BucketCount    int
	HostPointsOnly bool
}

type RuntimeWindowSummary struct {
	Key                string     `json:"key"`
	StartedAt          time.Time  `json:"started_at"`
	EndedAt            time.Time  `json:"ended_at"`
	BucketCount        int        `json:"bucket_count"`
	AvailableStartedAt *time.Time `json:"available_started_at"`
	AvailableEndedAt   *time.Time `json:"available_ended_at"`
	SampleCount        int        `json:"sample_count"`
}

type HostMetricPoint struct {
	ObservedAt           time.Time `json:"observed_at"`
	SampleCount          int       `json:"sample_count"`
	PrecisionSeconds     int       `json:"precision_seconds,omitempty"`
	CPUUsagePct          *float64  `json:"cpu_usage_pct"`
	MemUsedPct           *float64  `json:"mem_used_pct"`
	DiskUsedPct          *float64  `json:"disk_used_pct"`
	InodeUsedPct         *float64  `json:"inode_used_pct"`
	Load5                *float64  `json:"load_5"`
	CPUIOWaitPct         *float64  `json:"cpu_iowait_pct"`
	NetInBytesPerSec     *float64  `json:"net_in_bytes_per_sec"`
	NetOutBytesPerSec    *float64  `json:"net_out_bytes_per_sec"`
	NetworkRateScope     string    `json:"network_rate_scope,omitempty"`
	Load1                *float64  `json:"load_1"`
	Load15               *float64  `json:"load_15"`
	SwapUsedPct          *float64  `json:"swap_used_pct"`
	DiskBusyPct          *float64  `json:"disk_busy_pct"`
	DiskAwaitMS          *float64  `json:"disk_await_ms"`
	DiskQueueDepth       *float64  `json:"disk_queue_depth"`
	IOPSISomePct         *float64  `json:"io_psi_some_pct"`
	IOPSIFullPct         *float64  `json:"io_psi_full_pct"`
	DiskReadBytesPerSec  *float64  `json:"disk_read_bytes_per_sec"`
	DiskWriteBytesPerSec *float64  `json:"disk_write_bytes_per_sec"`
}

type ProbeObservation struct {
	MonitoringInstanceID string    `json:"monitoring_instance_id"`
	TargetID             string    `json:"target_id"`
	ProbeItemID          string    `json:"probe_item_id"`
	ProbeKind            string    `json:"probe_kind"`
	ObservedAt           time.Time `json:"observed_at"`
	ReceivedAt           time.Time `json:"received_at"`
	AgentVersion         string    `json:"agent_version"`
	Fingerprint          string    `json:"fingerprint"`
	ResultKind           string    `json:"result_kind"`
	LatencyMS            *int      `json:"latency_ms"`
	HTTPStatus           *int      `json:"http_status"`
	TLSExpiryDays        *int      `json:"tls_expiry_days"`
	ErrorCode            string    `json:"error_code,omitempty"`
	ErrorSummary         string    `json:"error_summary,omitempty"`
	MaintenanceContext   bool      `json:"maintenance_context"`
	IsBackfilled         bool      `json:"is_backfilled"`
	SyncBatchID          string    `json:"sync_batch_id"`
}

type HistoryWindow struct {
	Kind        string           `json:"kind"`
	BucketAt    time.Time        `json:"bucket_at"`
	SpanSeconds int              `json:"span_seconds"`
	Approximate bool             `json:"approximate,omitempty"`
	Payload     telemetry.Window `json:"payload"`
}

type MonitoringInstanceRuntimeFacts struct {
	MonitoringInstanceID string               `json:"monitoring_instance_id"`
	ReadAt               time.Time            `json:"read_at"`
	Window               RuntimeWindowSummary `json:"window"`
	LatestHostSample     *HostSample          `json:"latest_host_sample"`
	HostMetricPoints     []HostMetricPoint    `json:"host_metric_points"`
	RecentHostSamples    []HostSample         `json:"recent_host_samples"`
	HistoryWindows       []HistoryWindow      `json:"history_windows"`
	HeartbeatHistory     []HistoryWindow      `json:"heartbeat_history"`
}

type TargetRuntimeFacts struct {
	TargetID                string             `json:"target_id"`
	LatestProbeObservations []ProbeObservation `json:"latest_probe_observations"`
	RecentProbeObservations []ProbeObservation `json:"recent_probe_observations"`
}

type Repository interface {
	GetMonitoringInstanceRuntimeFacts(context.Context, string, WindowRequest) (MonitoringInstanceRuntimeFacts, error)
	GetTargetRuntimeFacts(context.Context, string, time.Time, int) (TargetRuntimeFacts, error)
}
