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
	"testing"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func TestSetupPostgresRetiredPinTransfer(t *testing.T) {
	ctx := context.Background()
	db := upgradeTestDB(t)
	_, err := db.Exec(ctx, `alter table monitoring_instances add column enrollment_token_issued_at timestamptz, add column enrollment_token_consumed_at timestamptz, add column enrollment_token_hash text;
		alter table monitoring_agent_sessions add column started_at timestamptz not null default now(), add column token_hash text not null default 'hash';
		create table agent_replay_states(session_id text primary key,producer_id uuid not null,live_sequence_high bigint not null)`)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	issued, consumed := now.Add(-time.Minute), now.Add(-30*time.Second)
	_, center, _ := ed25519.GenerateKey(rand.Reader)
	s := &Service{db: db, key: center, now: func() time.Time { return now }, verifySyncToken: func(hash, token string) bool { return hash == "hash" && token == "token" }}
	release := au.Release{Version: "v1.2.4", Revision: au.SyncRevision, QueueFormat: au.QueueFormat, Compatibility: au.Compatibility, MinUpdater: 1, Assets: map[string]au.Asset{"amd64": {SHA256: strings.Repeat("a", 64), Size: 100}}}
	for i, tc := range []struct {
		name string

		active, unrelated, busy, retrofit, priorSession, currentPin, stale bool
	}{
		{name: "transfer"},
		{name: "active predecessor", active: true},
		{name: "unrelated VPS", unrelated: true},
		{name: "unresolved target", busy: true},
		{name: "retrofit", retrofit: true},
		{name: "regenerated enrollment", priorSession: true},
		{name: "different current pin", currentPin: true},
		{name: "stale generation", stale: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			suffix := fmt.Sprint(i)
			vps, old, current, session := "vps"+suffix, "old"+suffix, "new"+suffix, "session"+suffix
			oldVPS, oldLife := vps, "已退役"
			if tc.unrelated {
				oldVPS = "other" + suffix
				if _, err := db.Exec(ctx, `insert into vps_assets values($1,'active')`, oldVPS); err != nil {
					t.Fatal(err)
				}
			}
			if tc.active {
				oldLife = "已接入"
			}
			_, host, _ := ed25519.GenerateKey(rand.Reader)
			pin := base64.RawURLEncoding.EncodeToString(host.Public().(ed25519.PublicKey))
			for _, q := range []struct {
				sql  string
				args []any
			}{
				{`insert into vps_assets values($1,'active')`, []any{vps}},
				{`insert into monitoring_instances(monitoring_instance_id,display_name,vps_id,lifecycle_status,monitoring_status,binding_status,last_trusted_online_at,enrollment_token_issued_at,enrollment_token_consumed_at,enrollment_token_hash) values($1,$1,$2,$3,'启用','已绑定',$4,$5,$6,'issuance')`, []any{old, oldVPS, oldLife, now, issued, consumed}},
				{`insert into monitoring_instances(monitoring_instance_id,display_name,vps_id,lifecycle_status,monitoring_status,binding_status,last_trusted_online_at,enrollment_token_issued_at,enrollment_token_consumed_at,enrollment_token_hash) values($1,$1,$2,'已接入','启用','已绑定',$3,$4,$5,'issuance')`, []any{current, vps, now, issued, consumed}},
				{`insert into agent_upgrade_hosts(instance_id,public_key,last_report,last_report_at,last_session_id,last_producer_id,last_live_sequence,created_at,updated_at) values($1,$2,'{"old":true}', $3,'old-session','old-producer',7,$3,$3)`, []any{old, pin, now}},
				{`insert into agent_upgrade_audit(batch_id,instance_id,actor,action,created_at) values('',$1,'admin','register_host',$2)`, []any{old, now}},
			} {
				if _, err := db.Exec(ctx, q.sql, q.args...); err != nil {
					t.Fatal(err)
				}
			}
			if tc.priorSession {
				if _, err := db.Exec(ctx, `insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability,ended_at) values($1,$2,'evidence_only',now())`, "prior"+suffix, current); err != nil {
					t.Fatal(err)
				}
			}
			if tc.currentPin {
				_, other, _ := ed25519.GenerateKey(rand.Reader)
				if _, err := db.Exec(ctx, `insert into agent_upgrade_hosts(instance_id,public_key,created_at,updated_at) values($1,$2,$3,$3)`, current, base64.RawURLEncoding.EncodeToString(other.Public().(ed25519.PublicKey)), now); err != nil {
					t.Fatal(err)
				}
			}
			grant, _, err := s.EnrollmentGrant(ctx, current, "admin", issued, "issuance")
			if err != nil {
				t.Fatal(err)
			}
			var staleGrant string
			if tc.priorSession {
				staleGrant = grant
				reissued := issued.Add(15 * time.Second)
				if _, err := db.Exec(ctx, `update monitoring_instances set enrollment_token_issued_at=$2,enrollment_token_hash='new-issuance' where monitoring_instance_id=$1`, current, reissued); err != nil {
					t.Fatal(err)
				}
				grant, _, err = s.EnrollmentGrant(ctx, current, "admin", reissued, "new-issuance")
				if err != nil {
					t.Fatal(err)
				}
			}
			binding := au.LocalAuthority{InstanceID: current, SessionID: session, ProducerID: "11111111-1111-4111-8111-111111111111"}
			if _, err := db.Exec(ctx, `insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability,started_at) values($1,$2,'full',$3)`, session, current, consumed); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `insert into agent_replay_states values($1,'11111111-1111-4111-8111-111111111111',1)`, session); err != nil {
				t.Fatal(err)
			}
			if tc.retrofit {
				grant, err = s.signGrant(setupGrant{Instance: current, Actor: "admin", Session: session, Producer: binding.ProducerID, Expires: now.Add(time.Minute)})
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.stale {
				if _, err := db.Exec(ctx, `insert into agent_upgrade_audit(batch_id,instance_id,actor,action,created_at) values('',$1,'admin','register_host',$2)`, current, now); err != nil {
					t.Fatal(err)
				}
			}
			batch, target := "batch"+suffix, "target"+suffix
			state := "succeeded"
			if tc.busy {
				state = "uncertain"
			}
			if _, err := db.Exec(ctx, `insert into agent_upgrade_batches(batch_id,idempotency_key,request_digest,preview_digest,release,state,canary_count,wave_size,created_by,created_at,updated_at) values($1,$1,'d','p','{}','succeeded',1,1,'admin',$2,$2)`, batch, now); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `insert into agent_upgrade_targets(target_id,batch_id,instance_id,vps_id,host_public_key,wave,state,snapshot,created_at,updated_at) values($1,$2,$3,$4,$5,1,$6,'{"signed":"snapshot"}',$7,$7)`, target, batch, old, oldVPS, pin, state, now); err != nil {
				t.Fatal(err)
			}
			if tc.priorSession {
				if err = s.ClaimSetup(ctx, staleGrant, binding, "token", setupProof(host, staleGrant, binding)); !errors.Is(err, ErrConflict) {
					t.Fatalf("stale enrollment grant: %v", err)
				}
			}
			proof := setupProof(host, grant, binding)
			err = s.ClaimSetup(ctx, grant, binding, "token", proof)
			if tc.name != "transfer" && !tc.priorSession {
				if !errors.Is(err, ErrConflict) {
					t.Fatalf("claim = %v, want conflict", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = s.ClaimSetup(ctx, grant, binding, "token", proof); err != nil {
				t.Fatalf("replay: %v", err)
			}
			var newPin, savedPin, savedSnapshot string
			var cleared bool
			if err = db.QueryRow(ctx, `select public_key,last_report is null and last_report_at is null and last_session_id='' and last_producer_id='' and last_live_sequence=0 from agent_upgrade_hosts where instance_id=$1`, current).Scan(&newPin, &cleared); err != nil {
				t.Fatal(err)
			}
			if err = db.QueryRow(ctx, `select host_public_key,snapshot->>'signed' from agent_upgrade_targets where target_id=$1`, target).Scan(&savedPin, &savedSnapshot); err != nil {
				t.Fatal(err)
			}
			if newPin != pin || !cleared || savedPin != pin || savedSnapshot != "snapshot" {
				t.Fatal("pin, report, or historical snapshot changed incorrectly")
			}
			var auditOld, auditNew int
			if err = db.QueryRow(ctx, `select (select count(*) from agent_upgrade_audit where instance_id=$1),(select count(*) from agent_upgrade_audit where instance_id=$2)`, old, current).Scan(&auditOld, &auditNew); err != nil || auditOld != 2 || auditNew != 1 {
				t.Fatalf("audits %d %d: %v", auditOld, auditNew, err)
			}
			report := au.SignHostReport(host, au.HostReport{Challenge: au.LiveChallenge(session, binding.ProducerID, 1), PublicKey: pin, Arch: "amd64", Version: "v1.2.3", Digest: strings.Repeat("c", 64), State: "idle", UpdaterRevision: 1})
			tx, err := db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.Exchange(ctx, tx, SyncInput{InstanceID: current, SessionID: session, ProducerID: binding.ProducerID, LiveSequence: 1, FreshLive: true, Report: &report}); err != nil {
				t.Fatal(err)
			}
			if err = tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			p, _, err := s.preview(ctx, db, Selection{InstanceIDs: []string{current}, WaveSize: 1}, release)
			if err != nil || len(p.Targets) != 1 || !p.Targets[0].Eligible {
				data, _ := json.Marshal(p)
				t.Fatalf("fleet eligibility %s: %v", data, err)
			}
		})
	}
}
