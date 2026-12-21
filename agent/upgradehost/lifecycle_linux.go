//go:build linux

package upgradehost

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"runtime"
	"sync"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

type host struct {
	mu           sync.Mutex
	cfg          config
	state        diskState
	public       string
	private      ed25519.PrivateKey
	center       ed25519.PublicKey
	centerClient *http.Client
	work         bool
	prepared     *au.Offer
	ready        bool
	report       au.HostReport
	poisoned     bool
	persist      func(diskState) error
	lastProof    time.Time
	retryAfter   time.Time
	confirmPID   func(context.Context, string) error
	authority    func(context.Context, au.Permit) error
	copyImage    func(string, string, string) error
	stop         func(context.Context) error
	start        func()
	digest       func(string) (string, error)
	readiness    func(context.Context, string, *pending) (bool, error)
	clock        func() (string, uint64, error)
	remove       func(string) error
	startSource  func(context.Context) error
	retrySource  func(func())
	now          func() time.Time
}

func newHost(c config, s diskState) *host {
	priv, _ := base64.RawURLEncoding.DecodeString(c.HostPrivateKey)
	center, _ := base64.RawURLEncoding.DecodeString(c.CenterKey)
	h := &host{cfg: c, state: s, private: ed25519.PrivateKey(priv), center: ed25519.PublicKey(center), public: base64.RawURLEncoding.EncodeToString(ed25519.PrivateKey(priv).Public().(ed25519.PublicKey))}
	h.centerClient = setupClient()
	h.persist = func(s diskState) error { return writeJSON(statePath, s) }
	h.confirmPID = mainPIDReady
	h.authority = localAuthority
	h.copyImage = copyBinary
	h.stop = func(ctx context.Context) error { _, err := systemctl(ctx, "stop", "houfeng-agent.service"); return err }
	h.start = startAgent
	h.digest = digestFile
	h.readiness = verifyReady
	h.clock = activationClock
	h.remove = os.Remove
	h.startSource = func(ctx context.Context) error {
		_, err := systemctl(ctx, "start", "houfeng-agent.service")
		return err
	}
	h.retrySource = func(retry func()) { time.AfterFunc(10*time.Second, retry) }
	h.now = time.Now
	if len(s.Last) > 0 {
		_ = json.Unmarshal(s.Last, &h.report)
	}
	if h.report.State == "ready" || h.report.State == "running" {
		h.report = au.HostReport{State: "idle"}
	}
	if h.report.State == "" {
		h.report.State = "idle"
	}
	return h
}

func (h *host) base() au.HostReport {
	return au.HostReport{PublicKey: h.public, Arch: runtime.GOARCH, Version: h.state.Installed.Version, Digest: h.state.Installed.SHA256, UpdaterRevision: au.SourceUpdaterRevision}
}

func (h *host) storeReport(r au.HostReport) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	h.state.Last = b
	if err = h.persist(h.state); err != nil {
		h.poisoned = true
		return err
	}
	h.report = r
	return nil
}

const maxConsumedAttempts = 65536

// Only an authenticated Center permit can create a terminal attempt record.
func (h *host) terminal(attempt, state, reason string) au.HostReport {
	r := h.base()
	r.AttemptID = attempt
	r.State = state
	r.Reason = reason
	if !attemptPattern.MatchString(attempt) || (!h.state.Consumed[attempt] && len(h.state.Consumed) >= maxConsumedAttempts) {
		r.State = "recovery_blocked"
		r.Reason = "attempt journal unavailable"
		return r
	}
	h.state.Consumed[attempt] = true
	if err := h.storeReport(r); err != nil {
		r.State = "recovery_blocked"
		r.Reason = "cannot persist terminal result"
	}
	return r
}

