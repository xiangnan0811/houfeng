package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/observations"
	"houfeng/internal/center/syncing"
)

type acceptedSyncReplayState struct {
	retiredThrough int64
	liveAt         *time.Time // Database clock, only for a newly advanced live sequence.
}

// Call only after graph and instance/session locks. The permanent session binding
// is never replaced, including evidence-only and stopped-collection sessions.
func acceptSyncReplayState(ctx context.Context, tx syncBatchTx, batch syncing.Batch) (acceptedSyncReplayState, error) {
	if _, err := tx.Exec(ctx, `insert into agent_replay_states(session_id,producer_id) values($1,$2) on conflict do nothing`, batch.SessionID, batch.ProducerID); err != nil {
		return acceptedSyncReplayState{}, fmt.Errorf("initialize agent replay state: %w", err)
	}
	var producer string
	var floor, allocated, liveHigh int64
	if err := tx.QueryRow(ctx, `select producer_id::text,retired_through,allocated_through,live_sequence_high from agent_replay_states where session_id=$1 for no key update`, batch.SessionID).Scan(&producer, &floor, &allocated, &liveHigh); err != nil {
		return acceptedSyncReplayState{}, fmt.Errorf("lock agent replay state: %w", err)
	}
	if !strings.EqualFold(producer, batch.ProducerID) {
		return acceptedSyncReplayState{}, syncing.ErrSyncProducerMismatch
	}
	state := acceptedSyncReplayState{retiredThrough: max(floor, batch.RetiredThrough)}
	if batch.BatchSequence > 0 && batch.BatchSequence <= state.retiredThrough {
		return acceptedSyncReplayState{}, syncing.ErrSyncBatchRetired
	}
	// The row lock protects all three comparisons. Retirement and allocation can
	// advance even when the live signal is stale or absent. Only 0080 retires receipts.
	nextAllocated := max(allocated, batch.AllocatedThrough)
	if live := batch.LiveSignal; live != nil && live.Sequence > liveHigh {
		var at time.Time
		if err := tx.QueryRow(ctx, `update agent_replay_states set live_sequence_high=$2,
			retired_through=$3,allocated_through=$4 where session_id=$1 returning clock_timestamp()`,
			batch.SessionID, live.Sequence, state.retiredThrough, nextAllocated).Scan(&at); err != nil {
			return acceptedSyncReplayState{}, fmt.Errorf("advance live signal and replay controls: %w", err)
		}
		state.liveAt = &at
	} else if state.retiredThrough != floor || nextAllocated != allocated {
		if _, err := tx.Exec(ctx, `update agent_replay_states set retired_through=$2,allocated_through=$3 where session_id=$1`, batch.SessionID, state.retiredThrough, nextAllocated); err != nil {
			return acceptedSyncReplayState{}, fmt.Errorf("advance agent replay controls: %w", err)
		}
	}
	return state, nil
}

func equalSyncDigest(stored []byte, expected [32]byte) bool {
	return bytes.Equal(stored, expected[:])
}

func isSyncAdmissionError(err error) bool {
	for _, admission := range []error{
		syncing.ErrInvalidSyncToken, syncing.ErrBindingNotAccepted, syncing.ErrHeartbeatRequired,
		syncing.ErrSyncProtocolRequired, syncing.ErrInvalidReplayState, syncing.ErrSyncProducerMismatch,
		syncing.ErrSyncBatchRetired, syncing.ErrSyncBatchIdentityConflict,
		monitoringinstances.ErrMonitoringInstanceNotFound, observations.ErrInvalidProbeObservation,
	} {
		if errors.Is(err, admission) {
			return true
		}
	}
	return false
}
