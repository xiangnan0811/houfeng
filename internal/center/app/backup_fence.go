package app

import (
	"context"

	"houfeng/internal/center/backupfence"
)

type fencedWorker struct {
	worker Worker
	fence  *backupfence.Participant
}

func (w fencedWorker) Run(ctx context.Context) error { return w.fence.Run(ctx, w.worker.Run) }
func (w fencedWorker) OnReady(ctx context.Context) error {
	starter, ok := w.worker.(StartingWorker)
	if !ok {
		return nil
	}
	return w.fence.Run(ctx, starter.OnReady)
}
func (w fencedWorker) SetReady(ready bool) {
	if observer, ok := w.worker.(ReadyAwareWorker); ok {
		observer.SetReady(ready)
	}
}

// FenceWorkers retains each worker instance and its process-owned leases.
func FenceWorkers(fence *backupfence.Participant, workers []Worker) []Worker {
	if fence == nil {
		return workers
	}
	result := make([]Worker, len(workers))
	for i, worker := range workers {
		result[i] = fencedWorker{worker: worker, fence: fence}
	}
	return result
}
