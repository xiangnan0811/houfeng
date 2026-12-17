package main

import (
	"context"
	"errors"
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
	if err != nil || closed.worker != nil || closed.readiness != nil {
		t.Fatalf("closed runtime: %+v %v", closed, err)
	}
	if _, err := newRecordTrashRuntime(true, nil, "", nil, nil, nil, nil); err == nil {
		t.Fatal("admitted runtime accepted missing issuer dependencies")
	}
}

func TestRecordTrashWorkerChecksHealthBeforeSweep(t *testing.T) {
	for _, healthy := range []bool{false, true} {
		t.Run(map[bool]string{false: "blocked", true: "active"}[healthy], func(t *testing.T) {
			checked := make(chan struct{}, 2)
			calls := make(chan struct{}, 1)
			ready := func(context.Context) error {
				checked <- struct{}{}
				if !healthy {
					return errors.New("worker unavailable")
				}
				return nil
			}
			runtime := newAdmittedRecordTrashRuntime(trashWorkerTestIssuer{calls: calls}, ready)
			if got, want := runtime.readiness(context.Background()), map[bool]string{false: "blocked", true: "active"}[healthy]; got != want {
				t.Fatalf("readiness = %q, want %q", got, want)
			}
			<-checked
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { _ = runtime.worker.Run(ctx); close(done) }()
			select {
			case <-checked:
			case <-time.After(time.Second):
				t.Fatal("health not checked")
			}
			if healthy {
				select {
				case <-calls:
				case <-time.After(time.Second):
					t.Fatal("healthy worker did not sweep")
				}
			}
			cancel()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("worker did not stop")
			}
			if !healthy {
				select {
				case <-calls:
					t.Fatal("blocked worker swept")
				default:
				}
			}
		})
	}
}
