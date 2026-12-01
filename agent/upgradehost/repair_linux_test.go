//go:build linux

package upgradehost

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func TestAuthorityMustMatchEveryLocalIdentity(t *testing.T) {
	p := au.Permit{InstanceID: "instance", SessionID: "session", ProducerID: "producer"}
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`{"instance_id":"instance","session_id":"session","producer_id":"producer"}`, true},
		{`{"instance_id":"other","session_id":"session","producer_id":"producer"}`, false},
		{`{"instance_id":"instance","session_id":"other","producer_id":"producer"}`, false},
		{`{"instance_id":"instance","session_id":"session","producer_id":"other"}`, false},
		{`{"instance_id":"instance","session_id":"session","producer_id":"producer"} {}`, false},
	} {
		err := validateAuthority(strings.NewReader(tc.body), p)
		if (err == nil) != tc.ok {
			t.Fatalf("authority %s: %v", tc.body, err)
		}
	}
}

func TestActivationRechecksAuthorityAfterStopping(t *testing.T) {
	h, _, o := testHost(t)
	previous := installed{Version: "v0.9.0", SHA256: strings.Repeat("c", 64)}
	h.state.Previous = &previous
	checks, copies, stops, starts := 0, []string{}, 0, 0
	h.authority = func(context.Context, au.Permit) error {
		checks++
		if checks == 2 {
			return errors.New("session changed")
		}
		return nil
	}
	h.copyImage = func(src, dst, digest string) error { copies = append(copies, dst); return nil }
	h.stop = func(context.Context) error { stops++; return nil }
	h.startSource = func(context.Context) error { starts++; return nil }
	h.digest = func(string) (string, error) { return o.SourceDigest, nil }
	h.readiness = func(context.Context, string, *pending) (bool, error) { return true, nil }
	var removed []string
	h.remove = func(path string) error { removed = append(removed, path); return nil }
	p := au.Permit{Offer: o, InstanceID: "instance", SessionID: "session", ProducerID: "producer", ExpiresAt: time.Now().Add(time.Minute).Unix()}
	h.activate(o, p)
	if checks != 2 || stops != 1 || starts != 1 || len(copies) != 1 || copies[0] != imagePath(o.SourceDigest) {
		t.Fatalf("checks=%d stops=%d starts=%d copies=%v", checks, stops, starts, copies)
	}
	if h.state.Pending != nil || h.report.State != "not_started" || h.state.Previous == nil || *h.state.Previous != previous {
		t.Fatal("authority change failed to preserve predecessor and retire attempt")
	}
	for _, path := range removed {
		if path == imagePath(previous.SHA256) {
			t.Fatal("deleted committed predecessor")
		}
	}
}

func TestRecoveredTargetStartsAfterFreshBootMarker(t *testing.T) {
	h, _, o := testHost(t)
	before := h.state.Installed
	p := &pending{Attempt: o.AttemptID, Before: before, After: installed{Version: o.Release.Version, SHA256: o.TargetDigest}, Phase: "switching", BootID: "old-boot", StartAfter: 42}
	h.state.Pending = p
	h.state.Consumed[o.AttemptID] = true
	persisted, started := false, false
	h.digest = func(string) (string, error) { return o.TargetDigest, nil }
	h.clock = func() (string, uint64, error) { return "new-boot", 123, nil }
	h.persist = func(s diskState) error {
		if s.Pending != nil && s.Pending.BootID == "new-boot" && s.Pending.StartAfter == 123 && s.Pending.Phase == "switched" {
			persisted = true
		}
		return nil
	}
	h.start = func() {
		if !persisted {
			t.Error("started before persisting current boot marker")
		}
		started = true
	}
	h.readiness = func(context.Context, string, *pending) (bool, error) { return false, errors.New("not ready") }
	h.resolvePending()
	if !started || !persisted || h.state.Pending == nil || h.report.State != "recovery_blocked" {
		t.Fatal("interrupted target was not restarted safely")
	}
}

func TestUnrequestedPreparationDoesNotHideIdle(t *testing.T) {
	h, _, o := testHost(t)
	h.work = true
	for _, state := range []string{"ready", "rejected", "recovery_blocked"} {
		h.report = au.HostReport{State: state, AttemptID: o.AttemptID}
		h.lastProof = time.Time{}
		r := h.response(au.HostRequest{Challenge: state})
		if r.Body.State != "idle" || r.Body.AttemptID != "" {
			t.Fatalf("stale %s prep produced %+v", state, r.Body)
		}
	}
}

