package main

import (
	"context"
	"log/slog"
	"time"

	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store"
)

type recordTrashIssuer interface {
	RunTrashPolicy(context.Context) error
}

type recordTrashRuntime struct {
	worker    *recordTrashWorker
	readiness func(context.Context) string
}

// The caller supplies a process-internal admission decision, never a setting.
// Closed production installs no worker. An admitted runtime uses the same
// issuer and worker-adapter health proofs as the permanent-deletion path.
func newRecordTrashRuntime(admitted bool, repository *store.PostgresRecordDeletionRepository, deploymentID recordplatform.DeploymentID, birth *recordbirth.Coordinator, backup recorddeletion.DeletionBackupInventorySource, witness *sourceretirement.Authority, adapters []recorddeletion.Adapter) (recordTrashRuntime, error) {
	if !admitted {
		return recordTrashRuntime{}, nil
	}
	registry, err := recorddeletion.NewRegistry(adapters)
	if err != nil {
		return recordTrashRuntime{}, err
	}
	issuer, err := store.NewPostgresRecordDeletionIssuer(repository, deploymentID, birth, backup, recorddeletion.ServiceOptions{OwnerID: "record_trash_policy", OwnerLeaseDuration: time.Minute})
	if err != nil {
		return recordTrashRuntime{}, err
	}
	if err := issuer.ConfigureWitness(witness); err != nil {
		return recordTrashRuntime{}, err
	}
	return newAdmittedRecordTrashRuntime(issuer, func(ctx context.Context) error { _, err := registry.RequireReady(ctx); return err }), nil
}

func newAdmittedRecordTrashRuntime(issuer recordTrashIssuer, ready func(context.Context) error) recordTrashRuntime {
	worker := &recordTrashWorker{issuer: issuer, ready: ready, interval: time.Hour}
	return recordTrashRuntime{
		worker: worker,
		readiness: func(ctx context.Context) string {
			if worker.issuer == nil || worker.ready == nil || worker.ready(ctx) != nil {
				return "blocked"
			}
			return "active"
		},
	}
}

type recordTrashWorker struct {
	issuer   recordTrashIssuer
	ready    func(context.Context) error
	interval time.Duration
}

func (worker *recordTrashWorker) Run(ctx context.Context) error {
	interval := worker.interval
	if interval <= 0 {
		interval = time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return nil
		}
		if worker.issuer != nil && worker.ready != nil {
			if err := worker.ready(ctx); err == nil {
				if err := worker.issuer.RunTrashPolicy(ctx); err != nil && ctx.Err() == nil {
					slog.Error("record trash policy sweep failed", "error", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
