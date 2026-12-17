package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrRecordTrashConflict = errors.New("record trash policy version conflict")
var ErrRecordTrashUnavailable = errors.New("record trash policy unavailable")

type RecordTrashRecordStatus struct {
	TrashedAt         time.Time  `json:"trashed_at"`
	Protected         bool       `json:"protected"`
	ExpectedExpiryAt  *time.Time `json:"expected_expiry_at"`
	GraceUntil        *time.Time `json:"grace_until"`
	Overdue           bool       `json:"overdue"`
	EarliestCleanupAt *time.Time `json:"earliest_cleanup_at"`
}

type TrashItem struct {
	RecordID          string     `json:"record_id"`
	LockVersion       uint64     `json:"lock_version"`
	TrashedAt         time.Time  `json:"trashed_at"`
	LogicalBytes      int64      `json:"logical_bytes"`
	Protected         bool       `json:"protected"`
	Overdue           bool       `json:"overdue"`
	GraceUntil        *time.Time `json:"grace_until"`
	EarliestCleanupAt *time.Time `json:"earliest_cleanup_at"`
	Suggested         bool       `json:"suggested"`
}

type RecordTrashStatus struct {
	Version               int64                    `json:"version"`
	RetentionDays         int64                    `json:"retention_days"`
	CapacityBytes         int64                    `json:"capacity_bytes"`
	Status                string                   `json:"status"`
	Supported             bool                     `json:"supported"`
	Enabled               bool                     `json:"enabled"`
	EnabledAt             *time.Time               `json:"enabled_at"`
	ObservedAt            *time.Time               `json:"observed_at"`
	EarliestCleanupAt     *time.Time               `json:"earliest_cleanup_at"`
	AttentionCleanupAt    *time.Time               `json:"attention_cleanup_at"`
	TotalCount            *int64                   `json:"total_count"`
	OverdueCount          *int64                   `json:"overdue_count"`
	OverCapacityBytes     *int64                   `json:"over_capacity_bytes"`
	GraceCount            *int64                   `json:"grace_count"`
	AttentionCount        *int64                   `json:"attention_count"`
	FirstEnabledAt        *time.Time               `json:"first_enabled_at"`
	ManagedBytes          *int64                   `json:"managed_bytes"`
	ProtectedBytes        *int64                   `json:"protected_bytes"`
	TotalBytes            *int64                   `json:"total_bytes"`
	ProtectedCount        *int64                   `json:"protected_count"`
	PendingCount          *int64                   `json:"pending_count"`
	PhysicalReleasedBytes *int64                   `json:"physical_released_bytes"`
	NextExpiryAt          *time.Time               `json:"next_expiry_at"`
	Record                *RecordTrashRecordStatus `json:"record,omitempty"`
}

type PostgresRecordTrashPolicy struct {
	pool      *pgxpool.Pool
	readiness func(context.Context) string
}

func NewPostgresRecordTrashPolicy(pool *pgxpool.Pool) *PostgresRecordTrashPolicy {
	return &PostgresRecordTrashPolicy{pool: pool}
}

// NewPostgresRecordTrashPolicyWithReadiness reports the same internal gate
// that controls the scheduler. Nil readiness keeps automatic deletion closed.
func NewPostgresRecordTrashPolicyWithReadiness(pool *pgxpool.Pool, readiness func(context.Context) string) *PostgresRecordTrashPolicy {
	return &PostgresRecordTrashPolicy{pool: pool, readiness: readiness}
}

func (p *PostgresRecordTrashPolicy) Read(ctx context.Context, recordID string) (RecordTrashStatus, error) {
	command := map[string]any{"op": "read"}
	if recordID != "" {
		command["record_id"] = recordID
	}
	status, err := p.execute(ctx, command)
	if errors.Is(err, ErrRecordTrashUnavailable) {
		return p.DecorateStatus(ctx, RecordTrashStatus{RetentionDays: 30, CapacityBytes: 1_000_000_000, Status: "unavailable"}), nil
	}
	return status, err
}

