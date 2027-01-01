package agentapi

import (
	"encoding/json"
	"time"

	"houfeng/internal/contracts/agentupgrade"
)

// HostNetworkUplinkVersionSuffix identifies host facts collected with single-uplink accounting.
const HostNetworkUplinkVersionSuffix = "+houfeng.net-uplink"

const (
	BindingStatusUnbound             = "未绑定"
	BindingStatusBound               = "已绑定"
	BindingStatusPendingConfirmation = "指纹变更待确认"
)

const (
	ErrorCodeInvalidRequest             = "invalid_request"
	ErrorCodeInvalidJSON                = "invalid_json"
	ErrorCodeInvalidEnrollmentToken     = "invalid_enrollment_token"
	ErrorCodeInvalidSyncToken           = "invalid_sync_token"
	ErrorCodeBindingNotAccepted         = "binding_not_accepted"
	ErrorCodeMethodNotAllowed           = "method_not_allowed"
	ErrorCodeMonitoringInstanceNotFound = "monitoring_instance_not_found"
	ErrorCodeInternalError              = "internal_error"
)

const (
	ProbeResultSuccess = "success"
	ProbeResultFailure = "failure"
)

const (
	ProbeKindTCP  = "tcp"
	ProbeKindHTTP = "http"
	ProbeKindTLS  = "tls"
)

const (
	ProbeErrorTimeout      = "timeout"
	ProbeErrorConnect      = "connect"
	ProbeErrorHTTPStatus   = "http_status"
	ProbeErrorTLSHandshake = "tls_handshake"
)

const (
	IPQualityStatusSuccess = "success"
	IPQualityStatusPartial = "partial"
	IPQualityStatusFailure = "failure"
)

// IPQualityDiagnosticsCollectRequestIDKey 是 report diagnostics_json 中回传立即采集请求 ID 的键。
// 不作为报告顶层字段，以免旧 center 严格解码拒绝整批 sync。
const IPQualityDiagnosticsCollectRequestIDKey = "collect_request_id"

const (
	FrequencyTier5s  = "5s"
	FrequencyTier1m  = "1m"
	FrequencyTier5m  = "5m"
	FrequencyTier15m = "15m"
	FrequencyTier6h  = "6h"
)

type EnrollmentRequest struct {
	Token       string `json:"token"`
	Fingerprint string `json:"fingerprint"`
}

type EnrollmentResponse struct {
	SessionID            string `json:"session_id"`
	Capability           string `json:"capability"`
	MonitoringInstanceID string `json:"monitoring_instance_id"`
	Status               string `json:"status"`
	BindingStatus        string `json:"binding_status"`
	SyncToken            string `json:"sync_token,omitempty"`
}

type ErrorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type MonitoringInstanceHeartbeat struct {
	ObservedAt   time.Time `json:"observed_at"`
	AgentVersion string    `json:"agent_version"`
	Fingerprint  string    `json:"fingerprint"`
	SyncBatchID  string    `json:"sync_batch_id"`
	IsBackfilled bool      `json:"is_backfilled,omitempty"`
}

// ContainerInfo is a lightweight snapshot of a single Docker container as
// observed by the agent during host sample collection.
type ContainerInfo struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Image  string   `json:"image"`
	Status string   `json:"status"` // "running" / "exited" / etc.
	CPUPct *float64 `json:"cpu_pct,omitempty"`
	MemPct *float64 `json:"mem_pct,omitempty"`
}