func TestRollbackPreservesEarlierCommittedPredecessor(t *testing.T) {
	h, _, o := testHost(t)
	previous := installed{Version: "v0.9.0", SHA256: strings.Repeat("c", 64)}
	h.state.Previous = &previous
	p := &pending{Attempt: o.AttemptID, Before: h.state.Installed, After: installed{Version: o.Release.Version, SHA256: o.TargetDigest}, Phase: "switched", BootID: "boot", StartAfter: 10}
	h.state.Pending = p
	h.state.Consumed[o.AttemptID] = true
	h.digest = func(path string) (string, error) {
		if path == agentPath {
			return o.TargetDigest, nil
		}
		if path == imagePath(previous.SHA256) {
			return previous.SHA256, nil
		}
		return "", errors.New("missing")
	}
	h.clock = func() (string, uint64, error) { return "boot", 100, nil }
	h.start = func() {}
	h.stop = func(context.Context) error { return nil }
	var copied, removed []string
	h.copyImage = func(src, dst, digest string) error { copied = append(copied, src); return nil }
	h.remove = func(path string) error { removed = append(removed, path); return nil }
	h.readiness = func(_ context.Context, digest string, _ *pending) (bool, error) { return digest == o.SourceDigest, nil }
	h.resolvePending()
	if h.state.Pending != nil || h.report.State != "rolled_back" || h.state.Previous == nil || *h.state.Previous != previous {
		t.Fatal("automatic rollback lost predecessor")
	}
	if len(copied) != 1 || copied[0] != imagePath(o.SourceDigest) {
		t.Fatalf("restored wrong image: %v", copied)
	}
	for _, path := range removed {
		if path == imagePath(previous.SHA256) {
			t.Fatal("deleted committed predecessor")
		}
	}
	h.lastProof = time.Time{}
	r := h.response(au.HostRequest{Challenge: "proof"})
	if r.Body.PreviousVersion != previous.Version || r.Body.PreviousDigest != previous.SHA256 {
		t.Fatalf("missing predecessor proof: %+v", r.Body)
	}
}

func TestPredecessorChangesOnlyAfterDurableCommit(t *testing.T) {
	h, _, o := testHost(t)
	previous := installed{Version: "v0.9.0", SHA256: strings.Repeat("c", 64)}
	h.state.Previous = &previous
	p := &pending{Attempt: o.AttemptID, Before: h.state.Installed, After: installed{Version: o.Release.Version, SHA256: o.TargetDigest}, Phase: "switched", BootID: "boot", StartAfter: 10}
	h.state.Pending = p
	h.state.Consumed[o.AttemptID] = true
	h.digest = func(string) (string, error) { return o.TargetDigest, nil }
	h.clock = func() (string, uint64, error) { return "boot", 20, nil }
	h.start = func() {}
	h.readiness = func(context.Context, string, *pending) (bool, error) { return true, nil }
	removed := false
	h.remove = func(string) error { removed = true; return nil }
	h.persist = func(s diskState) error {
		if s.Pending == nil {
			return errors.New("disk failure")
		}
		return nil
	}
	h.resolvePending()
	if removed || h.state.Previous == nil || *h.state.Previous != previous || h.state.Pending == nil {
		t.Fatal("failed commit lost old rollback predecessor")
	}
}

func TestOfferRequiresForwardVersionUnlessExplicitRollback(t *testing.T) {
	h, _, o := testHost(t)
	for _, version := range []string{"v0.9.0", "v1.0.0"} {
		o.Release.Version = version
		if err := validateOffer(o, h.state); err == nil {
			t.Fatalf("accepted non-forward version %s", version)
		}
	}
	o.Rollback = true
	h.state.Previous = &installed{Version: o.Release.Version, SHA256: o.TargetDigest}
	if err := validateOffer(o, h.state); err != nil {
		t.Fatalf("explicit predecessor rollback rejected: %v", err)
	}
}

func TestRetiredPermitDoesNotReadLiveAuthority(t *testing.T) {
	h, key, o := testHost(t)
	h.authority = func(context.Context, au.Permit) error { t.Fatal("reconciliation consulted live authority"); return nil }
	p := au.SignPermit(key, au.Permit{Offer: o, InstanceID: "old-instance", SessionID: "old-session", ProducerID: "old-producer", HostKey: h.public, ExpiresAt: time.Now().Add(-time.Hour).Unix(), ReconcileOnly: true})
	r := h.response(au.HostRequest{Challenge: "retire", Offer: &o, Permit: &p})
	if r.Body.State != "not_started" || !h.state.Consumed[o.AttemptID] {
		data, _ := json.Marshal(r.Body)
		t.Fatalf("historical reconciliation: %s", data)
	}
}
