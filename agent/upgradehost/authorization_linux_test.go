//go:build linux

package upgradehost

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func testHost(t *testing.T) (*host, ed25519.PrivateKey, au.Offer) {
	t.Helper()
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	center, centerKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldDigest := strings.Repeat("a", 64)
	newDigest := strings.Repeat("b", 64)
	asset := au.Asset{SHA256: newDigest, Size: 123}
	o := au.Offer{AttemptID: "upa_0123456789abcdef", SourceVersion: "v1.0.0", SourceDigest: oldDigest, TargetDigest: newDigest, Release: au.Release{Version: "v1.0.1", Revision: au.SyncRevision, QueueFormat: au.QueueFormat, Compatibility: au.Compatibility, MinUpdater: au.UpdaterRevision, ManifestSHA256: strings.Repeat("c", 64), Assets: map[string]au.Asset{"amd64": asset, "arm64": asset}}}
	h := newHost(config{CenterKey: base64.RawURLEncoding.EncodeToString(center), HostPrivateKey: base64.RawURLEncoding.EncodeToString(hostKey)}, diskState{Installed: installed{Version: o.SourceVersion, SHA256: oldDigest}, Consumed: map[string]bool{}})
	h.persist = func(diskState) error { return nil }
	h.ready = true
	h.confirmPID = func(context.Context, string) error { return nil }
	return h, centerKey, o
}

func TestOfferRejectsUnverifiedRollbackAndConsumedAttempt(t *testing.T) {
	h, _, o := testHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("unsupported architecture")
	}
	if err := validateOffer(o, h.state); err != nil {
		t.Fatal(err)
	}
	o.Release.MinUpdater = au.SourceUpdaterRevision
	if err := validateOffer(o, h.state); err != nil {
		t.Fatal(err)
	}
	o.Release.MinUpdater = au.SourceUpdaterRevision + 1
	if err := validateOffer(o, h.state); err == nil {
		t.Fatal("offer requiring a newer updater was accepted")
	}
	o.Release.MinUpdater = au.UpdaterRevision
	o.Rollback = true
	if err := validateOffer(o, h.state); err == nil {
		t.Fatal("rollback accepted without verified previous binary")
	}
	h.state.Previous = &installed{Version: o.Release.Version, SHA256: o.TargetDigest}
	if err := validateOffer(o, h.state); err != nil {
		t.Fatal(err)
	}
	h.state.Consumed[o.AttemptID] = true
	if err := validateOffer(o, h.state); err == nil {
		t.Fatal("consumed attempt accepted")
	}
}

func TestInvalidPermitProducesChallengeBoundSignedRejection(t *testing.T) {
	h, centerKey, o := testHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("unsupported architecture")
	}
	p := au.SignPermit(centerKey, au.Permit{Offer: o, InstanceID: "i", SessionID: "s", ProducerID: "p", HostKey: h.public, ExpiresAt: time.Now().Add(-time.Second).Unix()})
	report := h.response(au.HostRequest{Challenge: "challenge-1", Offer: &o, Permit: &p})
	pub, _ := base64.RawURLEncoding.DecodeString(h.public)
	if !au.VerifyHostReport(ed25519.PublicKey(pub), report) || report.Body.Challenge != "challenge-1" || report.Body.State != "not_started" || report.Body.AttemptID != o.AttemptID {
		t.Fatalf("unexpected report: %+v", report.Body)
	}
	if h.work || h.state.Pending != nil || !h.state.Consumed[o.AttemptID] {
		t.Fatal("expired permit was not durably consumed")
	}
	p = au.SignPermit(centerKey, au.Permit{Offer: o, InstanceID: "i", SessionID: "s", ProducerID: "p", HostKey: h.public, ExpiresAt: time.Now().Add(time.Minute).Unix()})
	h.lastProof = time.Time{}
	report = h.response(au.HostRequest{Challenge: "challenge-2", Offer: &o, Permit: &p})
	if report.Body.State != "not_started" || h.work {
		t.Fatal("later valid permit reopened expired attempt")
	}
}

func TestPersistenceFailureCannotProveRejection(t *testing.T) {
	h, centerKey, o := testHost(t)
	h.persist = func(diskState) error { return errors.New("disk failure") }
	p := au.SignPermit(centerKey, au.Permit{Offer: o, InstanceID: "i", SessionID: "s", ProducerID: "p", HostKey: h.public, ExpiresAt: time.Now().Add(-time.Second).Unix()})
	report := h.response(au.HostRequest{Challenge: "challenge", Offer: &o, Permit: &p})
	if report.Body.State != "recovery_blocked" || !h.poisoned {
		t.Fatalf("persistence failure produced %q", report.Body.State)
	}
}

func TestUnauthenticatedInputDoesNotConsumeAttempt(t *testing.T) {
	h, centerKey, o := testHost(t)
	writes := 0
	h.persist = func(diskState) error { writes++; return nil }
	p := au.SignPermit(centerKey, au.Permit{Offer: o, InstanceID: "i", SessionID: "s", ProducerID: "p", HostKey: h.public, ExpiresAt: time.Now().Add(time.Minute).Unix()})
	p.Body.ExpiresAt++
	r := h.response(au.HostRequest{Challenge: "one", Offer: &o, Permit: &p})
	if r.Body.State != "recovery_blocked" || writes != 0 || len(h.state.Consumed) != 0 || h.work {
		t.Fatal("invalid signature mutated durable state")
	}
	o.SourceDigest = "bad"
	r = h.response(au.HostRequest{Challenge: "two", Offer: &o})
	if r.Body.State != "recovery_blocked" || writes != 0 || len(h.state.Consumed) != 0 || h.work {
		t.Fatal("invalid unsigned offer mutated durable state")
	}
}

