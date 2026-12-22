package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"houfeng/internal/center/ids"
)

const heartbeatRecoveryObjectID = "heartbeat-recovery"

type heartbeatRecoveryEntry struct {
	Until       time.Time `json:"until"`
	Since       time.Time `json:"since"`
	Fingerprint string    `json:"fingerprint"`
	BindingAt   time.Time `json:"binding_at"`
}

type heartbeatRecoveryState struct {
	Pending   bool                              `json:"pending"`
	CheckedAt *time.Time                        `json:"checked_at,omitempty"`
	Instances map[string]heartbeatRecoveryEntry `json:"instances"`
}

func loadHeartbeatRecovery(ctx context.Context, tx pgx.Tx) (heartbeatRecoveryState, error) {
	state := heartbeatRecoveryState{}
	var data []byte
	err := tx.QueryRow(ctx, `select payload from state_change_events
		where object_type='center' and object_id=$1
		order by created_at desc limit 1`, heartbeatRecoveryObjectID).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return state, fmt.Errorf("load heartbeat recovery: %w", err)
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("decode heartbeat recovery: %w", err)
	}
	return state, nil
}

func writeHeartbeatRecovery(ctx context.Context, tx pgx.Tx, state heartbeatRecoveryState, at time.Time) error {
	id, err := ids.New("event")
	if err != nil {
		return err
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `insert into state_change_events
		(event_id,object_type,object_id,event_type,summary,payload,created_at)
		values ($1,'center',$2,'heartbeat_recovery_boot','Center heartbeat recovery',$3::jsonb,$4)`, id, heartbeatRecoveryObjectID, payload, at)
	if err != nil {
		return fmt.Errorf("record heartbeat recovery: %w", err)
	}
	return nil
}

// Record the previous check before resetting receiver health. A failed boot
// leaves this pending snapshot in place for the next boot to reuse.
func recordPendingHeartbeatRecovery(ctx context.Context, tx pgx.Tx, at time.Time) error {
	state, err := loadHeartbeatRecovery(ctx, tx)
	if err != nil {
		return err
	}
	if !state.Pending {
		var checkedAt time.Time
		err := tx.QueryRow(ctx, `select checked_at from receiver_health where id for update`).Scan(&checkedAt)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("load receiver check: %w", err)
		}
		state.CheckedAt = nil
		if err == nil {
			state.CheckedAt = &checkedAt
		}
	}
	state.Pending = true
	return writeHeartbeatRecovery(ctx, tx, state, at)
}

func heartbeatReconnectGrace(gap time.Duration) time.Duration {
	// The agent backs off exponentially with half-to-full jitter, capped at
	// 300 seconds. Twice the outage plus 30 seconds covers that retry ladder
	// while keeping short outages short and every grace bounded at 330 seconds.
	if gap >= 150*time.Second {
		return 330 * time.Second
	}
	grace := 2*gap + 30*time.Second
	if grace < 30*time.Second {
		return 30 * time.Second
	}
	return grace
}

// OnReady runs only after the listener binds and before serving requests or
// starting workers. The surrounding app holds the backup effect lease.
func (o *ReceiverHealthObserver) OnReady(ctx context.Context) error {
	tx, err := o.beginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	state, err := loadHeartbeatRecovery(ctx, tx)
	if err != nil {
		return err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `select clock_timestamp()`).Scan(&now); err != nil {
		return err
	}
	entries := make(map[string]heartbeatRecoveryEntry)
	rows, err := tx.Query(ctx, `select mi.monitoring_instance_id,mi.binding_fingerprint,mi.binding_epoch_started_at,
		(select h.received_at from monitoring_instance_heartbeats h
		 where h.monitoring_instance_id=mi.monitoring_instance_id and not h.is_backfilled
		 and h.fingerprint=mi.binding_fingerprint and h.received_at>=mi.binding_epoch_started_at
		 order by h.received_at desc,h.id desc limit 1)
		from monitoring_instances mi where mi.binding_status='已绑定' and mi.binding_epoch_started_at is not null
		and mi.binding_fingerprint is not null and mi.ever_connected and mi.lifecycle_status='已接入'`)
	if err != nil {
		return fmt.Errorf("load heartbeat recovery instances: %w", err)
	}
	for rows.Next() {
		var id, fingerprint string
		var bindingAt time.Time
		var liveAt *time.Time
		if err = rows.Scan(&id, &fingerprint, &bindingAt, &liveAt); err != nil {
			rows.Close()
			return err
		}
		old, exists := state.Instances[id]
		if exists && old.Fingerprint == fingerprint && old.BindingAt.Equal(bindingAt) && (liveAt == nil || liveAt.Before(old.Since)) {
			entries[id] = old
		} else if state.CheckedAt != nil {
			entries[id] = heartbeatRecoveryEntry{Until: now.Add(heartbeatReconnectGrace(now.Sub(*state.CheckedAt))), Since: now, Fingerprint: fingerprint, BindingAt: bindingAt}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	state.Pending = false
	state.Instances = entries
	if err := writeHeartbeatRecovery(ctx, tx, state, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// These expressions are added only to the public Get/List paths; writes and
// the hot sync path do not need an additional recovery-state read.
const heartbeatRecoveryReadJoin = `
 left join lateral (select payload from state_change_events where object_type='center' and object_id='heartbeat-recovery' order by created_at desc limit 1) recovery_row on true
 left join lateral (select h.received_at from monitoring_instance_heartbeats h
  where h.monitoring_instance_id=monitoring_instances.monitoring_instance_id and not h.is_backfilled
    and h.fingerprint=monitoring_instances.binding_fingerprint and h.received_at>=monitoring_instances.binding_epoch_started_at
  order by h.received_at desc,h.id desc limit 1) live_heartbeat on true`

const heartbeatRecoveryReadColumns = `,
 case when monitoring_instances.binding_status='已绑定'
    and recovery_row.payload->'instances'->monitoring_instances.monitoring_instance_id->>'fingerprint'=monitoring_instances.binding_fingerprint
    and (recovery_row.payload->'instances'->monitoring_instances.monitoring_instance_id->>'binding_at')::timestamptz=monitoring_instances.binding_epoch_started_at
    and (live_heartbeat.received_at is null or live_heartbeat.received_at < (recovery_row.payload->'instances'->monitoring_instances.monitoring_instance_id->>'since')::timestamptz)
  then (recovery_row.payload->'instances'->monitoring_instances.monitoring_instance_id->>'until')::timestamptz end,
 live_heartbeat.received_at`