func (h *host) response(req au.HostRequest) au.SignedHostReport {
	center := h.center
	keyUnavailable := false
	if req.Permit != nil && h.cfg.CenterOrigin != "" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		key, err := fetchCenterKey(ctx, h.centerClient, h.cfg.CenterOrigin)
		cancel()
		center = nil
		if err != nil {
			keyUnavailable = true
		} else {
			center, _ = base64.RawURLEncoding.DecodeString(key)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.poisoned {
		r := h.base()
		r.State = "recovery_blocked"
		r.Reason = "durable state unavailable"
		r.Challenge = req.Challenge
		return au.SignHostReport(h.private, r)
	}
	r := h.base()
	r.State = h.report.State
	r.AttemptID = h.report.AttemptID
	r.Reason = h.report.Reason
	if req.Offer == nil && h.state.Pending == nil {
		var durable au.HostReport
		_ = json.Unmarshal(h.state.Last, &durable)
		switch durable.State {
		case "idle", "committed", "rolled_back", "not_started", "rejected":
			r.State, r.AttemptID, r.Reason = durable.State, durable.AttemptID, durable.Reason
		default:
			r.State, r.AttemptID, r.Reason = "idle", "", ""
		}
	}
	if h.state.Pending != nil {
		r.AttemptID = h.state.Pending.Attempt
		if h.report.State == "recovery_blocked" && h.report.AttemptID == r.AttemptID {
			r.State = "recovery_blocked"
			r.Reason = h.report.Reason
		} else {
			r.State = "running"
			r.Reason = ""
		}
		if !h.work {
			h.work = true
			go h.resolvePending()
		}
	}
	if req.Offer != nil {
		o := *req.Offer
		if h.state.Pending != nil {
			r.AttemptID = h.state.Pending.Attempt
		} else if h.work {
			r.State = "running"
			if h.prepared != nil {
				r.AttemptID = h.prepared.AttemptID
			}
			r.Reason = ""
		} else if h.state.Consumed[o.AttemptID] {
			if h.report.AttemptID != o.AttemptID {
				r.State = "recovery_blocked"
				r.AttemptID = o.AttemptID
				r.Reason = "consumed attempt outcome unavailable"
			}
		} else {
			r.AttemptID = o.AttemptID
			var permit *au.SignedPermit
			if req.Permit != nil {
				p := req.Permit
				if keyUnavailable {
					r.State = "running"
					r.Reason = "Center key temporarily unavailable"
				} else if !au.VerifyPermit(center, *p) || !reflect.DeepEqual(p.Body.Offer, o) || p.Body.HostKey != h.public || p.Body.InstanceID == "" || p.Body.SessionID == "" || p.Body.ProducerID == "" {
					r.State = "recovery_blocked"
					r.Reason = "unauthenticated permit"
				} else {
					permit = p
				}
			}
			if req.Permit != nil && permit == nil {
				// Invalid local input cannot consume a Center attempt.
			} else if permit != nil && permit.Body.ReconcileOnly {
				h.prepared = nil
				r = h.terminal(o.AttemptID, "not_started", "attempt retired by Center")
			} else if permit != nil && permit.Body.ExpiresAt <= time.Now().Unix() {
				r = h.terminal(o.AttemptID, "not_started", "permit expired before activation")
			} else if permit != nil && permit.Body.ExpiresAt > time.Now().Add(10*time.Minute).Unix() {
				r = h.terminal(o.AttemptID, "rejected", "permit lifetime exceeds limit")
			} else if err := validateOffer(o, h.state); err != nil {
				if permit != nil {
					r = h.terminal(o.AttemptID, "rejected", err.Error())
				} else {
					r.State = "recovery_blocked"
					r.Reason = "invalid offer"
				}
			} else if len(h.state.Consumed) >= maxConsumedAttempts {
				r.State = "recovery_blocked"
				r.Reason = "attempt journal full"
			} else if h.prepared != nil && reflect.DeepEqual(*h.prepared, o) {
				if permit == nil {
					r.State = "ready"
					r.Reason = h.report.Reason
				} else {
					h.work = true
					h.ready = false
					r.State = "running"
					r.Reason = ""
					go h.activate(o, permit.Body)
				}
			} else if time.Now().Before(h.retryAfter) && h.report.AttemptID == o.AttemptID {
				r.State = "recovery_blocked"
				r.Reason = "release preparation temporarily unavailable"
			} else {
				h.startPrepare(o)
				r.State = "running"
				r.Reason = ""
			}
		}
	}
	if r.State == "idle" || r.State == "ready" || r.State == "committed" || r.State == "rolled_back" || r.State == "not_started" || r.State == "rejected" {
		if h.ready && time.Since(h.lastProof) < time.Second {
			r.State = "running"
			r.Reason = "proof rate limited"
		} else if h.ready {
			h.lastProof = time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := h.confirmPID(ctx, h.state.Installed.SHA256)
			cancel()
			if err != nil {
				h.ready = false
			}
		}
		if !h.ready {
			r.State = "running"
			r.Reason = "local readiness pending"
			if !h.work {
				h.work = true
				go h.checkInstalled()
			}
		}
		if h.ready && r.State != "running" {
			if previous := h.state.Previous; previous != nil && digestPattern.MatchString(previous.SHA256) {
				if actual, err := h.digest(imagePath(previous.SHA256)); err == nil && actual == previous.SHA256 {
					r.PreviousVersion, r.PreviousDigest = previous.Version, previous.SHA256
				}
			}
		}
	}
	r.Challenge = req.Challenge
	return au.SignHostReport(h.private, r)
}

func (h *host) startPrepare(o au.Offer) {
	h.work = true
	h.prepared = &o
	snapshot := h.state
	go func() {
		// Allow separate cold metadata and binary fills, bounded across retries.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var source string
		err := validateOffer(o, snapshot)
		if err == nil {
			var policy au.ReleaseSource
			var center string
			policy, center, err = resolveOfferSource(ctx, h.cfg, o, h.private, h.public, h.centerClient, agentCenterOrigin, readLocalAuthority, func() (au.ReleaseSource, error) {
				return readReleaseSource(releaseSourcePath)
			})
			if err == nil {
				source, err = prepare(ctx, h.cfg, snapshot, o, policy, center)
			}
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		h.work = false
		if err != nil {
			h.prepared = nil
			h.retryAfter = time.Now().Add(10 * time.Second)
			h.report = h.base()
			h.report.AttemptID = o.AttemptID
			h.report.State = "recovery_blocked"
			h.report.Reason = "release preparation temporarily unavailable"
			return
		}
		h.prepared = &o
		h.report = h.base()
		h.report.AttemptID = o.AttemptID
		h.report.State = "ready"
		h.report.Reason = "source:" + source
		h.retryAfter = time.Time{}
	}()
}

func (h *host) activate(o au.Offer, permit au.Permit) {
	expires := permit.ExpiresAt
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	err := h.authority(ctx, permit)
	cancel()
	if err != nil {
		h.mu.Lock()
		h.terminal(o.AttemptID, "not_started", "local authority mismatch")
		h.work = false
		h.prepared = nil
		h.mu.Unlock()
		return
	}
	h.mu.Lock()
	if err := validateOffer(o, h.state); err != nil {
		h.terminal(o.AttemptID, "rejected", err.Error())
		h.work = false
		h.prepared = nil
		h.mu.Unlock()
		return
	}
	if h.now().Unix() >= expires {
		h.terminal(o.AttemptID, "not_started", "permit expired before activation")
		h.work = false
		h.prepared = nil
		h.mu.Unlock()
		return
	}
	encoded, _ := json.Marshal(o)
	before := h.state.Installed
	h.state.Consumed[o.AttemptID] = true
	h.state.Pending = &pending{Attempt: o.AttemptID, Before: before, After: installed{Version: o.Release.Version, SHA256: o.TargetDigest}, Offer: encoded, Phase: "backup", ExpiresAt: expires}
	if err := h.persist(h.state); err != nil {
		h.poisoned = true
		h.work = false
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	if err := h.copyImage(agentPath, imagePath(before.SHA256), before.SHA256); err != nil {
		h.block("backup failed")
		return
	}
	h.mu.Lock()
	h.state.Pending.Phase = "switching"
	err = h.persist(h.state)
	if err != nil {
		h.poisoned = true
	}
	h.mu.Unlock()
	if err != nil {
		h.block("persisting switch failed")
		return
	}
	if h.now().Unix() >= expires {
		h.finishNotStarted("permit expired before activation", false)
		return
	}
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
	err = h.stop(ctx)
	cancel()
	if err != nil {
		h.reinstateSource("service stop indeterminate")
		return
	}
	if h.now().Unix() >= expires {
		h.reinstateSource("permit expired before activation")
		return
	}
	ctx, cancel = context.WithTimeout(context.Background(), 15*time.Second)
	err = h.authority(ctx, permit)
	cancel()
	if err != nil || h.now().Unix() >= expires {
		h.reinstateSource("local authority changed before activation")
		return
	}
	if err = h.copyImage(candidatePath, agentPath, o.TargetDigest); err != nil {
		h.block("binary switch indeterminate")
		h.start()
		return
	}
	boot, started, clockErr := h.clock()
	if clockErr != nil {
		h.block("startup clock unavailable")
		h.start()
		return
	}
	h.mu.Lock()
	h.state.Pending.Phase = "switched"
	h.state.Pending.BootID = boot
	h.state.Pending.StartAfter = started
	err = h.persist(h.state)
	if err != nil {
		h.poisoned = true
	}
	h.mu.Unlock()
	if err != nil {
		h.block("persisting switched state failed")
		h.start()
		return
	}
	// resolvePending schedules the target start after validating its durable marker.
	h.resolvePending()
}

func startAgent() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = systemctl(ctx, "--no-block", "start", "houfeng-agent.service")
}

func (h *host) finishNotStarted(reason string, ready bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.state.Pending
	if p == nil {
		return
	}
	h.state.Pending = nil
	h.prepared = nil
	r := h.base()
	r.AttemptID = p.Attempt
	r.State = "not_started"
	r.Reason = reason
	if h.storeReport(r) != nil {
		h.state.Pending = p
	} else {
		if ready {
			h.ready = true
		}
		if h.state.Previous == nil || h.state.Previous.SHA256 != p.Before.SHA256 {
			_ = h.remove(imagePath(p.Before.SHA256))
		}
	}
	h.work = false
}

func (h *host) block(reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.work = false
	h.ready = false
	r := h.base()
	r.State = "recovery_blocked"
	r.Reason = reason
	if h.state.Pending != nil {
		r.AttemptID = h.state.Pending.Attempt
	}
	_ = h.storeReport(r)
}

// reinstateSource persists the obligation until the fixed source service has
// completed its start job and passed a digest-bound local readiness check.
func (h *host) reinstateSource(reason string) {
	h.mu.Lock()
	p := h.state.Pending
	if p == nil {
		h.work = false
		h.mu.Unlock()
		return
	}
	if p.Phase != "source_restart" {
		p.Phase = "source_restart"
		p.RestartReason = reason
		if err := h.persist(h.state); err != nil {
			h.poisoned = true
			h.work = false
			h.mu.Unlock()
			return
		}
	}
	h.mu.Unlock()
	actual, err := h.digest(agentPath)
	if err != nil || actual != p.Before.SHA256 {
		h.block("source binary cannot be verified")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = h.startSource(ctx)
	cancel()
	if err != nil {
		h.block("source restart indeterminate")
		h.retrySource(h.resumeSource)
		return
	}
	ctx, cancel = context.WithTimeout(context.Background(), 40*time.Second)
	ready, err := h.readiness(ctx, p.Before.SHA256, nil)
	cancel()
	if err != nil || !ready {
		h.block("source readiness indeterminate")
		h.retrySource(h.resumeSource)
		return
	}
	h.finishNotStarted(p.RestartReason, true)
}

// recoveryAction distinguishes an unstarted attempt from one that may have
// switched, using only the durable phase and the currently installed digest.
func recoveryAction(p pending, actual string) string {
	switch p.Phase {
	case "backup":
		if actual == p.Before.SHA256 {
			return "not_started"
		}
	case "switching":
		if actual == p.Before.SHA256 {
			return "source_restart"
		}
		if actual == p.After.SHA256 {
			return "verify"
		}
	case "source_restart":
		if actual == p.Before.SHA256 {
			return "source_restart"
		}
	case "switched":
		if actual == p.After.SHA256 {
			return "verify"
		}
	case "rollback":
		if actual == p.Before.SHA256 || actual == p.After.SHA256 {
			return "rollback"
		}
	}
	return "blocked"
}

func (h *host) resolvePending() {
	h.mu.Lock()
	p := h.state.Pending
	h.mu.Unlock()
	if p == nil {
		h.mu.Lock()
		h.work = false
		h.mu.Unlock()
		return
	}
	actual, err := h.digest(agentPath)
	if err != nil {
		h.block("installed binary cannot be verified")
		return
	}
	action := recoveryAction(*p, actual)
	if action == "not_started" {
		h.finishNotStarted("activation did not switch the binary", false)
		return
	}
	if action == "source_restart" {
		h.reinstateSource("activation did not switch the binary")
		return
	}
	if action == "rollback" {
		if actual != p.Before.SHA256 {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			err = h.stop(ctx)
			cancel()
			if err != nil {
				h.block("service stop indeterminate during rollback")
				return
			}
			if err = h.copyImage(imagePath(p.Before.SHA256), agentPath, p.Before.SHA256); err != nil {
				h.block("rollback restore failed")
				return
			}
		}
		h.start()
		h.finishRollback(p)
		return
	}
	if action != "verify" {
		h.block("installed binary or recovery phase is inconsistent")
		return
	}
	boot, started, err := h.clock()
	if err != nil {
		h.block("startup clock unavailable")
		return
	}
	h.mu.Lock()
	if p.Phase != "switched" || p.BootID != boot || p.StartAfter == 0 {
		p.Phase, p.BootID, p.StartAfter = "switched", boot, started
		err = h.persist(h.state)
		if err != nil {
			h.poisoned = true
		}
	}
	h.mu.Unlock()
	if err != nil {
		h.block("persisting startup marker failed")
		return
	}
	h.start()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	ok, err := h.readiness(ctx, p.After.SHA256, p)
	cancel()
	if err != nil {
		h.block("target readiness indeterminate")
		return
	}
	if !ok {
		h.mu.Lock()
		h.state.Pending.Phase = "rollback"
		err = h.persist(h.state)
		if err != nil {
			h.poisoned = true
		}
		h.mu.Unlock()
		if err != nil {
			h.block("persisting rollback failed")
			return
		}
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		err = h.stop(ctx)
		cancel()
		if err != nil {
			h.block("service stop indeterminate during rollback")
			return
		}
		if err = h.copyImage(imagePath(p.Before.SHA256), agentPath, p.Before.SHA256); err != nil {
			h.block("rollback restore failed")
			return
		}
		h.start()
		h.finishRollback(p)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	oldPrevious := h.state.Previous
	h.state.Installed = p.After
	h.state.Previous = &p.Before
	h.state.Pending = nil
	r := h.base()
	r.AttemptID = p.Attempt
	r.State = "committed"
	if err = h.storeReport(r); err != nil {
		h.state.Installed = p.Before
		h.state.Pending = p
		h.state.Previous = oldPrevious
		h.ready = false
	} else {
		h.ready = true
		if oldPrevious != nil && oldPrevious.SHA256 != p.Before.SHA256 {
			_ = h.remove(imagePath(oldPrevious.SHA256))
		}
	}
	h.prepared = nil
	h.work = false
}

func (h *host) finishRollback(p *pending) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	ok, err := h.readiness(ctx, p.Before.SHA256, nil)
	cancel()
	if err != nil || !ok {
		h.block("restored agent readiness indeterminate")
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.Installed = p.Before
	h.state.Pending = nil
	r := h.base()
	r.AttemptID = p.Attempt
	r.State = "rolled_back"
	r.Reason = "target failed local check"
	if err = h.storeReport(r); err != nil {
		h.state.Pending = p
		h.ready = false
	} else {
		h.ready = true
		if h.state.Previous == nil || h.state.Previous.SHA256 != p.Before.SHA256 {
			_ = h.remove(imagePath(p.Before.SHA256))
		}
	}
	h.prepared = nil
	h.work = false
}

func (h *host) checkInstalled() {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	ok, err := h.readiness(ctx, h.state.Installed.SHA256, nil)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ready = err == nil && ok
	h.work = false
}

func (h *host) resume() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.work || h.poisoned {
		return
	}
	h.work = true
	if h.state.Pending != nil {
		go h.resolvePending()
	} else {
		go h.checkInstalled()
	}
}

func (h *host) resumeSource() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.work || h.poisoned || h.state.Pending == nil || h.state.Pending.Phase != "source_restart" {
		return
	}
	h.work = true
	go h.resolvePending()
}

func requireArch() error {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return fmt.Errorf("unsupported architecture %s", runtime.GOARCH)
	}
	return nil
}
