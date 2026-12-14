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
	TrashedAt        time.Time  `json:"trashed_at"`
	Protected        bool       `json:"protected"`
	ExpectedExpiryAt *time.Time `json:"expected_expiry_at"`
}

type RecordTrashStatus struct {
	Version               int64                    `json:"version"`
	RetentionDays         int64                    `json:"retention_days"`
	CapacityBytes         int64                    `json:"capacity_bytes"`
	Status                string                   `json:"status"`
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
		return RecordTrashStatus{RetentionDays: 30, CapacityBytes: 1_000_000_000, Status: "unavailable"}, nil
	}
	return status, err
}

func (p *PostgresRecordTrashPolicy) Update(ctx context.Context, actorID string, version, days, capacity int64) (RecordTrashStatus, error) {
	return p.execute(ctx, map[string]any{"op": "update", "actor_id": actorID, "version": version, "retention_days": days, "capacity_bytes": capacity})
}

func (p *PostgresRecordTrashPolicy) execute(ctx context.Context, command map[string]any) (RecordTrashStatus, error) {
	if p == nil || p.pool == nil {
		return RecordTrashStatus{}, ErrRecordTrashUnavailable
	}
	input, err := json.Marshal(command)
	if err != nil {
		return RecordTrashStatus{}, err
	}
	var output []byte
	if err := p.pool.QueryRow(ctx, `select public.record_trash_policy($1::jsonb)`, input).Scan(&output); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == "42883" || pgErr.Code == "42P01") {
			return RecordTrashStatus{}, ErrRecordTrashUnavailable
		}
		return RecordTrashStatus{}, fmt.Errorf("record trash policy: %w", err)
	}
	var result struct {
		RecordTrashStatus
		Conflict bool `json:"conflict"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return RecordTrashStatus{}, fmt.Errorf("decode record trash policy: %w", err)
	}
	if result.Conflict {
		return RecordTrashStatus{}, ErrRecordTrashConflict
	}
	// Stored activation cannot imply a running scheduler in this process.
	state := "disabled"
	if p.readiness != nil {
		state = p.readiness(ctx)
	}
	return recordTrashStatusWithReadiness(result.RecordTrashStatus, state), nil
}

func recordTrashStatusWithReadiness(status RecordTrashStatus, state string) RecordTrashStatus {
	if state == "blocked" {
		status.Status = "blocked"
	} else if state != "active" {
		status.Status = "disabled"
	}
	if status.Status != "active" {
		status.NextExpiryAt = nil
		if status.Record != nil {
			status.Record.ExpectedExpiryAt = nil
		}
	}
	return status
}
