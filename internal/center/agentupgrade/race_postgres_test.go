package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func TestAgentUpgradePostgresActionPermitRace(t *testing.T) {
	ctx := context.Background()
	db := upgradeTestDB(t)
	_, centerKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	release := au.Release{Version: "v1.2.4", Revision: au.SyncRevision, QueueFormat: au.QueueFormat, Compatibility: au.Compatibility, MinUpdater: 1, ManifestSHA256: strings.Repeat("e", 64), Assets: map[string]au.Asset{"amd64": {SHA256: strings.Repeat("a", 64), Size: 100}, "arm64": {SHA256: strings.Repeat("b", 64), Size: 100}}}
	s := &Service{db: db, key: centerKey, now: func() time.Time { return time.Now().UTC() }, loadRelease: func(context.Context, string) (au.Release, error) { return release, nil }}
	for _, action := range []string{"pause", "cancel"} {
		t.Run(action, func(t *testing.T) {
			instance := "race-" + action
			session := "session-" + instance
			_, hostKey, e := ed25519.GenerateKey(rand.Reader)
			if e != nil {
				t.Fatal(e)
			}
			public := base64.RawURLEncoding.EncodeToString(hostKey.Public().(ed25519.PublicKey))
			now := time.Now().UTC()
			sign := func(seq int64, state, attempt string) au.SignedHostReport {
				return au.SignHostReport(hostKey, au.HostReport{Challenge: au.LiveChallenge(session, "producer", seq), PublicKey: public, Arch: "amd64", Version: "v1.2.3", Digest: strings.Repeat("c", 64), AttemptID: attempt, State: state, UpdaterRevision: 1})
			}
			report := sign(1, "idle", "")
			body, e := json.Marshal(report)
			if e != nil {
				t.Fatal(e)
			}
			for _, seed := range []struct {
				sql  string
				args []any
			}{
				{`insert into vps_assets values($1,'active')`, []any{"vps-" + instance}},
				{`insert into monitoring_instances values($1,$1,$2,'已接入','启用','已绑定',$3)`, []any{instance, "vps-" + instance, now}},
				{`insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability) values($1,$2,'full')`, []any{session, instance}},
				{`insert into agent_upgrade_hosts(instance_id,public_key,last_report,last_report_at,last_session_id,last_producer_id,last_live_sequence,created_at,updated_at) values($1,$2,$3,$4,$5,'producer',1,$4,$4)`, []any{instance, public, body, now, session}},
			} {
				if _, e = db.Exec(ctx, seed.sql, seed.args...); e != nil {
					t.Fatal(e)
				}
			}
			selection := Selection{InstanceIDs: []string{instance}, Version: release.Version}
			preview, e := s.Preview(ctx, selection)
			if e != nil {
				t.Fatal(e)
			}
			batch, e := s.Create(ctx, CreateInput{Selection: selection, PreviewDigest: preview.Digest}, "race-create-"+action, "admin")
			if e != nil {
				t.Fatal(e)
			}
			exchange := func(seq int64, state, attempt string) (*au.SyncDirective, error) {
				tx, e := db.Begin(ctx)
				if e != nil {
					return nil, e
				}
				defer tx.Rollback(ctx)
				if e = graphLock(ctx, tx); e != nil {
					return nil, e
				}
				if _, e = tx.Exec(ctx, `select monitoring_instance_id from monitoring_instances where monitoring_instance_id=$1 for no key update`, instance); e != nil {
					return nil, e
				}
				r := sign(seq, state, attempt)
				directive, e := s.Exchange(ctx, tx, SyncInput{InstanceID: instance, SessionID: session, ProducerID: "producer", LiveSequence: seq, FreshLive: true, Eligible: true, Report: &r})
				if e != nil {
					return nil, e
				}
				if e = tx.Commit(ctx); e != nil {
					return nil, e
				}
				return directive, nil
			}
			offer, e := exchange(2, "idle", "")
			if e != nil || offer == nil || offer.Offer == nil {
				t.Fatalf("offer: %+v %v", offer, e)
			}
			batch, e = s.Get(ctx, batch.ID)
			if e != nil {
				t.Fatal(e)
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			var directive *au.SyncDirective
			var exchangeErr, actionErr error
			go func() { defer wg.Done(); <-start; directive, exchangeErr = exchange(3, "ready", offer.Offer.AttemptID) }()
			go func() {
				defer wg.Done()
				<-start
				reason := ""
				if action == "cancel" {
					reason = "operator cancelled"
				}
				_, actionErr = s.Act(ctx, batch.ID, Action{Action: action, Revision: batch.Revision, Reason: reason}, "race-action-"+action, "admin")
			}()
			close(start)
			wg.Wait()
			if exchangeErr != nil {
				t.Fatal(exchangeErr)
			}
			issued := directive != nil && directive.Permit != nil && !directive.Permit.Body.ReconcileOnly
			if actionErr == nil && issued {
				t.Fatal("an activation permit was issued after the action succeeded")
			}
			if actionErr != nil && !errors.Is(actionErr, ErrConflict) {
				t.Fatal(actionErr)
			}
			current, e := s.Get(ctx, batch.ID)
			if e != nil {
				t.Fatal(e)
			}
			if issued {
				if !errors.Is(actionErr, ErrConflict) || current.Targets[0].State != "issued" {
					t.Fatalf("issuance winner lost: %+v %v", current, actionErr)
				}
				reason := ""
				if action == "cancel" {
					reason = "operator cancelled"
				}
				current, e = s.Act(ctx, batch.ID, Action{Action: action, Revision: current.Revision, Reason: reason}, "race-retry-"+action, "admin")
				if e != nil || current.Targets[0].State != "issued" {
					t.Fatalf("action lost issued permit: %+v %v", current, e)
				}
			} else if actionErr != nil {
				t.Fatalf("neither transaction succeeded: %v", actionErr)
			}
			if current.State != map[string]string{"pause": "paused", "cancel": "cancelled"}[action] {
				t.Fatal(fmt.Sprintf("action state: %s", current.State))
			}
		})
	}
}
