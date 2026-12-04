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
