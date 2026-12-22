package monitoringinstances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"houfeng/internal/center/assetlinks"
	"houfeng/internal/center/createidempotency"
)

const (
	EnrollmentTokenTTL = 30 * time.Minute

	LifecyclePendingEnrollment = "待接入"
	LifecycleInUse             = "已接入"
	LifecycleEnrolled          = LifecycleInUse
	LifecycleObserving         = "观察中"
	LifecycleNoRenewal         = "不续费"
	LifecycleRetired           = "已退役"

	MonitoringEnabled          = "启用"
	MonitoringMaintenance      = "维护中"
	MonitoringPaused           = "暂停"
	BindingUnbound             = "未绑定"
	BindingBound               = "已绑定"
	BindingPendingConfirmation = "指纹变更待确认"
	HealthNormal               = "正常"

	LinkedCreateMaxLabelCount = 20
	LinkedCreateMaxLabelRunes = 64
	LinkedCreateMaxNoteRunes  = 2000

	OnboardingPhaseNotStarted               = "未开始接入"
	OnboardingPhaseBoundAwaitingObservation = "已绑定，等待稳定观测"
	OnboardingPhaseCompleted                = "接入完成"
	OnboardingPhaseBindingConflict          = "绑定冲突待处理"
)

var ErrMonitoringInstanceNotFound = errors.New("monitoring instance not found")
var ErrInvalidBindingTransition = errors.New("invalid binding transition")
var ErrMonitoringInstanceMetadataConflict = errors.New("monitoring instance metadata conflict")
var ErrInvalidManagementInput = errors.New("invalid monitoring instance management input")
var ErrManagementActionBlocked = errors.New("monitoring instance management action blocked")
var ErrRetiredMonitoringInstance = errors.New("retired monitoring instance")
var ErrArchivedMonitoringInstance = errors.New("archived monitoring instance")
var ErrInvalidCreateInput = errors.New("invalid monitoring instance create input")

var ErrInvalidIdempotencyKey = createidempotency.ErrInvalidIdempotencyKey
var ErrIdempotencyKeyReused = createidempotency.ErrIdempotencyKeyReused

var allowedLifecycleStatuses = map[string]struct{}{
	LifecyclePendingEnrollment: {},
	LifecycleInUse:             {},
	LifecycleRetired:           {},
}

type ListScope string

const (
	ListScopeActive   ListScope = "active"
	ListScopeArchived ListScope = "retired"
	ListScopeAll      ListScope = "all"
)

