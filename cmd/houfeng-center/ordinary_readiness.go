package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/recordreadiness"
	"houfeng/internal/center/recordsearch"
	"houfeng/internal/center/store"
)

// The policy read has already released its database connection before observing
// the matrix. The observer never changes the policy response or starts a worker.
type observedRecordTrashPolicy struct {
	policy   handlers.RecordTrashPolicy
	observer *matrixObserver
}

type matrixEvaluator interface {
	Evaluate(context.Context) (recordreadiness.StatusMatrix, error)
}

type matrixObserver struct {
	evaluator   matrixEvaluator
	trigger     chan struct{}
	timeout     time.Duration
	last        string
	unavailable bool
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
	return p.policy.Update(ctx, actorID, version, days, capacity)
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
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-observer.trigger:
		}
		if ctx.Err() != nil {
			return nil
		}
		observation, cancel := context.WithTimeout(ctx, observer.timeout)
		matrix, err := observer.evaluator.Evaluate(observation)
		if err == nil {
			err = observation.Err()
		}
		cancel()
		if ctx.Err() != nil {
			return nil
		}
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