func (p *PostgresRecordTrashPolicy) Update(ctx context.Context, actorID string, version, days, capacity int64) (RecordTrashStatus, error) {
	return p.execute(ctx, map[string]any{"op": "update", "actor_id": actorID, "version": version, "retention_days": days, "capacity_bytes": capacity})
}

// TrashItems returns policy metadata only; callers must independently authorize
// each record before exposing it.
func (p *PostgresRecordTrashPolicy) TrashItems(ctx context.Context, actorID string) ([]TrashItem, error) {
	var result struct {
		Items []TrashItem `json:"items"`
	}
	if err := p.query(ctx, map[string]any{"op": "items", "actor_id": actorID}, &result); err != nil {
		return nil, err
	}
	if result.Items == nil {
		result.Items = []TrashItem{}
	}
	if p.readiness == nil || p.readiness(ctx) != "active" {
		for i := range result.Items {
			result.Items[i].EarliestCleanupAt = nil
		}
	}
	return result.Items, nil
}

func (p *PostgresRecordTrashPolicy) Protected(ctx context.Context, recordID string) (bool, error) {
	var result struct {
		Protected *bool `json:"protected"`
	}
	if err := p.query(ctx, map[string]any{"op": "protected", "record_id": recordID}, &result); err != nil {
		return false, err
	}
	if result.Protected == nil {
		return false, ErrRecordTrashUnavailable
	}
	return *result.Protected, nil
}

func (p *PostgresRecordTrashPolicy) query(ctx context.Context, command map[string]any, result any) error {
	if p == nil || p.pool == nil {
		return ErrRecordTrashUnavailable
	}
	input, err := json.Marshal(command)
	if err != nil {
		return err
	}
	var output []byte
	if err := p.pool.QueryRow(ctx, `select public.record_trash_policy($1::jsonb)`, input).Scan(&output); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == "42883" || pgErr.Code == "42P01") {
			return ErrRecordTrashUnavailable
		}
		return fmt.Errorf("record trash policy: %w", err)
	}
	if err := json.Unmarshal(output, result); err != nil {
		return fmt.Errorf("decode record trash policy: %w", err)
	}
	return nil
}

func (p *PostgresRecordTrashPolicy) execute(ctx context.Context, command map[string]any) (RecordTrashStatus, error) {
	var result struct {
		RecordTrashStatus
		Conflict bool `json:"conflict"`
	}
	if err := p.query(ctx, command, &result); err != nil {
		return RecordTrashStatus{}, err
	}
	if result.Conflict {
		return RecordTrashStatus{}, ErrRecordTrashConflict
	}
	return p.DecorateStatus(ctx, result.RecordTrashStatus), nil
}

// DecorateStatus applies display-only scheduler readiness to persisted state.
func (p *PostgresRecordTrashPolicy) DecorateStatus(ctx context.Context, status RecordTrashStatus) RecordTrashStatus {
	state := "disabled"
	if p != nil && p.readiness != nil {
		state = p.readiness(ctx)
	}
	return recordTrashStatusWithReadiness(status, state)
}

func recordTrashStatusWithReadiness(status RecordTrashStatus, state string) RecordTrashStatus {
	status.Supported = state == "active" || state == "blocked"
	if status.Status == "unavailable" {
		status.NextExpiryAt = nil
		status.EarliestCleanupAt = nil
		status.AttentionCleanupAt = nil
		if status.Record != nil {
			status.Record.ExpectedExpiryAt = nil
			status.Record.EarliestCleanupAt = nil
		}
		return status
	}
	if !status.Enabled {
		status.Status = "disabled"
	} else if state != "active" {
		status.Status = "blocked"
	} else {
		status.Status = "active"
	}
	if status.Status != "active" {
		status.NextExpiryAt = nil
		status.EarliestCleanupAt = nil
		status.AttentionCleanupAt = nil
		if status.Record != nil {
			status.Record.ExpectedExpiryAt = nil
			status.Record.EarliestCleanupAt = nil
		}
	}
	return status
}
