package diagnostics

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestAlertsConcurrentTasks(t *testing.T) {
	var alerts Alerts
	const n = 100
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			ctx, task := alerts.Enqueue(context.Background())
			task.Start()
			alerts.EvaluationError(ctx)
			_ = alerts.Snapshot()
			task.Finish(nil)
		})
	}
	wg.Wait()
	got := alerts.Snapshot()
	if got.Queued != 0 || got.Running != 0 || got.Enqueued != n || got.Completed != n || got.Failed != n || got.EvaluationErrors != n {
		t.Fatalf("unexpected counters: %+v", got)
	}
}

func TestAlertsDurationsAndQueueTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var alerts Alerts
		_, a := alerts.Enqueue(context.Background())
		time.Sleep(2 * time.Second)
		a.Start()
		_, b := alerts.Enqueue(context.Background())
		time.Sleep(3 * time.Second)
		a.Finish(nil)
		b.Finish(context.DeadlineExceeded)
		got := alerts.Snapshot()
		if got.AvgQueueMS != 2500 || got.MaxQueueMS != 3000 || got.AvgRunMS != 3000 || got.MaxRunMS != 3000 || got.RunMeasurements != 1 || got.QueueTimeouts != 1 || got.TimedOut != 1 || got.Failed != 1 || got.Completed != 2 {
			t.Fatalf("unexpected durations/outcomes: %+v", got)
		}
	})
}
