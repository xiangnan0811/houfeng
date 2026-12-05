package main

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/backupfence"
)

type fenceTestRepository struct {
	processorTestRepository
	calls   atomic.Int32
	started chan context.Context
	release chan struct{}
}

func (r *fenceTestRepository) ExpireAbandonedUpload(ctx context.Context, _ attachments.AbandonedUploadExpiryInput) (*attachments.UploadMutationResult, error) {
	if r.calls.Add(1) == 1 {
		r.started <- ctx
		select {
		case <-r.release:
			return nil, ctx.Err()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	r.started <- ctx
	return nil, nil
}

type fenceTestWriter struct{}

func (fenceTestWriter) NamespaceID() string { return "" }
func (fenceTestWriter) Put(context.Context, attachments.WriteRequest, io.Reader) (attachments.WrittenBlob, error) {
	return attachments.WrittenBlob{}, errors.New("unexpected publication")
}

type fenceTestReconciler struct {
	calls   atomic.Int32
	started chan context.Context
	release chan struct{}
}

func (r *fenceTestReconciler) RunOnce(ctx context.Context) (bool, error) {
	if r.calls.Add(1) == 1 {
		r.started <- ctx
		select {
		case <-r.release:
			return false, ctx.Err()
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	r.started <- ctx
	return false, nil
}

func TestProcessorEffectsDrainAndThaw(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		name := "drain"
		if timeout {
			name = "timeout"
		}
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "backup")
			if err := backupfence.Prepare(dir); err != nil {
				t.Fatal(err)
			}
			center, release, err := backupfence.Join(context.Background(), dir, "center")
			if err != nil {
				t.Fatal(err)
			}
			release()
			defer center.Close()
			processor, release, err := backupfence.Join(context.Background(), dir, "processor")
			if err != nil {
				t.Fatal(err)
			}
			release()
			defer processor.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			repository := &fenceTestRepository{started: make(chan context.Context, 2), release: make(chan struct{})}
			deps := (processorBootstrapDeps{backupFence: processor}).withDefaults()
			worker, err := deps.newWorker(repository, processorTestBlob{}, fenceTestWriter{}, processorTestWorkspace{}, testProcessorConfig(), nil)
			if err != nil {
				t.Fatal(err)
			}
			once := worker.(*attachments.ProcessorWorker)
			firstDone := make(chan error, 1)
			go func() { firstDone <- once.RunOnce(ctx) }()
			effectCtx := <-repository.started
			cleanup := &fenceTestReconciler{started: make(chan context.Context, 2), release: make(chan struct{})}
			fencedCleanup := fencedProcessorReconciler{fence: processor, reconciler: cleanup}
			firstCleanupDone := make(chan error, 1)
			go func() {
				_, err := fencedCleanup.RunOnce(ctx)
				firstCleanupDone <- err
			}()
			cleanupCtx := <-cleanup.started

			cutCtx, stopCut := context.WithCancel(ctx)
			if timeout {
				cutCtx, stopCut = context.WithTimeout(ctx, 200*time.Millisecond)
			}
			defer stopCut()
			entered := make(chan struct{})
			finishCut := make(chan struct{})
			cutDone := make(chan error, 1)
			go func() {
				cutDone <- backupfence.WithFreeze(cutCtx, dir, func(ctx context.Context) error {
					close(entered)
					select {
					case <-finishCut:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				})
			}()
			for {
				lease, err := center.TryEffect()
				if errors.Is(err, backupfence.ErrFrozen) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				lease()
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(time.Millisecond):
				}
			}
			secondDone := make(chan error, 1)
			go func() { secondDone <- once.RunOnce(ctx) }()
			cleanupDone := make(chan error, 1)
			go func() {
				_, err := fencedCleanup.RunOnce(ctx)
				cleanupDone <- err
			}()
			select {
			case <-entered:
				t.Fatal("freeze entered before worker effect drained")
			case <-repository.started:
				t.Fatal("another worker effect began while freeze was pending")
			case <-cleanup.started:
				t.Fatal("cleanup began while freeze was pending")
			case <-effectCtx.Done():
				t.Fatal("freeze canceled the worker effect")
			case <-cleanupCtx.Done():
				t.Fatal("freeze canceled the cleanup effect")
			case <-time.After(50 * time.Millisecond):
			}
			if timeout {
				if err := <-cutDone; !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("freeze timeout: %v", err)
				}
				if err := effectCtx.Err(); err != nil {
					t.Fatalf("timeout canceled the worker effect: %v", err)
				}
				if err := cleanupCtx.Err(); err != nil {
					t.Fatalf("timeout canceled the cleanup effect: %v", err)
				}
			} else {
				close(repository.release)
				if err := <-firstDone; err != nil {
					t.Fatalf("first worker effect: %v", err)
				}
				close(cleanup.release)
				if err := <-firstCleanupDone; err != nil {
					t.Fatalf("first cleanup effect: %v", err)
				}
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				select {
				case <-repository.started:
					t.Fatal("worker began during freeze")
				case <-cleanup.started:
					t.Fatal("cleanup began during freeze")
				case <-time.After(50 * time.Millisecond):
				}
				close(finishCut)
				if err := <-cutDone; err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-repository.started:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			select {
			case <-cleanup.started:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := <-secondDone; err != nil {
				t.Fatalf("second worker effect: %v", err)
			}
			if err := <-cleanupDone; err != nil {
				t.Fatalf("cleanup effect: %v", err)
			}
			if timeout {
				close(repository.release)
				if err := <-firstDone; err != nil {
					t.Fatalf("first worker effect: %v", err)
				}
				close(cleanup.release)
				if err := <-firstCleanupDone; err != nil {
					t.Fatalf("first cleanup effect: %v", err)
				}
			}
		})
	}
}