type HostSamplePayload struct {
	// HostIO travels separately from the immutable v2 payload and queue.
	HostIO               *HostIODiagnostics `json:"-"`
	ObservedAt           time.Time          `json:"observed_at"`
	AgentVersion         string             `json:"agent_version"`
	Fingerprint          string             `json:"fingerprint"`
	SyncBatchID          string             `json:"sync_batch_id"`
	CPUUsagePct          float64            `json:"cpu_usage_pct"`
	CPURatesValid        *bool              `json:"cpu_rates_valid,omitempty"`
	Load1                float64            `json:"load_1"`
	Load5                float64            `json:"load_5"`
	Load15               float64            `json:"load_15"`
	MemUsedPct           float64            `json:"mem_used_pct"`
	MemAvailableBytes    int64              `json:"mem_available_bytes"`
	MemTotalBytes        int64              `json:"mem_total_bytes"`
	SwapUsedPct          float64            `json:"swap_used_pct"`
	DiskUsedPct          float64            `json:"disk_used_pct"`
	DiskTotalBytes       int64              `json:"disk_total_bytes"`
	InodeUsedPct         float64            `json:"inode_used_pct"`
	NetInBytesPerSec     int64              `json:"net_in_bytes_per_sec"`
	NetOutBytesPerSec    int64              `json:"net_out_bytes_per_sec"`
	NetworkRatesValid    *bool              `json:"network_rates_valid,omitempty"`
	CPUIOWaitPct         float64            `json:"cpu_iowait_pct"`
	CPUStealPct          float64            `json:"cpu_steal_pct"`
	DiskReadBytesPerSec  int64              `json:"disk_read_bytes_per_sec"`
	DiskWriteBytesPerSec int64              `json:"disk_write_bytes_per_sec"`
	DiskBusyPct          float64            `json:"disk_busy_pct"`
	UptimeSeconds        int64              `json:"uptime_seconds"`
	MaintenanceContext   bool               `json:"maintenance_context,omitempty"`
	IsBackfilled         bool               `json:"is_backfilled,omitempty"`
	Containers           []ContainerInfo    `json:"containers,omitempty"`
}

// CPURatesUsable accepts legacy rates only when the entire CPU group is in range.
// An explicit false marks missing observation, not an observed zero.
func CPURatesUsable(valid *bool, usage, iowait, steal float64) bool {
	return (valid == nil || *valid) &&
		usage >= 0 && usage <= 100 &&
		iowait >= 0 && iowait <= 100 &&
		steal >= 0 && steal <= 100
}

type ProbeObservationPayload struct {
	TargetID     string    `json:"target_id"`
	ProbeItemID  string    `json:"probe_item_id"`
	ProbeKind    string    `json:"probe_kind"`
	ObservedAt   time.Time `json:"observed_at"`
	AgentVersion string    `json:"agent_version"`
	Fingerprint  string    `json:"fingerprint"`
	SyncBatchID  string    `json:"sync_batch_id"`
	// ResultKind is "success" or "failure". Success observations may carry latency_ms,
	// plus http_status for HTTP probes and tls_expiry_days for TLS probes. Failures
	// should carry error_code and error_summary. probe_kind remains tcp/http/tls.
	ResultKind         string `json:"result_kind"`
	LatencyMS          *int   `json:"latency_ms,omitempty"`
	HTTPStatus         *int   `json:"http_status,omitempty"`
	TLSExpiryDays      *int   `json:"tls_expiry_days,omitempty"`
	ErrorCode          string `json:"error_code,omitempty"`
	ErrorSummary       string `json:"error_summary,omitempty"`
	MaintenanceContext bool   `json:"maintenance_context,omitempty"`
	IsBackfilled       bool   `json:"is_backfilled,omitempty"`
}

type IPQualityProviderResultPayload struct {
	Provider     string                    `json:"provider"`
	Status       string                    `json:"status,omitempty"`
	SourceType   string                    `json:"source_type,omitempty"`
	LatencyMS    *int                      `json:"latency_ms,omitempty"`
	UsageType    string                    `json:"usage_type,omitempty"`
	CompanyType  string                    `json:"company_type,omitempty"`
	RiskLevel    string                    `json:"risk_level,omitempty"`
	RiskScore    string                    `json:"risk_score,omitempty"`
	RegionCode   string                    `json:"region_code,omitempty"`
	RegionName   string                    `json:"region_name,omitempty"`
	IsProxy      *bool                     `json:"is_proxy,omitempty"`
	IsTor        *bool                     `json:"is_tor,omitempty"`
	IsVPN        *bool                     `json:"is_vpn,omitempty"`
	IsServer     *bool                     `json:"is_server,omitempty"`
	IsAbuser     *bool                     `json:"is_abuser,omitempty"`
	IsRobot      *bool                     `json:"is_robot,omitempty"`
	ErrorCode    string                    `json:"error_code,omitempty"`
	ErrorSummary string                    `json:"error_summary,omitempty"`
	ExtraJSON    json.RawMessage           `json:"extra_json,omitempty"`
	Details      *IPQualityProviderDetails `json:"details,omitempty"`
}

