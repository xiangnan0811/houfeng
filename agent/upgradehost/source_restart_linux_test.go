//go:build linux

package upgradehost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func TestSourceRestartObligationSurvivesUpdaterInterruption(t *testing.T) {
	h, _, o := testHost(t)
	var durable []byte
	h.persist = func(s diskState) error { var err error; durable, err = json.Marshal(s); return err }
	h.authority = func(context.Context, au.Permit) error { return nil }
	h.copyImage = func(string, string, string) error { return nil }
	h.stop = func(context.Context) error { return nil }
	h.digest = func(string) (string, error) { return o.SourceDigest, nil }
	h.remove = func(string) error { return nil }
	h.now = func() time.Time { return time.Unix(10, 0) }
	permit := au.Permit{Offer: o, ExpiresAt: 11}
	// The stop completed, but its permit expired before replacement. Abort at
	// the precise point after writing the obligation and before issuing start.
	h.stop = func(context.Context) error { h.now = func() time.Time { return time.Unix(11, 0) }; return nil }
	interrupted := errors.New("simulated updater exit")
	h.startSource = func(context.Context) error { panic(interrupted) }
	func() {
		defer func() {
			if got := recover(); got != interrupted {
				t.Fatalf("unexpected interruption: %v", got)
			}
		}()
		h.activate(o, permit)
	}()
	var saved diskState
	if err := json.Unmarshal(durable, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Pending == nil || saved.Pending.Phase != "source_restart" || saved.Pending.RestartReason != "permit expired before activation" {
		t.Fatalf("missing persisted restart obligation: %+v", saved.Pending)
	}
	var report au.HostReport
	_ = json.Unmarshal(saved.Last, &report)
	if report.State == "not_started" {
		t.Fatal("reported terminal outcome before source restart")
	}

	restarted := newHost(h.cfg, saved)
	starts, checks := 0, 0
	restarted.digest = func(string) (string, error) { return o.SourceDigest, nil }
	restarted.startSource = func(context.Context) error { starts++; return nil }
	restarted.readiness = func(_ context.Context, digest string, _ *pending) (bool, error) {
		checks++
		return digest == o.SourceDigest, nil
	}
	restarted.remove = func(string) error { return nil }
	restarted.persist = func(s diskState) error { var err error; durable, err = json.Marshal(s); return err }
	restarted.resolvePending()
	if starts != 1 || checks != 1 || restarted.state.Pending != nil || restarted.report.State != "not_started" || !restarted.ready {
		t.Fatalf("source recovery: starts=%d checks=%d report=%+v pending=%+v", starts, checks, restarted.report, restarted.state.Pending)
	}
	saved = diskState{}
	if err := json.Unmarshal(durable, &saved); err != nil || saved.Pending != nil {
		t.Fatalf("terminal result not durably saved: %v %+v", err, saved.Pending)
	}
}

func TestSourceRestartRemainsPendingUntilReady(t *testing.T) {
	h, _, o := testHost(t)
	h.state.Pending = &pending{Attempt: o.AttemptID, Before: h.state.Installed, After: installed{Version: o.Release.Version, SHA256: o.TargetDigest}, Phase: "source_restart", RestartReason: "interrupted"}
	h.state.Consumed[o.AttemptID] = true
	h.digest = func(string) (string, error) { return o.SourceDigest, nil }
	h.remove = func(string) error { return nil }
	retries := 0
	h.retrySource = func(func()) { retries++ }
	h.startSource = func(context.Context) error { return errors.New("start failed") }
	h.resolvePending()
	if h.state.Pending == nil || h.report.State != "recovery_blocked" || retries != 1 {
		t.Fatal("failed start lost restart obligation")
	}
	h.startSource = func(context.Context) error { return nil }
	h.readiness = func(context.Context, string, *pending) (bool, error) { return false, errors.New("not ready") }
	h.resolvePending()
	if h.state.Pending == nil || h.report.State != "recovery_blocked" || retries != 2 {
		t.Fatal("unready source lost restart obligation")
	}
	h.readiness = func(context.Context, string, *pending) (bool, error) { return true, nil }
	h.resolvePending()
	if h.state.Pending != nil || h.report.State != "not_started" {
		t.Fatal("ready source did not complete terminal result")
	}
}

func TestExpiryBeforeStopDoesNotRestartAgent(t *testing.T) {
	h, _, o := testHost(t)
	now := time.Unix(10, 0)
	h.now = func() time.Time { return now }
	h.authority = func(context.Context, au.Permit) error { return nil }
	h.copyImage = func(string, string, string) error { now = time.Unix(11, 0); return nil }
	h.stop = func(context.Context) error { t.Fatal("expired permit stopped agent"); return nil }
	h.startSource = func(context.Context) error { t.Fatal("unstarted attempt restarted agent"); return nil }
	h.remove = func(string) error { return nil }
	h.activate(o, au.Permit{Offer: o, ExpiresAt: 11})
	if h.state.Pending != nil || h.report.State != "not_started" {
		t.Fatal("expired pre-stop attempt remained pending")
	}
}

func TestBackupPhaseRecoveryDoesNotRestartAgent(t *testing.T) {
	h, _, o := testHost(t)
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	h.cfg.CenterOrigin = server.URL
	h.centerClient = server.Client()
	h.state.Pending = &pending{Attempt: o.AttemptID, Before: h.state.Installed, After: installed{Version: o.Release.Version, SHA256: o.TargetDigest}, Phase: "backup"}
	h.state.Consumed[o.AttemptID] = true
	h.digest = func(string) (string, error) { return o.SourceDigest, nil }
	h.startSource = func(context.Context) error { t.Fatal("backup-only recovery restarted agent"); return nil }
	h.start = func() { t.Fatal("backup-only recovery restarted agent") }
	h.remove = func(string) error { return nil }
	h.resolvePending()
	if h.state.Pending != nil || h.report.State != "not_started" {
		t.Fatal("backup-only recovery did not finish")
	}
	if requests.Load() != 0 {
		t.Fatal("recovery looked up release policy")
	}
}

func TestInterruptedRecoveryPreservesSourceRestartObligation(t *testing.T) {
	h, _, o := testHost(t)
	h.state.Pending = &pending{Attempt: o.AttemptID, Before: h.state.Installed, After: installed{Version: o.Release.Version, SHA256: o.TargetDigest}, Phase: "switching"}
	h.state.Consumed[o.AttemptID] = true
	h.digest = func(string) (string, error) { return o.SourceDigest, nil }
	var savedBytes []byte
	h.persist = func(s diskState) error { var err error; savedBytes, err = json.Marshal(s); return err }
	interrupted := errors.New("simulated updater exit during recovery")
	h.startSource = func(context.Context) error { panic(interrupted) }
	func() {
		defer func() {
			if got := recover(); got != interrupted {
				t.Fatalf("unexpected interruption: %v", got)
			}
		}()
		h.resolvePending()
	}()
	var saved diskState
	if err := json.Unmarshal(savedBytes, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Pending == nil || saved.Pending.Phase != "source_restart" {
		t.Fatalf("recovery lost source obligation: %+v", saved.Pending)
	}
	restarted := newHost(h.cfg, saved)
	starts := 0
	restarted.digest = func(string) (string, error) { return o.SourceDigest, nil }
	restarted.startSource = func(context.Context) error { starts++; return nil }
	restarted.readiness = func(context.Context, string, *pending) (bool, error) { return true, nil }
	restarted.remove = func(string) error { return nil }
	restarted.persist = func(diskState) error { return nil }
	restarted.resolvePending()
	if starts != 1 || restarted.state.Pending != nil || restarted.report.State != "not_started" {
		t.Fatal("interrupted recovery did not restart and verify source")
	}
}
