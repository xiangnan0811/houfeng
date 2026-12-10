package backupfence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testParticipants(t *testing.T) (string, *Participant, *Participant) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "backup")
	if err := Prepare(dir); err != nil {
		t.Fatal(err)
	}
	center, release, err := Join(context.Background(), dir, "center")
	if err != nil {
		t.Fatal(err)
	}
	release()
	processor, release, err := Join(context.Background(), dir, "processor")
	if err != nil {
		t.Fatal(err)
	}
	release()
	t.Cleanup(func() { center.Close(); processor.Close() })
	return dir, center, processor
}

func TestFreezeDrainsAndThaws(t *testing.T) {
	dir, center, _ := testParticipants(t)
	lease, err := center.TryEffect()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	entered := make(chan struct{})
	finish := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- WithFreeze(ctx, dir, func(context.Context) error { close(entered); <-finish; return nil })
	}()
	select {
	case <-entered:
		t.Fatal("freeze entered before effect drained")
	case <-time.After(80 * time.Millisecond):
	}
	lease()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := center.TryEffect(); !errors.Is(err, ErrFrozen) {
		t.Fatalf("effect during cut: %v", err)
	}
	close(finish)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	lease, err = center.TryEffect()
	if err != nil {
		t.Fatal(err)
	}
	lease()
}

func TestFreezeRequiresBothParticipantsAndUnblocksOnCancel(t *testing.T) {
	dir, center, processor := testParticipants(t)
	if err := processor.Close(); err != nil {
		t.Fatal(err)
	}
	called := false
	if err := WithFreeze(context.Background(), dir, func(context.Context) error { called = true; return nil }); err == nil || called {
		t.Fatal("missing participant admitted")
	}
	lease, err := center.TryEffect()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := WithFreeze(ctx, dir, func(context.Context) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	lease()
	lease, err = center.TryEffect()
	if err != nil {
		t.Fatal(err)
	}
	lease()
}

func TestWorkerJoinsBeforeCutAndRestarts(t *testing.T) {
	dir, center, _ := testParticipants(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- center.Run(ctx, func(ctx context.Context) error { started <- struct{}{}; <-ctx.Done(); <-release; return ctx.Err() })
	}()
	<-started
	entered := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- WithFreeze(context.Background(), dir, func(context.Context) error { close(entered); return nil })
	}()
	select {
	case <-entered:
		t.Fatal("worker not joined")
	case <-time.After(80 * time.Millisecond):
	}
	close(release)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not drain")
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not resume")
	}
	cancel()
	<-done
}

func TestRestartCannotJoinDuringCut(t *testing.T) {
	dir, _, processor := testParticipants(t)
	entered := make(chan struct{})
	finish := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- WithFreeze(context.Background(), dir, func(context.Context) error { close(entered); <-finish; return nil })
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("freeze did not start")
	}
	if err := processor.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := Join(ctx, dir, "processor"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("join during cut: %v", err)
	}
	close(finish)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	restarted, release, err := Join(context.Background(), dir, "processor")
	if err != nil {
		t.Fatal(err)
	}
	release()
	restarted.Close()
}

func TestReplacedAnchorFailsClosed(t *testing.T) {
	dir, center, _ := testParticipants(t)
	path := filepath.Join(dir, "effects")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0444); err != nil {
		t.Fatal(err)
	}
	if _, err := center.TryEffect(); err == nil {
		t.Fatal("replaced anchor accepted")
	}
}

func TestPrepareRefusesIncompleteEstablishedDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backup")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "effects"), nil, 0444); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(dir); err == nil {
		t.Fatal("incomplete established directory accepted")
	}
}

func TestPrepareInitializesEmptyDockerBind(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backup")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(dir); err != nil {
		t.Fatal(err)
	}
	center, ready, err := Join(t.Context(), dir, "center")
	if err != nil {
		t.Fatal(err)
	}
	defer center.Close()
	ready()
	release, err := center.TryEffect()
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestDeletionWorkerFencePreservesLegacyAnchorsAndDrains(t *testing.T) {
	dir, _, _ := testParticipants(t)
	before := make(map[string]os.FileInfo)
	for _, name := range append([]string{"."}, anchors...) {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = info
	}
	if err := PrepareDeletionWorker(dir); err != nil {
		t.Fatal(err)
	}
	if err := PrepareDeletionWorker(dir); err != nil {
		t.Fatal(err)
	}
	for name, old := range before {
		current, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !os.SameFile(old, current) || old.Mode() != current.Mode() {
			t.Fatalf("legacy anchor %s changed: %v", name, err)
		}
	}
	called := false
	if err := WithDeletionWorkerFreeze(t.Context(), dir, func(context.Context) error { called = true; return nil }); err == nil || called {
		t.Fatal("freeze admitted missing deletion worker")
	}
	if err := WithFreeze(t.Context(), dir, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("legacy freeze rejected two participants: %v", err)
	}
	worker, release, err := Join(t.Context(), dir, "deletion-worker")
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	release()
	lease, err := worker.TryEffect()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := WithDeletionWorkerFreeze(ctx, dir, func(context.Context) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("worker effect did not block freeze: %v", err)
	}
	lease()
	if err := WithDeletionWorkerFreeze(t.Context(), dir, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareDeletionWorkerRejectsDamagedAnchor(t *testing.T) {
	dir, _, _ := testParticipants(t)
	if err := os.WriteFile(filepath.Join(dir, "deletion-worker"), nil, 0444); err != nil {
		t.Fatal(err)
	}
	if err := PrepareDeletionWorker(dir); err == nil {
		t.Fatal("damaged worker identity accepted")
	}
}

func TestPrepareDeletionWorkerWaitsForEffects(t *testing.T) {
	dir, center, _ := testParticipants(t)
	lease, err := center.TryEffect()
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- PrepareDeletionWorker(dir) }()
	select {
	case err := <-result:
		lease()
		t.Fatalf("worker identity published during an effect: %v", err)
	case <-time.After(80 * time.Millisecond):
	}
	lease()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("worker identity preparation did not finish after effect drained")
	}
}
