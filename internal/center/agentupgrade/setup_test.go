package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func TestDefaultSigningAndLegacyPinContinuity(t *testing.T) {
	root := []byte("0123456789abcdef0123456789abcdef")
	a, err := New(nil, "", "", root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(nil, "", "", root)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(nil, "", "", []byte("1123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	if a.PublicKey() == "" || a.PublicKey() != b.PublicKey() || a.PublicKey() == c.PublicKey() {
		t.Fatal("derived signing key is not stable and isolated")
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err = rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "legacy")
	if err = os.WriteFile(path, []byte(base64.RawURLEncoding.EncodeToString(seed)), 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := New(nil, path, "", root)
	if err != nil {
		t.Fatal(err)
	}
	want := base64.RawURLEncoding.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	if legacy.PublicKey() != want {
		t.Fatal("legacy pin changed")
	}
}

func TestSetupGrantOpaqueTamperAndExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	s := &Service{key: key, now: func() time.Time { return now }}
	g := setupGrant{Instance: "instance-private", Actor: "admin-private", Session: "session-private", Expires: now.Add(time.Minute)}
	raw, err := s.signGrant(g)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, g.Instance) || strings.Contains(raw, g.Session) {
		t.Fatal("grant exposes scope")
	}
	got, err := s.parseGrant(raw)
	if err != nil || got.Session != g.Session {
		t.Fatalf("grant round trip: %v", err)
	}
	bytes, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	bytes[len(bytes)-1] ^= 1
	if _, err = s.parseGrant(base64.RawURLEncoding.EncodeToString(bytes)); !errors.Is(err, ErrGrant) {
		t.Fatal("tampered grant accepted")
	}
	now = now.Add(time.Minute)
	if _, err = s.parseGrant(raw); !errors.Is(err, ErrGrant) {
		t.Fatal("expired grant accepted")
	}
}

func setupProof(key ed25519.PrivateKey, grant string, binding au.LocalAuthority) au.SignedHostReport {
	sum := sha256.Sum256([]byte(grant + "\n" + binding.InstanceID + "\n" + binding.SessionID + "\n" + binding.ProducerID))
	return au.SignHostReport(key, au.HostReport{PublicKey: base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), Challenge: "houfeng-upgrade-setup:" + hex.EncodeToString(sum[:])})
}

