package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/recordreadiness"
	"houfeng/internal/center/recordsearch"
	"houfeng/internal/center/store"
)

// Matrix evaluation runs outside policy requests and never authorizes writes.
type observedRecordTrashPolicy struct {
	policy   handlers.RecordTrashPolicy
	observer *matrixObserver
	worker   *recordTrashWorker
}

const matrixRefreshInterval = 30 * time.Second
const matrixReadinessMaxAge = time.Minute

type matrixEvaluator interface {
	Evaluate(context.Context) (recordreadiness.StatusMatrix, error)
}

type matrixObserver struct {
	evaluator   matrixEvaluator
	trigger     chan struct{}
	timeout     time.Duration
	last        string
	unavailable bool
	mu          sync.RWMutex
	ready       bool
	observedAt  time.Time
}

func newMatrixObserver(evaluator *recordreadiness.OrdinaryEvaluator) *matrixObserver {
	if evaluator == nil {
		return nil
	}
	return &matrixObserver{evaluator: evaluator, trigger: make(chan struct{}, 1), timeout: 5 * time.Second}
}

func newObservedRecordTrashPolicy(policy handlers.RecordTrashPolicy, observer *matrixObserver) handlers.RecordTrashPolicy {
	return &observedRecordTrashPolicy{policy: policy, observer: observer}
}

func (p *observedRecordTrashPolicy) Read(ctx context.Context, recordID string) (store.RecordTrashStatus, error) {
	status, err := p.policy.Read(ctx, recordID)
	if err == nil && p.observer != nil {
		p.observer.request()
	}
	return status, err
}

func (p *observedRecordTrashPolicy) Update(ctx context.Context, actorID string, version, days, capacity int64) (store.RecordTrashStatus, error) {
	status, err := p.policy.Update(ctx, actorID, version, days, capacity)
	if err == nil {
		p.worker.request()
		if p.observer != nil {
			p.observer.request()
		}
	}
	return status, err
}

type recordTrashActivationControl struct {
	issuer   *store.PostgresRecordDeletionIssuer
	policy   *store.PostgresRecordTrashPolicy
	worker   *recordTrashWorker
	observer *matrixObserver
}

func (control *recordTrashActivationControl) SetTrashEnabled(ctx context.Context, actorID string, version int64, enabled, acknowledged bool) (store.RecordTrashStatus, error) {
	status, err := control.issuer.SetTrashEnabled(ctx, actorID, version, enabled, acknowledged)
	if err != nil {
		return status, err
	}
	if control.observer != nil {
		// A changed OFF-to-ON transition requires a fresh issuer proof. An
		// unchanged ON request can succeed without one and cannot refresh it.
		if enabled && status.Version > version {
			control.observer.publish(true, time.Now())
		}
		control.observer.request()
	}
	status = control.policy.DecorateStatus(ctx, status)
	control.worker.request()
	return status, nil
}

// state is display-only. Issuance independently requires a fresh proof.
func (observer *matrixObserver) state(context.Context) string {
	if observer == nil {
		return "disabled"
	}
	observer.mu.RLock()
	ready := observer.ready && !observer.observedAt.IsZero() && time.Since(observer.observedAt) <= matrixReadinessMaxAge
	observer.mu.RUnlock()
	if ready {
		return "active"
	}
	return "blocked"
}

// Do not allow a probe started before a fresh enable proof to overwrite it.
func (observer *matrixObserver) publish(ready bool, observedAt time.Time) {
	observer.mu.Lock()
	defer observer.mu.Unlock()
	if observedAt.Before(observer.observedAt) {
		return
	}
	observer.ready = ready
	observer.observedAt = observedAt
}

func (observer *matrixObserver) request() {
	select {
	case observer.trigger <- struct{}{}:
	default:
	}
}

// Run owns the single observer for the application lifetime. Requests only
// signal it; shutdown cancels the current observation before resources close.
func (observer *matrixObserver) Run(ctx context.Context) error {
	ticker := time.NewTicker(matrixRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-observer.trigger:
		case <-ticker.C:
		}
		if ctx.Err() != nil {
			return nil
		}
		startedAt := time.Now()
		observation, cancel := context.WithTimeout(ctx, observer.timeout)
		matrix, err := observer.evaluator.Evaluate(observation)
		if err == nil {
			err = observation.Err()
		}
		cancel()
		if ctx.Err() != nil {
			return nil
		}
		observer.publish(err == nil && matrix.PermanentDelete() == recordreadiness.PermanentDeleteEnabled, startedAt)
		var encoded []byte
		if err == nil {
			encoded, err = matrix.Encode()
		}
		if err != nil {
			if !observer.unavailable {
				slog.Info("record deletion capability matrix unavailable")
				observer.unavailable = true
			}
			continue
		}
		value := string(encoded)
		if observer.unavailable || value != observer.last {
			observer.last = value
			observer.unavailable = false
			slog.Info("record deletion capability matrix", "matrix", value)
		}
	}
}

// These probes read the same live heads used by search and activity readers.
// Empty projections are healthy: the head, not the number of rows, is tested.
func ordinaryProjectionHealth(pool *pgxpool.Pool, gate store.AdmissionGate, searchWorker *recordsearch.RebuildWorker) (func(context.Context) error, func(context.Context) error) {
	search := func(ctx context.Context) error {
		if pool == nil || nilBootstrapAdmissionGate(gate) || searchWorker == nil {
			return errors.New("search projection unavailable")
		}
		generation, err := store.NewPostgresRecordSearchStore(pool, gate).PublishedGeneration(ctx)
		if err != nil {
			return err
		}
		if generation == 0 {
			return errors.New("search projection unavailable")
		}
		return nil
	}
	activity := func(ctx context.Context) error {
		repository, err := store.NewActivityProjectionRepository(pool)
		if err != nil {
			return err
		}
		_, err = repository.LoadPublishedHead(ctx)
		return err
	}
	return search, activity
}