func TestReconciliationRetiresPreparedAttemptWithoutActivation(t *testing.T) {
	h, centerKey, o := testHost(t)
	h.prepared = &o
	body := au.Permit{Offer: o, InstanceID: "i", SessionID: "s", ProducerID: "p", HostKey: h.public, ExpiresAt: time.Now().Add(time.Minute).Unix()}
	activation := au.SignPermit(centerKey, body)
	forged := activation
	forged.Body.ReconcileOnly = true
	report := h.response(au.HostRequest{Challenge: "forged", Offer: &o, Permit: &forged})
	if report.Body.State != "recovery_blocked" || len(h.state.Consumed) != 0 || h.work {
		t.Fatal("forged reconciliation was accepted")
	}
	body.ReconcileOnly = true
	reconciliation := au.SignPermit(centerKey, body)
	report = h.response(au.HostRequest{Challenge: "retire", Offer: &o, Permit: &reconciliation})
	if report.Body.State != "not_started" || !h.state.Consumed[o.AttemptID] || h.work || h.prepared != nil {
		t.Fatal("reconciliation did not retire prepared attempt")
	}
	h.lastProof = time.Time{}
	report = h.response(au.HostRequest{Challenge: "late", Offer: &o, Permit: &activation})
	if report.Body.State != "not_started" || h.work {
		t.Fatal("old activation permit reopened retired attempt")
	}
}

func TestManagedPermitUsesCurrentHTTPSKey(t *testing.T) {
	h, oldKey, o := testHost(t)
	newPublic, newKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prefix/api/agent/upgrade-key" {
			http.NotFound(w, r)
			return
		}
		if !h.mu.TryLock() {
			t.Error("network lookup held state mutex")
		} else {
			h.mu.Unlock()
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"center_public_key": base64.RawURLEncoding.EncodeToString(newPublic)})
	}))
	defer server.Close()
	h.cfg.CenterOrigin = server.URL + "/prefix"
	h.centerClient = server.Client()
	h.centerClient.CheckRedirect = setupClient().CheckRedirect
	body := au.Permit{Offer: o, InstanceID: "i", SessionID: "s", ProducerID: "p", HostKey: h.public, ExpiresAt: time.Now().Add(time.Minute).Unix(), ReconcileOnly: true}
	oldPermit := au.SignPermit(oldKey, body)
	report := h.response(au.HostRequest{Challenge: "old", Offer: &o, Permit: &oldPermit})
	if report.Body.State != "recovery_blocked" || h.state.Consumed[o.AttemptID] {
		t.Fatal("retired Center key accepted")
	}
	newPermit := au.SignPermit(newKey, body)
	report = h.response(au.HostRequest{Challenge: "new", Offer: &o, Permit: &newPermit})
	if report.Body.State != "not_started" || !h.state.Consumed[o.AttemptID] {
		t.Fatal("current Center key rejected")
	}
}

func TestManagedPermitRetriesTransientKeyLookup(t *testing.T) {
	h, centerKey, o := testHost(t)
	centerPublic := centerKey.Public().(ed25519.PublicKey)
	var available atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !available.Load() {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"center_public_key": base64.RawURLEncoding.EncodeToString(centerPublic)})
	}))
	defer server.Close()
	h.cfg.CenterOrigin = server.URL
	h.centerClient = server.Client()
	h.prepared = &o
	permit := au.SignPermit(centerKey, au.Permit{Offer: o, InstanceID: "i", SessionID: "s", ProducerID: "p", HostKey: h.public, ExpiresAt: time.Now().Add(time.Minute).Unix(), ReconcileOnly: true})
	report := h.response(au.HostRequest{Challenge: "unavailable", Offer: &o, Permit: &permit})
	pub, _ := base64.RawURLEncoding.DecodeString(h.public)
	if !au.VerifyHostReport(ed25519.PublicKey(pub), report) || report.Body.Challenge != "unavailable" || report.Body.State != "running" || report.Body.AttemptID != o.AttemptID {
		t.Fatalf("unexpected transient report: %+v", report.Body)
	}
	if h.prepared == nil || h.work || h.state.Pending != nil || h.state.Consumed[o.AttemptID] {
		t.Fatal("transient lookup changed prepared attempt")
	}
	available.Store(true)
	report = h.response(au.HostRequest{Challenge: "retry", Offer: &o, Permit: &permit})
	if report.Body.State != "not_started" || !h.state.Consumed[o.AttemptID] {
		t.Fatalf("verified retry did not reconcile attempt: %+v", report.Body)
	}
}

func TestPendingRecoveryContinuesWhenKeyLookupFails(t *testing.T) {
	h, centerKey, o := testHost(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	h.cfg.CenterOrigin = server.URL
	h.centerClient = server.Client()
	h.state.Consumed[o.AttemptID] = true
	h.state.Pending = &pending{Attempt: o.AttemptID, Before: h.state.Installed, After: installed{Version: o.Release.Version, SHA256: o.TargetDigest}, Phase: "backup"}
	called := make(chan struct{}, 1)
	h.digest = func(string) (string, error) { called <- struct{}{}; return o.SourceDigest, nil }
	permit := au.SignPermit(centerKey, au.Permit{Offer: o, InstanceID: "i", SessionID: "s", ProducerID: "p", HostKey: h.public, ExpiresAt: time.Now().Add(time.Minute).Unix()})
	report := h.response(au.HostRequest{Challenge: "pending", Offer: &o, Permit: &permit})
	if report.Body.State != "running" || report.Body.AttemptID != o.AttemptID {
		t.Fatalf("pending activation reported incorrectly: %+v", report.Body)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("durable recovery did not progress")
	}
}