// LastAction describes the queued, in-flight, or completed command action for
// the monitoring instance. It is nil when no action has ever been requested.
type LastAction struct {
	ActionID        string     `json:"action_id"`
	CommandID       string     `json:"command_id"`
	Status          string     `json:"status"`
	Sensitivity     string     `json:"sensitivity,omitempty"`
	QueuedAt        *time.Time `json:"queued_at,omitempty"`
	Stdout          string     `json:"stdout,omitempty"`
	Stderr          string     `json:"stderr,omitempty"`
	ExitCode        *int       `json:"exit_code,omitempty"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
	OutputExpiresAt *time.Time `json:"output_expires_at,omitempty"`
	OutputExpired   bool       `json:"output_expired,omitempty"`
}

type Record struct {
	VPSID                      string          `json:"vps_id"`
	VPSLifecycleStatus         string          `json:"vps_lifecycle_status"`
	IsCurrent                  bool            `json:"is_current"`
	EverConnected              bool            `json:"ever_connected"`
	LastTrustedOnlineAt        *time.Time      `json:"last_trusted_online_at,omitempty"`
	MonitoringInstanceID       string          `json:"monitoring_instance_id"`
	DisplayName                string          `json:"display_name"`
	Group                      string          `json:"group"`
	Region                     string          `json:"region"`
	City                       string          `json:"city"`
	Provider                   string          `json:"provider"`
	LifecycleStatus            string          `json:"lifecycle_status"`
	MonitoringStatus           string          `json:"monitoring_status"`
	BindingStatus              string          `json:"binding_status"`
	EnrollmentTokenHash        string          `json:"-"`
	EnrollmentTokenIssuedAt    *time.Time      `json:"-"`
	EnrollmentTokenConsumedAt  *time.Time      `json:"-"`
	SyncTokenHash              string          `json:"-"`
	BindingFingerprint         string          `json:"-"`
	BindingEpochStartedAt      *time.Time      `json:"-"`
	PendingBindingFingerprint  string          `json:"-"`
	PendingBindingFirstSeenAt  *time.Time      `json:"-"`
	PendingBindingLastSeenAt   *time.Time      `json:"-"`
	PendingActionID            string          `json:"-"`
	PendingActionCommandID     string          `json:"-"`
	PendingBindingAttemptCount int             `json:"-"`
	Labels                     []string        `json:"labels"`
	Note                       string          `json:"note"`
	CurrentHealthStatus        string          `json:"current_health_status"`
	LastHeartbeatAt            *time.Time      `json:"last_heartbeat_at,omitempty"`
	HeartbeatReconnectUntil    *time.Time      `json:"heartbeat_reconnect_until,omitempty"`
	LastLiveHeartbeatAt        *time.Time      `json:"-"`
	LastSyncAt                 *time.Time      `json:"last_sync_at,omitempty"`
	CurrentActiveIncidentCount int             `json:"current_active_incident_count"`
	CurrentPrimaryIssueSummary string          `json:"current_primary_issue_summary"`
	LastAction                 *LastAction     `json:"last_action,omitempty"`
	LastActionRaw              json.RawMessage `json:"-"`
	ArchivedAt                 *time.Time      `json:"archived_at,omitempty"`
	ArchivedReason             string          `json:"archived_reason,omitempty"`
	CreatedAt                  time.Time       `json:"created_at"`
	UpdatedAt                  time.Time       `json:"updated_at"`
	// MetadataUpdatedAt 只随 group / labels / note 的写入推进，是资料编辑 If-Match 的令牌；
	// updated_at 还会被同步、在线信号与事件摘要推进，不能用于资料并发控制。
	MetadataUpdatedAt time.Time `json:"metadata_updated_at"`
}

type CreateInput struct {
	DisplayName     string   `json:"display_name"`
	Group           string   `json:"group"`
	Region          string   `json:"region"`
	City            string   `json:"city"`
	Provider        string   `json:"provider"`
	LifecycleStatus string   `json:"lifecycle_status"`
	Labels          []string `json:"labels"`
	Note            string   `json:"note"`
}

// LinkedCreateWireIdentity is the normalized identity of the actual
// VPS-scoped monitoring-instance create request body. It deliberately excludes
// defaults derived from mutable VPS state.
type LinkedCreateWireIdentity struct {
	DisplayName string   `json:"display_name"`
	Group       string   `json:"group"`
	Region      string   `json:"region"`
	City        string   `json:"city"`
	Provider    string   `json:"provider"`
	Labels      []string `json:"labels"`
	Note        string   `json:"note"`
	LinkNote    string   `json:"link_note"`
	ClearFields []string `json:"clear_fields,omitempty"`
}

type UpdateMetadataInput struct {
	Group                     *string    `json:"group,omitempty"`
	Labels                    []string   `json:"labels"`
	Note                      string     `json:"note"`
	ExpectedMetadataUpdatedAt *time.Time `json:"-"`
}

type ManagementVPSLink struct {
	LinkID          string    `json:"link_id"`
	VPSID           string    `json:"vps_id"`
	DisplayName     string    `json:"display_name"`
	LifecycleStatus string    `json:"lifecycle_status"`
	UsageStatus     string    `json:"usage_status"`
	LinkedAt        time.Time `json:"linked_at"`
	Note            string    `json:"note"`
}

type ManagementCounts struct {
	HeartbeatCount                int `json:"heartbeat_count"`
	HostSampleCount               int `json:"host_sample_count"`
	ProbeObservationCount         int `json:"probe_observation_count"`
	HostSampleDailyAggregateCount int `json:"host_sample_daily_aggregate_count"`
	IPQualityReportCount          int `json:"ip_quality_report_count"`
	ActiveIncidentCount           int `json:"active_incident_count"`
	StateChangeEventCount         int `json:"state_change_event_count"`
	NotificationRecordCount       int `json:"notification_record_count"`
	AssetLifecycleActionStepCount int `json:"asset_lifecycle_action_step_count"`
	CommandActionAuditCount       int `json:"command_action_audit_count"`
	ActiveVPSLinkCount            int `json:"active_vps_link_count"`
}

func (c ManagementCounts) EvidenceCount() int {
	return c.HeartbeatCount +
		c.HostSampleCount +
		c.ProbeObservationCount +
		c.HostSampleDailyAggregateCount +
		c.IPQualityReportCount +
		c.ActiveIncidentCount +
		c.StateChangeEventCount +
		c.NotificationRecordCount +
		c.AssetLifecycleActionStepCount +
		c.CommandActionAuditCount
}

type ManagementActionReview struct {
	Allowed  bool     `json:"allowed"`
	Blockers []string `json:"blockers"`
	Warnings []string `json:"warnings"`
}

const (
	ManagementActionRetire             = "retire"
	ManagementActionRestore            = "restore"
	ManagementActionArchive            = "archive"
	ManagementActionRestoreFromArchive = "restore_from_archive"
	ManagementActionPermanentCleanup   = "permanent_cleanup"
)

type ManagementReview struct {
	Record                Record                            `json:"record"`
	ActiveVPSLinks        []ManagementVPSLink               `json:"active_vps_links"`
	Counts                ManagementCounts                  `json:"counts"`
	ActionReviews         map[string]ManagementActionReview `json:"action_reviews"`
	DependencyImpacts     []assetlinks.DependencyImpact     `json:"dependency_impacts"`
	PreviewDigest         string                            `json:"preview_digest"`
	EmptyMistakeCandidate bool                              `json:"empty_mistake_candidate"`
}

type LifecycleActionInput struct {
	IdempotencyKey string `json:"-"`
	Reason         string `json:"reason"`
	assetlinks.GlobalActionConfirmation
}

type ArchiveInput struct {
	Reason           string `json:"reason"`
	ConfirmationName string `json:"confirmation_name"`
	assetlinks.GlobalActionConfirmation
}

type PermanentCleanupInput struct {
	Reason           string `json:"reason"`
	ConfirmationName string `json:"confirmation_name"`
	assetlinks.GlobalActionConfirmation
}

type RuntimeControlInput struct {
	assetlinks.GlobalActionConfirmation
}

type PermanentCleanupResult struct {
	MonitoringInstanceID  string           `json:"monitoring_instance_id"`
	Counts                ManagementCounts `json:"counts"`
	DeletedReferenceCount int              `json:"deleted_reference_count"`
	Deleted               bool             `json:"deleted"`
}

const (
	CommandActionSourceWeb       = "web"
	CommandActionSourceAgentSync = "agent_sync"
)

type QueueCommandActionInput struct {
	ActionID    string
	CommandID   string
	Sensitivity string
	ActorUserID string
	Source      string
	QueuedAt    time.Time
}

type RejectedCommandActionInput struct {
	CommandID   string
	Sensitivity string
	ActorUserID string
	Source      string
	OccurredAt  time.Time
}

type Repository interface {
	ListMonitoringInstances(context.Context, ...ListScope) ([]Record, error)
	GetMonitoringInstance(context.Context, string) (Record, error)
	CreateMonitoringInstance(context.Context, CreateInput) (Record, error)
	UpdateMonitoringInstanceMetadata(context.Context, string, UpdateMetadataInput) (Record, error)
	QueueCommandAction(context.Context, string, QueueCommandActionInput) error
	RecordRejectedCommandAction(context.Context, string, RejectedCommandActionInput) error
	GetPendingAction(context.Context, string) (actionID, commandID string, err error)
	ClearPendingAction(context.Context, string) error
	StoreActionResult(context.Context, string, []byte) error
}

type IdempotentLinkedRepository interface {
	CreateLinkedMonitoringInstanceIdempotent(context.Context, string, LinkedCreateWireIdentity, string) (Record, assetlinks.Record, bool, error)
}

type EnrollmentTokenIssue struct {
	Token     string    `json:"token"`
	TokenHash string    `json:"-"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type InstallCommandIssue struct {
	ReleaseSourceRevision int64     `json:"release_source_revision"`
	Command               string    `json:"command"`
	IssuedAt              time.Time `json:"issued_at"`
	ExpiresAt             time.Time `json:"expires_at"`
	InstallerURL          string    `json:"installer_url"`
	PublicBaseURL         string    `json:"public_base_url"`
	AgentVersion          string    `json:"agent_version"`
	ReleaseRepo           string    `json:"release_repo"`
}

type PendingBindingMetadata struct {
	Fingerprint  string     `json:"fingerprint"`
	FirstSeenAt  *time.Time `json:"first_seen_at,omitempty"`
	LastSeenAt   *time.Time `json:"last_seen_at,omitempty"`
	AttemptCount int        `json:"attempt_count"`
}

type OnboardingState struct {
	Record
	Phase                            string                  `json:"phase"`
	HasHostSample                    bool                    `json:"has_host_sample"`
	HasAcceptedObservation           bool                    `json:"has_accepted_observation"`
	EnrollmentTokenIssuedAt          *time.Time              `json:"enrollment_token_issued_at,omitempty"`
	CurrentBindingFingerprintSummary string                  `json:"current_binding_fingerprint_summary,omitempty"`
	PendingBinding                   *PendingBindingMetadata `json:"pending_binding,omitempty"`
}

func MaskFingerprintSummary(fingerprint string) string {
	if fingerprint == "" {
		return ""
	}
	if len(fingerprint) <= 14 {
		return fingerprint
	}
	return fingerprint[:8] + "…" + fingerprint[len(fingerprint)-6:]
}

type OnboardingRepository interface {
	IssueMonitoringInstanceEnrollmentToken(context.Context, string) (EnrollmentTokenIssue, error)
	GetMonitoringInstanceOnboarding(context.Context, string) (OnboardingState, error)
	ConfirmMonitoringInstanceRebind(context.Context, string) (Record, error)
	RejectPendingFingerprint(context.Context, string) (Record, error)
	ResetMonitoringInstanceBinding(context.Context, string) (Record, error)
}

func IsValidLifecycleStatus(status string) bool {
	_, ok := allowedLifecycleStatuses[status]
	return ok
}

func NormalizeCreateInput(input CreateInput) CreateInput {
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	input.Group = strings.TrimSpace(input.Group)
	input.Region = strings.TrimSpace(input.Region)
	input.City = strings.TrimSpace(input.City)
	input.Provider = strings.TrimSpace(input.Provider)
	input.LifecycleStatus = strings.TrimSpace(input.LifecycleStatus)
	input.Labels = normalizeLabels(input.Labels)
	input.Note = strings.TrimSpace(input.Note)
	return input
}

func ValidateCreateInput(input CreateInput) error {
	if strings.TrimSpace(input.DisplayName) == "" {
		return fmt.Errorf("%w: required metadata is missing", ErrInvalidCreateInput)
	}
	if !IsValidLifecycleStatus(input.LifecycleStatus) {
		return fmt.Errorf("%w: invalid lifecycle_status", ErrInvalidCreateInput)
	}
	return ValidateCreateInputMetadata(input)
}

func ValidateCreateInputMetadata(input CreateInput) error {
	return validateCreateMetadata(input.Labels, input.Note)
}

func NormalizeLinkedCreateWireIdentity(input LinkedCreateWireIdentity) LinkedCreateWireIdentity {
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	input.Group = strings.TrimSpace(input.Group)
	input.Region = strings.TrimSpace(input.Region)
	input.City = strings.TrimSpace(input.City)
	input.Provider = strings.TrimSpace(input.Provider)
	input.Labels = normalizeLabels(input.Labels)
	input.Note = strings.TrimSpace(input.Note)
	input.LinkNote = strings.TrimSpace(input.LinkNote)
	input.ClearFields = normalizeClearFields(input.ClearFields)
	return input
}

func ValidateLinkedCreateWireIdentity(input LinkedCreateWireIdentity) error {
	if err := validateCreateMetadata(input.Labels, input.Note); err != nil {
		return err
	}
	for _, field := range input.ClearFields {
		switch field {
		case "region":
			if input.Region != "" {
				return fmt.Errorf("%w: clear_fields conflicts with region", ErrInvalidCreateInput)
			}
		case "city":
			if input.City != "" {
				return fmt.Errorf("%w: clear_fields conflicts with city", ErrInvalidCreateInput)
			}
		case "provider":
			if input.Provider != "" {
				return fmt.Errorf("%w: clear_fields conflicts with provider", ErrInvalidCreateInput)
			}
		default:
			return fmt.Errorf("%w: invalid clear_fields value", ErrInvalidCreateInput)
		}
	}
	return nil
}

func validateCreateMetadata(labels []string, note string) error {
	if len(labels) > LinkedCreateMaxLabelCount {
		return fmt.Errorf("%w: too many labels", ErrInvalidCreateInput)
	}
	for _, label := range labels {
		if utf8.RuneCountInString(label) > LinkedCreateMaxLabelRunes {
			return fmt.Errorf("%w: label is too long", ErrInvalidCreateInput)
		}
	}
	if utf8.RuneCountInString(note) > LinkedCreateMaxNoteRunes {
		return fmt.Errorf("%w: note is too long", ErrInvalidCreateInput)
	}
	return nil
}

func normalizeClearFields(fields []string) []string {
	if len(fields) == 0 {
		return nil
	}
	normalized := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, raw := range fields {
		field := strings.TrimSpace(raw)
		if _, exists := seen[field]; exists {
			continue
		}
		seen[field] = struct{}{}
		normalized = append(normalized, field)
	}
	sort.Strings(normalized)
	return normalized
}

func normalizeLabels(labels []string) []string {
	normalized := make([]string, 0, len(labels))
	seen := make(map[string]struct{}, len(labels))
	for _, raw := range labels {
		label := strings.TrimSpace(raw)
		if label == "" {
			continue
		}
		if _, exists := seen[label]; exists {
			continue
		}
		seen[label] = struct{}{}
		normalized = append(normalized, label)
	}
	return normalized
}

func NormalizeListScope(scope ListScope) (ListScope, bool) {
	switch scope {
	case "", ListScopeActive:
		return ListScopeActive, true
	case ListScopeArchived:
		return ListScopeArchived, true
	case ListScopeAll:
		return ListScopeAll, true
	default:
		return "", false
	}
}

func DeriveOnboardingPhase(record Record, hasHostSample, hasAcceptedObservation bool) string {
	switch record.BindingStatus {
	case BindingPendingConfirmation:
		return OnboardingPhaseBindingConflict
	case BindingBound:
		if record.LifecycleStatus == LifecycleEnrolled && (record.EverConnected || record.LastTrustedOnlineAt != nil) {
			return OnboardingPhaseCompleted
		}
		return OnboardingPhaseBoundAwaitingObservation
	default:
		return OnboardingPhaseNotStarted
	}
}

func NormalizeLifecycleIdempotencyKey(key string) (string, error) {
	return createidempotency.NormalizeKey(key)
}