type IPQualityServiceUnlockPayload struct {
	Service      string                  `json:"service"`
	Source       string                  `json:"source,omitempty"`
	Status       string                  `json:"status"`
	ProbeStatus  string                  `json:"probe_status,omitempty"`
	LatencyMS    *int                    `json:"latency_ms,omitempty"`
	Region       string                  `json:"region,omitempty"`
	UnlockType   string                  `json:"unlock_type,omitempty"`
	ErrorCode    string                  `json:"error_code,omitempty"`
	ErrorSummary string                  `json:"error_summary,omitempty"`
	ExtraJSON    json.RawMessage         `json:"extra_json,omitempty"`
	Checks       []IPQualityServiceCheck `json:"checks,omitempty"`
}

type IPQualityCoveragePayload struct {
	ExpectedProviderCount      int `json:"expected_provider_count"`
	SuccessfulProviderCount    int `json:"successful_provider_count"`
	FailedProviderCount        int `json:"failed_provider_count"`
	SkippedProviderCount       int `json:"skipped_provider_count"`
	NotConfiguredProviderCount int `json:"not_configured_provider_count"`
	ExpectedServiceCount       int `json:"expected_service_count"`
	SuccessfulServiceCount     int `json:"successful_service_count"`
	FailedServiceCount         int `json:"failed_service_count"`
	SkippedServiceCount        int `json:"skipped_service_count"`
	NotConfiguredServiceCount  int `json:"not_configured_service_count"`
}

type IPQualityReportPayload struct {
	ObservedAt           time.Time                        `json:"observed_at"`
	AgentVersion         string                           `json:"agent_version"`
	Fingerprint          string                           `json:"fingerprint"`
	SyncBatchID          string                           `json:"sync_batch_id"`
	IPAddress            string                           `json:"ip_address"`
	IPVersion            int                              `json:"ip_version"`
	Status               string                           `json:"status"`
	ASN                  string                           `json:"asn,omitempty"`
	Organization         string                           `json:"organization,omitempty"`
	Latitude             *float64                         `json:"latitude,omitempty"`
	Longitude            *float64                         `json:"longitude,omitempty"`
	UseRegionCode        string                           `json:"use_region_code,omitempty"`
	UseRegionName        string                           `json:"use_region_name,omitempty"`
	RegisteredRegionCode string                           `json:"registered_region_code,omitempty"`
	RegisteredRegionName string                           `json:"registered_region_name,omitempty"`
	RiskLevel            string                           `json:"risk_level,omitempty"`
	ErrorCode            string                           `json:"error_code,omitempty"`
	ErrorSummary         string                           `json:"error_summary,omitempty"`
	IsBackfilled         bool                             `json:"is_backfilled,omitempty"`
	RawJSON              json.RawMessage                  `json:"raw_json,omitempty"`
	Coverage             *IPQualityCoveragePayload        `json:"coverage,omitempty"`
	DiagnosticsJSON      json.RawMessage                  `json:"diagnostics_json,omitempty"`
	ProviderResults      []IPQualityProviderResultPayload `json:"provider_results,omitempty"`
	ServiceUnlocks       []IPQualityServiceUnlockPayload  `json:"service_unlocks,omitempty"`
	Product              *IPQualityAgentProduct           `json:"product,omitempty"`
}

