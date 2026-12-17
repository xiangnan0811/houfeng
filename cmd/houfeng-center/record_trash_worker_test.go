package main

import (
	"context"
	"testing"
	"time"
)

type trashWorkerTestIssuer struct{ calls chan struct{} }

func (issuer trashWorkerTestIssuer) RunTrashPolicy(context.Context) error {
	issuer.calls <- struct{}{}
	return nil
}

func TestRecordTrashRuntimeClosedAndInvalidAdmission(t *testing.T) {
	closed, err := newRecordTrashRuntime(false, nil, "", nil, nil, nil, nil)
	if err != nil || closed.worker != nil || closed.issuer != nil {
		t.Fatalf("closed runtime: %+v %v", closed, err)
	}
	if _, err := newRecordTrashRuntime(true, nil, "", nil, nil, nil, nil); err == nil {
		t.Fatal("admitted runtime accepted missing issuer dependencies")
	}
}

type blockingTrashWorkerIssuer struct{ entered chan struct{} }

func (issuer blockingTrashWorkerIssuer) RunTrashPolicy(ctx context.Context) error {
	close(issuer.entered)
	<-ctx.Done()
	return ctx.Err()
}

func TestRecordTrashWorkerCancelsInFlightSweep(t *testing.T) {
	entered := make(chan struct{})
	worker := newRecordTrashWorker(blockingTrashWorkerIssuer{entered: entered})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = worker.Run(ctx); close(done) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("worker did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not cancel in-flight sweep")
	}
}

func TestRecordTrashWorkerWakeAndShutdown(t *testing.T) {
	calls := make(chan struct{}, 2)
	worker := newRecordTrashWorker(trashWorkerTestIssuer{calls: calls})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = worker.Run(ctx); close(done) }()
	awaitSweep := func() {
		t.Helper()
		select {
		case <-calls:
		case <-time.After(time.Second):
			t.Fatal("worker did not sweep")
		}
	}
	awaitSweep()
	worker.request()
	awaitSweep()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}
