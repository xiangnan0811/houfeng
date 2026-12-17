package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/recordreadiness"
	"houfeng/internal/center/store"
)

type observedPolicyFixture struct {
	reads   int
	updates int
	err     error
}

func (p *observedPolicyFixture) Read(context.Context, string) (store.RecordTrashStatus, error) {
	p.reads++
	return store.RecordTrashStatus{Status: "disabled"}, p.err
}

func (p *observedPolicyFixture) Update(context.Context, string, int64, int64, int64) (store.RecordTrashStatus, error) {
	p.updates++
	return store.RecordTrashStatus{Status: "disabled"}, nil
}

type matrixEvaluatorFunc func(context.Context) (recordreadiness.StatusMatrix, error)

func (f matrixEvaluatorFunc) Evaluate(ctx context.Context) (recordreadiness.StatusMatrix, error) {
	return f(ctx)
}

type matrixLogWriter chan []byte

func (w matrixLogWriter) Write(p []byte) (int, error) {
	w <- append([]byte(nil), p...)
	return len(p), nil
}

func TestObservedRecordTrashPolicyLogsTransitions(t *testing.T) {
	registry, err := recordreadiness.NewRegistry(recordreadiness.RegistryInput{})
	if err != nil {
		t.Fatal(err)
	}
	matrix, err := registry.Evaluate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan int, 8)
	calls := 0
	observer := &matrixObserver{trigger: make(chan struct{}, 1), timeout: time.Second}
	observer.evaluator = matrixEvaluatorFunc(func(ctx context.Context) (recordreadiness.StatusMatrix, error) {
		calls++
		entered <- calls
		if calls == 2 || calls == 5 {
			<-ctx.Done()
			return recordreadiness.StatusMatrix{}, ctx.Err()
		}
		return matrix, nil
	})
	logs := make(matrixLogWriter, 8)
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = observer.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done; slog.SetDefault(previous) })
	fixture := &observedPolicyFixture{}
	policy := newObservedRecordTrashPolicy(fixture, observer)
	read := func(ctx context.Context) {
		t.Helper()
		status, err := policy.Read(ctx, "")
		if err != nil || status.Status != "disabled" {
			t.Fatalf("read = %+v, %v", status, err)
		}
	}
	awaitEntry := func(want int) {
		t.Helper()
		select {
		case got := <-entered:
			if got != want {
				t.Fatalf("observation = %d, want %d", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("observation did not start")
		}
	}
	awaitLog := func(message string) string {
		t.Helper()
		select {
		case line := <-logs:
			var entry struct {
				Message string `json:"msg"`
				Matrix  string `json:"matrix"`
			}
			if err := json.Unmarshal(line, &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Message != message {
				t.Fatalf("log message = %q", entry.Message)
			}
			return entry.Matrix
		case <-time.After(3 * time.Second):
			t.Fatal("transition was not logged")
			return ""
		}
	}
	read(context.Background())
	awaitEntry(1)
	first := awaitLog("record deletion capability matrix")
	var decoded struct {
		Rows []json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal([]byte(first), &decoded); err != nil || len(decoded.Rows) != 20 {
		t.Fatalf("invalid encoded matrix: %v", err)
	}
	requestCtx, cancelRequest := context.WithCancel(context.Background())
	read(requestCtx)
	cancelRequest()
	awaitEntry(2)
	// A second read returns immediately while the first evaluation is blocked;
	// it also requests a fresh observation once that evaluation times out.
	readDone := make(chan error, 1)
	go func() {
		status, err := policy.Read(context.Background(), "")
		if err == nil && status.Status != "disabled" {
			err = errors.New("policy became enabled")
		}
		readDone <- err
	}()
	select {
	case err := <-readDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("policy read waited for matrix evaluation")
	}
	if got := awaitLog("record deletion capability matrix unavailable"); got != "" {
		t.Fatal("unavailable log exposed a matrix")
	}
	awaitEntry(3)
	if got := awaitLog("record deletion capability matrix"); got != first {
		t.Fatal("recovered matrix differs")
	}
	read(context.Background())
	awaitEntry(4)
	read(context.Background())
	awaitEntry(5)
	select {
	case line := <-logs:
		t.Fatalf("unexpected duplicate log: %s", line)
	default:
	}
	if _, err := policy.Update(context.Background(), "actor", 1, 30, 1000000); err != nil {
		t.Fatal(err)
	}
	fixture.err = errors.New("unavailable")
	_, _ = policy.Read(context.Background(), "")
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("observer did not stop on shutdown")
	}
}

func TestAdmittedTrashIssuerUsesOrdinaryEvaluator(t *testing.T) {
	pool := birthCompositionPool(t, "app_runtime")
	gate := store.AdmissionGateFunc(func(context.Context, pgx.Tx) error { return nil })
	repository := store.NewPostgresRecordDeletionRepository(pool, gate)
	birth, err := recordbirth.NewCoordinator(store.NewPostgresRecordBirthRepository(pool, gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := recordreadiness.NewRegistry(recordreadiness.RegistryInput{})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	evaluator := recordreadiness.NewOrdinaryEvaluator(registry, nil, func(context.Context) ([32]byte, bool, bool) {
		calls++
		return [32]byte{}, false, false
	}, nil, nil)
	runtime, err := newRecordTrashRuntime(true, repository, recordplatform.DeploymentID(centerTestDeployment), birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, nil, evaluator)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.worker.issuer.RunTrashPolicy(context.Background()); err == nil {
		t.Fatal("unqualified policy issuer was accepted")
	}
	if calls == 0 {
		t.Fatal("guard did not evaluate ordinary readiness")
	}
}