// SyncRequest keeps heartbeat sync as the canonical carrier; host_samples and
// probe_observations are optional adjunct facts attached to the same sync batch.
// CommandResults carries back outputs from pending actions that were executed
// since the last sync.
type SyncRequest struct {
	ProtocolRevision int         `json:"protocol_revision"`
	ProducerID       string      `json:"producer_id"`
	BatchSequence    int64       `json:"batch_sequence"`
	AllocatedThrough int64       `json:"allocated_through"`
	RetiredThrough   int64       `json:"retired_through"`
	SessionID        string      `json:"session_id"`
	LiveSignal       *LiveSignal `json:"live_signal,omitempty"`
	// UpgradeReport is transient transport metadata, never a queued fact.
	UpgradeReport        *agentupgrade.SignedHostReport `json:"-"`
	MonitoringInstanceID string                         `json:"monitoring_instance_id"`
	SyncToken            string                         `json:"sync_token"`
	Heartbeats           []MonitoringInstanceHeartbeat  `json:"heartbeats,omitempty"`
	HostSamples          []HostSamplePayload            `json:"host_samples,omitempty"`
	ProbeObservations    []ProbeObservationPayload      `json:"probe_observations,omitempty"`
	IPQualityReports     []IPQualityReportPayload       `json:"ip_quality_reports,omitempty"`
	CommandResults       []CommandResult                `json:"command_results,omitempty"`
}

// LiveSignal is generated immediately before transmission. It is never queued,
// replayed, or interpreted using an agent supplied timestamp.
type LiveSignal struct {
	Sequence    int64  `json:"sequence"`
	Fingerprint string `json:"fingerprint"`
}

type ProbeAssignment struct {
	TargetID   string `json:"target_id"`
	TargetHost string `json:"target_host"`
	// TargetBasePort stays non-omitempty so nil encodes as explicit JSON null.
	TargetBasePort     *int            `json:"target_base_port"`
	MaintenanceContext bool            `json:"maintenance_context"`
	ProbeItemID        string          `json:"probe_item_id"`
	ProbeKind          string          `json:"probe_kind"`
	FrequencyTier      string          `json:"frequency_tier"`
	TimeoutSeconds     int             `json:"timeout_seconds"`
	Config             json.RawMessage `json:"config"`
}

type SyncPlan struct {
	HostSampleFrequencyTier      string            `json:"host_sample_frequency_tier"`
	HostSampleMaintenanceContext bool              `json:"host_sample_maintenance_context"`
	ProbeAssignments             []ProbeAssignment `json:"probe_assignments,omitempty"`
	IPQualityPlan                *IPQualityPlan    `json:"ip_quality_plan,omitempty"`
	PendingAction                *PendingAction    `json:"pending_action,omitempty"`
}

type IPQualityPlan struct {
	Enabled          bool     `json:"enabled"`
	FrequencySeconds int      `json:"frequency_seconds"`
	TimeoutSeconds   int      `json:"timeout_seconds"`
	Services         []string `json:"services,omitempty"`
	ProductRevision  int      `json:"product_revision,omitempty"`
	MailEnabled      *bool    `json:"mail_enabled,omitempty"`
	// CollectRequestID 非空且与 agent 上次处理的请求不同时，agent 立即采集一次，不等待周期。
	CollectRequestID   string `json:"collect_request_id,omitempty"`
	CollectionRevision int    `json:"collection_revision,omitempty"`
	CollectIPVersions  []int  `json:"collect_ip_versions,omitempty"`
}

// PendingAction describes a command the center wants the agent to execute.
// The agent validates the CommandID against its compiled-in whitelist before
// running anything.
type PendingAction struct {
	CommandID string `json:"command_id"`
	ActionID  string `json:"action_id"`
}

// CommandResult carries the output of an executed pending action back to
// the center in the next SyncRequest.
type CommandResult struct {
	ActionID  string `json:"action_id"`
	CommandID string `json:"command_id"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exit_code"`
}

type SyncResponse struct {
	// Local confirmation state for a negotiated optional diagnostic. Not a v2 fact.
	HostIOConfirmed *bool                       `json:"-"`
	SessionID       string                      `json:"session_id"`
	ProducerID      string                      `json:"producer_id"`
	BatchSequence   int64                       `json:"batch_sequence"`
	BatchDigest     string                      `json:"batch_digest"`
	Disposition     string                      `json:"disposition"`
	RetiredThrough  int64                       `json:"retired_through"`
	StopCollection  bool                        `json:"stop_collection"`
	AcceptedAt      time.Time                   `json:"accepted_at"`
	Status          string                      `json:"status"`
	Plan            *SyncPlan                   `json:"plan,omitempty"`
	Upgrade         *agentupgrade.SyncDirective `json:"upgrade,omitempty"`
}