func TestSetupPostgresClaims(t *testing.T) {
	ctx := context.Background()
	db := upgradeTestDB(t)
	_, err := db.Exec(ctx, `alter table monitoring_instances add column binding_fingerprint text default '', add column enrollment_token_issued_at timestamptz, add column enrollment_token_consumed_at timestamptz, add column enrollment_token_hash text;
alter table monitoring_agent_sessions add column started_at timestamptz not null default now(), add column token_hash text not null default 'hash';
create table agent_replay_states(session_id text primary key,producer_id uuid not null,live_sequence_high bigint not null);
create table monitoring_instance_heartbeats(id bigserial primary key,monitoring_instance_id text, fingerprint text,agent_version text,is_backfilled boolean,received_at timestamptz);`)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	issued := now.Add(-time.Minute)
	consumed := now.Add(-30 * time.Second)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into vps_assets values('vps','active')`, nil},
		{`insert into monitoring_instances(monitoring_instance_id,display_name,vps_id,lifecycle_status,monitoring_status,binding_status,last_trusted_online_at,binding_fingerprint,enrollment_token_issued_at,enrollment_token_consumed_at,enrollment_token_hash) values('node','node','vps','已接入','启用','已绑定',$1,'fp',$2,$3,'issuance-a')`, []any{now, issued, consumed}},
		{`insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability,started_at) values('session','node','full',$1)`, []any{consumed}},
		{`insert into agent_replay_states values('session','11111111-1111-4111-8111-111111111111',1)`, nil},
		{`insert into monitoring_instance_heartbeats(monitoring_instance_id,fingerprint,agent_version,is_backfilled,received_at) values('node','fp','v1.30.0',false,$1)`, []any{now}},
	} {
		if _, err = db.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	_, center, _ := ed25519.GenerateKey(rand.Reader)
	_, host, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	s := &Service{db: db, key: center, now: func() time.Time { return now }, verifySyncToken: func(hash, token string) bool { return hash == "hash" && token == "session.secret" }}
	binding := au.LocalAuthority{InstanceID: "node", SessionID: "session", ProducerID: "11111111-1111-4111-8111-111111111111"}
	grant, _, err := s.EnrollmentGrant(ctx, "node", "admin", issued, "issuance-a")
	if err != nil {
		t.Fatal(err)
	}
	proof := setupProof(host, grant, binding)
	if err = s.ClaimSetup(ctx, grant, binding, "wrong", proof); !errors.Is(err, ErrGrant) {
		t.Fatalf("wrong bearer: %v", err)
	}
	wrongBinding := binding
	wrongBinding.ProducerID = "33333333-3333-4333-8333-333333333333"
	if err = s.ClaimSetup(ctx, grant, wrongBinding, "session.secret", proof); !errors.Is(err, ErrGrant) {
		t.Fatalf("modified signed binding: %v", err)
	}
	if err = s.ClaimSetup(ctx, grant, wrongBinding, "session.secret", setupProof(host, grant, wrongBinding)); !errors.Is(err, ErrConflict) {
		t.Fatalf("unadmitted producer on enrollment: %v", err)
	}
	if err = s.ClaimSetup(ctx, grant, binding, "session.secret", setupProof(other, grant+"bad", binding)); !errors.Is(err, ErrGrant) {
		t.Fatalf("wrong challenge: %v", err)
	}
	if _, err = db.Exec(ctx, `insert into agent_upgrade_audit(batch_id,instance_id,actor,action,created_at) values('','node','restore','restore_cancel_grants',$1)`, now); err != nil {
		t.Fatal(err)
	}
	if err = s.ClaimSetup(ctx, grant, binding, "session.secret", proof); !errors.Is(err, ErrConflict) {
		t.Fatalf("restored stale setup grant: %v", err)
	}
	grant, _, err = s.EnrollmentGrant(ctx, "node", "admin", issued, "issuance-a")
	if err != nil {
		t.Fatal(err)
	}
	proof = setupProof(host, grant, binding)
	if err = s.ClaimSetup(ctx, grant, binding, "session.secret", proof); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err = s.ClaimSetup(ctx, grant, binding, "session.secret", proof); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if _, err = db.Exec(ctx, `insert into agent_upgrade_audit(batch_id,instance_id,actor,action,created_at) values('','node','restore','restore_cancel_grants',$1)`, now); err != nil {
		t.Fatal(err)
	}
	if err = s.ClaimSetup(ctx, grant, binding, "session.secret", proof); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancelled same-pin replay: %v", err)
	}
	grant, _, err = s.EnrollmentGrant(ctx, "node", "admin", issued, "issuance-a")
	if err != nil {
		t.Fatal(err)
	}
	proof = setupProof(host, grant, binding)
	var pin string
	if err = db.QueryRow(ctx, `select public_key from agent_upgrade_hosts where instance_id='node'`).Scan(&pin); err != nil || pin != proof.Body.PublicKey {
		t.Fatalf("pin %q %v", pin, err)
	}
	retrofit, _, version, returnedBinding, err := s.RetrofitGrant(ctx, "node", "admin")
	if returnedBinding != binding {
		t.Fatalf("retrofit binding = %#v", returnedBinding)
	}
	if err != nil || version != "v1.30.0" {
		t.Fatalf("retrofit version %q: %v", version, err)
	}
	if err = s.ClaimSetup(ctx, retrofit, binding, "session.secret", setupProof(host, retrofit, binding)); err != nil {
		t.Fatalf("same pin continuity: %v", err)
	}
	if _, err = db.Exec(ctx, `update agent_replay_states set producer_id='33333333-3333-4333-8333-333333333333' where session_id='session'`); err != nil {
		t.Fatal(err)
	}
	if err = s.ClaimSetup(ctx, retrofit, binding, "session.secret", setupProof(host, retrofit, binding)); !errors.Is(err, ErrConflict) {
		t.Fatalf("wrong producer: %v", err)
	}
	if _, err = db.Exec(ctx, `update agent_replay_states set producer_id='11111111-1111-4111-8111-111111111111' where session_id='session'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `update monitoring_instances set enrollment_token_hash='issuance-b' where monitoring_instance_id='node'`); err != nil {
		t.Fatal(err)
	}
	if err = s.ClaimSetup(ctx, grant, binding, "session.secret", proof); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed issuance replay: %v", err)
	}
	if _, err = db.Exec(ctx, `update monitoring_instances set enrollment_token_hash='issuance-a' where monitoring_instance_id='node'`); err != nil {
		t.Fatal(err)
	}
	var auditCount int
	if err = db.QueryRow(ctx, `select count(*) from agent_upgrade_audit where instance_id='node' and actor='admin' and action='register_host'`).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("audit count=%d error=%v", auditCount, err)
	}
	otherPin := setupProof(other, retrofit, binding).Body.PublicKey
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set public_key=$1 where instance_id='node'`, otherPin); err != nil {
		t.Fatal(err)
	}
	_, replacement, _ := ed25519.GenerateKey(rand.Reader)
	if err = s.ClaimSetup(ctx, retrofit, binding, "session.secret", setupProof(replacement, retrofit, binding)); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed prior pin: %v", err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set public_key=$1 where instance_id='node'`, pin); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `insert into agent_upgrade_batches(batch_id,idempotency_key,request_digest,preview_digest,release,state,canary_count,wave_size,created_by,created_at,updated_at) values('batch','request','digest','preview','{}','running',1,1,'admin',now(),now()); insert into agent_upgrade_targets(target_id,batch_id,instance_id,vps_id,host_public_key,wave,state,created_at,updated_at) values('target','batch','node','vps','pin',1,'uncertain',now(),now())`)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ClaimSetup(ctx, retrofit, binding, "session.secret", setupProof(other, retrofit, binding)); !errors.Is(err, ErrConflict) {
		t.Fatalf("replacement during unresolved target: %v", err)
	}
	if err = s.ClaimSetup(ctx, retrofit, binding, "session.secret", setupProof(host, retrofit, binding)); err != nil {
		t.Fatalf("replay during unresolved target: %v", err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_targets set state='completed' where target_id='target'; update agent_upgrade_hosts set updated_at=updated_at+interval '1 second' where instance_id='node'`); err != nil {
		t.Fatal(err)
	}
	if err = s.ClaimSetup(ctx, retrofit, binding, "session.secret", setupProof(other, retrofit, binding)); err != nil {
		t.Fatalf("report timestamp must not invalidate grant: %v", err)
	}
	back, _, _, _, err := s.RetrofitGrant(ctx, "node", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ClaimSetup(ctx, back, binding, "session.secret", setupProof(host, back, binding)); err != nil {
		t.Fatalf("restore prior key: %v", err)
	}
	if err = s.ClaimSetup(ctx, retrofit, binding, "session.secret", setupProof(other, retrofit, binding)); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale grant after key rotation cycle: %v", err)
	}
	_, err = db.Exec(ctx, `update monitoring_agent_sessions set ended_at=now() where session_id='session'; insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability,started_at) values('session-new','node','full',now()); insert into agent_replay_states values('session-new','22222222-2222-4222-8222-222222222222',1)`)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ClaimSetup(ctx, retrofit, binding, "session.secret", setupProof(other, retrofit, binding)); !errors.Is(err, ErrGrant) {
		t.Fatalf("wrong session: %v", err)
	}
	if err = s.ClaimSetup(ctx, grant, binding, "session.secret", proof); !errors.Is(err, ErrGrant) {
		t.Fatalf("wrong enrollment session: %v", err)
	}
	_, err = db.Exec(ctx, `update monitoring_instances set enrollment_token_hash='issuance-b' where monitoring_instance_id='node'`)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.EnrollmentGrant(ctx, "node", "admin", issued, "issuance-a"); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed issuance: %v", err)
	}
}
