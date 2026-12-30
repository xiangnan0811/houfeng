package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	au "houfeng/internal/contracts/agentupgrade"
)

func upgradeTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	socket := os.Getenv("HOUFENG_UPGRADE_TEST_SOCKET")
	if socket == "" {
		t.Skip("HOUFENG_UPGRADE_TEST_SOCKET not set")
	}
	ctx := context.Background()
	config, err := pgxpool.ParseConfig("postgres://postgres@localhost/postgres?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.Host = socket
	admin, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	name := fmt.Sprintf("upgrade_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, `create database `+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, e := admin.Exec(context.Background(), `drop database `+pgx.Identifier{name}.Sanitize()+` with (force)`)
		if e != nil {
			t.Error(e)
		}
	})
	config.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	base := `create function public.source_application_admit() returns void language sql as 'select';
create table vps_assets(vps_id text primary key,lifecycle_status text not null);
create table monitoring_instances(monitoring_instance_id text primary key,display_name text not null,vps_id text not null,lifecycle_status text not null,monitoring_status text not null,binding_status text not null,last_trusted_online_at timestamptz);
create table monitoring_agent_sessions(session_id text primary key,monitoring_instance_id text not null,capability text not null,ended_at timestamptz);`
	if _, err = pool.Exec(ctx, base); err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../../db/migrations/0082_agent_online_upgrade.sql")
	if err != nil {
		t.Fatal(err)
	}
	upgradeSchema, _, found := strings.Cut(string(migration), "-- Preserve the original transition and authorize exactly one manifest edge.")
	if !found {
		t.Fatal("upgrade schema boundary missing")
	}
	if _, err = pool.Exec(ctx, upgradeSchema); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestExchangePostgresLatestReport(t *testing.T) {
	ctx := context.Background()
	db := upgradeTestDB(t)
	_, center, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, host, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.RawURLEncoding.EncodeToString(pub)
	now := time.Now().UTC().Truncate(time.Microsecond)
	s := &Service{db: db, key: center, now: func() time.Time { return now }}
	if _, err := db.Exec(ctx, `insert into agent_upgrade_hosts(instance_id,public_key,created_at,updated_at) values('node',$1,$2,$2)`, key, now); err != nil {
		t.Fatal(err)
	}
	input := func(seq int64) SyncInput {
		r := au.SignHostReport(host, au.HostReport{PublicKey: key, Challenge: au.LiveChallenge("session", "producer", seq),
			Arch: "amd64", State: "idle", Version: "v1.2.3", Digest: strings.Repeat("c", 64), UpdaterRevision: 2})
		return SyncInput{InstanceID: "node", SessionID: "session", ProducerID: "producer", LiveSequence: seq, FreshLive: true, Eligible: true, Report: &r}
	}
	outer, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer outer.Rollback(ctx)
	apply := func(in SyncInput, wantCode string) {
		t.Helper()
		child, err := outer.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		directive, err := s.Exchange(ctx, child, in)
		if directive != nil {
			t.Fatal("unexpected directive without target")
		}
		if wantCode != "" {
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != wantCode {
				t.Fatalf("want SQLSTATE %s, got %v", wantCode, err)
			}
			err = child.Rollback(ctx)
		} else if err == nil {
			err = child.Commit(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	first := input(1)
	first.Eligible = false
	apply(first, "")
	check := func(want SyncInput, at time.Time) {
		t.Helper()
		var saved au.SignedHostReport
		var observed, updated time.Time
		var seq int64
		var session, producer string
		err := outer.QueryRow(ctx, `select last_report,last_report_at,updated_at,last_live_sequence,last_session_id,last_producer_id from agent_upgrade_hosts where instance_id='node'`).Scan(&saved, &observed, &updated, &seq, &session, &producer)
		if err != nil || saved != *want.Report || seq != want.LiveSequence || session != want.SessionID || producer != want.ProducerID || !observed.Equal(at) || !updated.Equal(at) {
			t.Fatalf("expected exact signed report %d at %v, got %d at %v: %v", want.LiveSequence, at, seq, observed, err)
		}
	}
	check(first, now)
	for seq := int64(2); seq <= 3; seq++ {
		now = now.Add(3 * time.Second)
		apply(input(seq), "")
	}
	latest, at := input(3), now
	now = now.Add(time.Second)
	bad := input(4)
	bad.Report.Body.Version = "v1.2.4"
	apply(bad, "")
	bad = input(4)
	bad.LiveSequence++
	apply(bad, "")
	check(latest, at)

	// Fail the update, then the lookup after a successful update. Both errors must
	// leave the previous proof intact and the parent transaction usable.
	if _, err = outer.Exec(ctx, `alter table agent_upgrade_hosts add check (last_live_sequence < 5)`); err != nil {
		t.Fatal(err)
	}
	apply(input(5), "23514")
	check(latest, at)
	if _, err = outer.Exec(ctx, `create temp view agent_upgrade_targets as select 'node'::text as instance_id, 'pending'::text as state, (1/0)::text as target_id, ''::text as batch_id`); err != nil {
		t.Fatal(err)
	}
	apply(input(4), "22012")
	check(latest, at)
	if _, err = outer.Exec(ctx, `drop view pg_temp.agent_upgrade_targets`); err != nil {
		t.Fatal(err)
	}
	apply(input(4), "")
	check(input(4), now)
	if err = outer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// Keep the live heartbeat newer so only the report crosses the freshness limit.
	now = now.Add(5 * time.Minute)
	if _, err = db.Exec(ctx, `insert into monitoring_instances values('node','node','vps','已接入','启用','已绑定',$1)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability) values('session','node','full')`); err != nil {
		t.Fatal(err)
	}
	if view, err := s.SourcePolicy(ctx, "node"); err != nil || view.Capability != "supported" {
		t.Fatalf("report at five minutes: %s, %v", view.Capability, err)
	}
	now = now.Add(time.Microsecond)
	if view, err := s.SourcePolicy(ctx, "node"); err != nil || view.Capability != "unknown" {
		t.Fatalf("expired report with fresh heartbeat: %s, %v", view.Capability, err)
	}
}

func TestAgentUpgradePostgresConcurrentCreateAndProof(t *testing.T) {
	ctx := context.Background()
	db := upgradeTestDB(t)
	_, centerKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	release := au.Release{Version: "v1.2.4", Revision: au.SyncRevision, QueueFormat: au.QueueFormat, Compatibility: au.Compatibility, MinUpdater: 1, ManifestSHA256: strings.Repeat("e", 64), Assets: map[string]au.Asset{"amd64": {SHA256: strings.Repeat("a", 64), Size: 100}, "arm64": {SHA256: strings.Repeat("b", 64), Size: 100}}}
	prior := release
	prior.Version = "v1.2.3"
	prior.Assets = map[string]au.Asset{"amd64": {SHA256: strings.Repeat("c", 64), Size: 100}, "arm64": {SHA256: strings.Repeat("d", 64), Size: 100}}
	s := &Service{db: db, key: centerKey, now: func() time.Time { return time.Now().UTC() }, loadRelease: func(_ context.Context, version string) (au.Release, error) {
		if version == prior.Version {
			return prior, nil
		}
		return release, nil
	}}
	var hostKeys = map[string]ed25519.PrivateKey{}
	for _, id := range []string{"node-a", "node-b", "node-c", "node-d", "node-e", "node-f", "node-g", "node-h"} {
		_, hostKey, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		hostKeys[id] = hostKey
		pub := base64.RawURLEncoding.EncodeToString(hostKey.Public().(ed25519.PublicKey))
		now := time.Now().UTC()
		r := au.SignHostReport(hostKey, au.HostReport{Challenge: au.LiveChallenge("session-"+id, "producer", 1), PublicKey: pub, Arch: "amd64", Version: "v1.2.3", Digest: strings.Repeat("c", 64), State: "idle", UpdaterRevision: 1})
		body, e := json.Marshal(r)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec(ctx, `insert into vps_assets values($1,'active')`, "vps-"+id); e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec(ctx, `insert into monitoring_instances values($1,$1,$2,'已接入','启用','已绑定',$3)`, id, "vps-"+id, now); e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec(ctx, `insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability) values($1,$2,'full')`, "session-"+id, id); e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec(ctx, `insert into agent_upgrade_hosts(instance_id,public_key,last_report,last_report_at,last_session_id,last_producer_id,last_live_sequence,created_at,updated_at) values($1,$2,$3,$4,$5,'producer',1,$4,$4)`, id, pub, body, now, "session-"+id); e != nil {
			t.Fatal(e)
		}
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_session_id='old-session' where instance_id='node-a'`); err != nil {
		t.Fatal(err)
	}
	stale, err := s.Preview(ctx, Selection{InstanceIDs: []string{"node-a"}, Version: release.Version})
	if err != nil || stale.Targets[0].Reason != "host_report_invalid" {
		t.Fatal("prior session proof accepted")
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_session_id='session-node-a' where instance_id='node-a'`); err != nil {
		t.Fatal(err)
	}
	down := *s
	older := release
	older.Version = "v1.2.2"
	down.loadRelease = func(context.Context, string) (au.Release, error) { return older, nil }
	p, err := down.Preview(ctx, Selection{InstanceIDs: []string{"node-a"}, Version: older.Version})
	if err != nil || p.Targets[0].Reason != "release_incompatible" {
		t.Fatal("downgrade was accepted")
	}
	same := *s
	different := prior
	different.Assets = release.Assets
	same.loadRelease = func(context.Context, string) (au.Release, error) { return different, nil }
	p, err = same.Preview(ctx, Selection{InstanceIDs: []string{"node-a"}, Version: prior.Version})
	if err != nil || p.Targets[0].Reason != "release_incompatible" {
		t.Fatal("same-version different binary was accepted")
	}
	input := Selection{InstanceIDs: []string{"node-a", "node-b"}, Version: release.Version, CanaryIDs: []string{"node-a"}, WaveSize: 1}
	preview, err := s.Preview(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Targets) != 2 || !preview.Targets[0].Eligible || preview.Targets[1].Wave != 2 {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	results := make([]Batch, 2)
	errs := make([]error, 2)
	for i := range results {
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = s.Create(ctx, CreateInput{Selection: input, PreviewDigest: preview.Digest}, fmt.Sprintf("key-%d", i), "admin")
		}(i)
	}
	wg.Wait()
	winner := -1
	for i, e := range errs {
		if e == nil {
			if winner != -1 {
				t.Fatal("overlapping batches both succeeded")
			}
			winner = i
		} else if !errors.Is(e, ErrConflict) {
			t.Fatalf("create error: %v", e)
		}
	}
	if winner < 0 {
		t.Fatalf("no successful create: %v", errs)
	}
	batch := results[winner]
	if batch.Targets[0].State != "authorized" || batch.Targets[1].State != "pending" {
		t.Fatalf("bad wave state: %+v", batch.Targets)
	}
	exchange := func(node, session string, seq int64, state, attempt, version, digest string, recorded bool) *au.SyncDirective {
		t.Helper()
		pub := base64.RawURLEncoding.EncodeToString(hostKeys[node].Public().(ed25519.PublicKey))
		hostReport := au.HostReport{Challenge: au.LiveChallenge(session, "producer", seq), PublicKey: pub, Arch: "amd64", Version: version, Digest: digest, AttemptID: attempt, State: state, UpdaterRevision: 1}
		if state == "committed" && version == release.Version {
			hostReport.PreviousVersion = prior.Version
			hostReport.PreviousDigest = strings.Repeat("c", 64)
		}
		r := au.SignHostReport(hostKeys[node], hostReport)
		tx, e := db.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback(ctx)
		if e = graphLock(ctx, tx); e != nil {
			t.Fatal(e)
		}
		if _, e = tx.Exec(ctx, `select monitoring_instance_id from monitoring_instances where monitoring_instance_id=$1 for no key update`, node); e != nil {
			t.Fatal(e)
		}
		d, e := s.Exchange(ctx, tx, SyncInput{InstanceID: node, SessionID: session, ProducerID: "producer", LiveSequence: seq, BatchSequence: seq, BatchDigest: strings.Repeat("d", 64), SampleVersion: version, FreshLive: true, RecordedSample: recorded, Eligible: true, Report: &r})
		if e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(ctx); e != nil {
			t.Fatal(e)
		}
		return d
	}
	offer := exchange("node-a", "session-node-a", 2, "idle", "", "v1.2.3", strings.Repeat("c", 64), false)
	if offer == nil || offer.Offer == nil || offer.Permit != nil {
		t.Fatalf("bad offer: %+v", offer)
	}
	permit := exchange("node-a", "session-node-a", 3, "ready", offer.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	if permit == nil || permit.Permit == nil || !au.VerifyPermit(centerKey.Public().(ed25519.PublicKey), *permit.Permit) {
		t.Fatal("no valid signed permit")
	}
	exchange("node-a", "session-node-a", 4, "committed", offer.Offer.AttemptID, release.Version, strings.Repeat("a", 64), false)
	batch, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Targets[0].State != "installed" {
		t.Fatalf("proof without fresh sample must not succeed: %+v", batch.Targets[0])
	}
	if batch.Targets[0].ObservedVersion != release.Version {
		t.Fatal("current attempt committed proof was hidden")
	}
	exchange("node-a", "new-session", 5, "running", offer.Offer.AttemptID, release.Version, strings.Repeat("a", 64), false)
	batch, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Targets[0].State != "installed" {
		t.Fatal("a different session must not confirm an attempt")
	}
	exchange("node-a", "session-node-a", 6, "committed", offer.Offer.AttemptID, release.Version, strings.Repeat("a", 64), true)
	batch, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Targets[0].State != "succeeded" || batch.Targets[1].State != "pending" {
		t.Fatalf("bad canary completion: %+v", batch.Targets)
	}
	batch, err = s.Act(ctx, batch.ID, Action{Action: "release_wave", Revision: batch.Revision}, "wave-key", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if batch.Targets[1].State != "authorized" || batch.Wave != 2 {
		t.Fatalf("wave not released: %+v", batch)
	}
	offer2 := exchange("node-b", "session-node-b", 2, "idle", "", "v1.2.3", strings.Repeat("c", 64), false)
	if offer2 == nil || offer2.Offer == nil {
		t.Fatal("no offer for released wave")
	}
	permit2 := exchange("node-b", "session-node-b", 3, "ready", offer2.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	if permit2 == nil || permit2.Permit == nil {
		t.Fatal("no permit for released wave")
	}
	exchange("node-b", "session-node-b", 4, "rolled_back", offer2.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	batch, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Targets[1].State != "installed" || batch.Targets[1].Reason != "awaiting_rollback_sample" {
		t.Fatal("rollback requires fresh source sample")
	}
	exchange("node-b", "session-node-b", 5, "rolled_back", offer2.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), true)
	batch, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.State != "failed" || batch.Targets[1].Reason != "rolled_back" {
		t.Fatal("verified rollback not recorded")
	}
	batch, err = s.Act(ctx, batch.ID, Action{Action: "retry", Revision: batch.Revision, InstanceID: "node-b"}, "retry-key", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if batch.State != "paused" {
		t.Fatal("retry must not automatically resume")
	}
	if batch.Targets[1].AttemptID != "" || batch.Targets[1].LiveSequence != 0 || batch.Targets[1].BatchSequence != 0 || batch.Targets[1].ConfirmedAt != nil || len(batch.Targets[1].Attempts) == 0 || batch.Targets[1].Attempts[0].Outcome != "rolled_back" {
		t.Fatal("retry must clear active evidence while preserving the completed attempt")
	}
	if len(batch.Audit) == 0 || batch.Audit[len(batch.Audit)-1].Action != "retry" || batch.Audit[len(batch.Audit)-1].AttemptID != offer2.Offer.AttemptID || batch.Audit[len(batch.Audit)-1].TargetID == "" {
		t.Fatal("retry audit lost the prior target or attempt")
	}
	batch, err = s.Act(ctx, batch.ID, Action{Action: "resume", Revision: batch.Revision}, "resume-key", "admin")
	if err != nil {
		t.Fatal(err)
	}
	offer2 = exchange("node-b", "session-node-b", 6, "rolled_back", offer2.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	if offer2 == nil || offer2.Offer == nil {
		t.Fatal("no retried offer")
	}
	permit2 = exchange("node-b", "session-node-b", 7, "ready", offer2.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	if permit2 == nil || permit2.Permit == nil {
		t.Fatal("no retried permit")
	}
	batch, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	batch, err = s.Act(ctx, batch.ID, Action{Action: "cancel", Revision: batch.Revision, Reason: "operator cancelled"}, "cancel-key", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if batch.Targets[1].State != "issued" {
		t.Fatal("cancellation discarded an issued permit")
	}
	reconcile := exchange("node-b", "session-node-b", 8, "running", offer2.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	if reconcile == nil || reconcile.Permit == nil || !reconcile.Permit.Body.ReconcileOnly || !au.VerifyPermit(centerKey.Public().(ed25519.PublicKey), *reconcile.Permit) {
		t.Fatal("cancel must send a non-activating signed reconciliation permit")
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_attempts set permit_expires_at=clock_timestamp()-interval '1 second' where attempt_id=$1`, offer2.Offer.AttemptID); err != nil {
		t.Fatal(err)
	}
	batch, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Targets[1].State != "uncertain" || batch.Targets[1].Reason != "permit_expired" {
		t.Fatal("offline permit expiry must be visible and unresolved")
	}
	other, err := s.Preview(ctx, Selection{InstanceIDs: []string{"node-b"}, Version: release.Version})
	if err != nil {
		t.Fatal(err)
	}
	if other.Targets[0].Eligible || other.Targets[0].Reason != "upgrade_in_progress" {
		t.Fatal("unresolved permit lost its VPS reservation")
	}
	exchange("node-b", "session-node-b", 9, "not_started", offer2.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	batch, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.State != "cancelled" || batch.Targets[1].State != "failed" {
		t.Fatalf("terminal proof lost cancellation: %+v", batch)
	}
	list, err := s.List(ctx, "node-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || len(list[0].Audit) != 0 || list[0].Targets[1].State != "failed" {
		t.Fatalf("invalid summary list: %+v", list)
	}
	if list[0].CreatedAt.IsZero() || len(list[0].Targets[1].Attempts) < 2 || list[0].Targets[1].ObservedVersion == "" {
		t.Fatal("summary omitted timestamp, attempt history or observed version")
	}
	single := Selection{InstanceIDs: []string{"node-b"}, Version: release.Version}
	preview, err = s.Preview(ctx, single)
	if err != nil {
		t.Fatal(err)
	}
	forward, err := s.Create(ctx, CreateInput{Selection: single, PreviewDigest: preview.Digest}, "new-batch", "admin")
	if err != nil {
		t.Fatal(err)
	}
	next := exchange("node-b", "session-node-b", 10, "not_started", offer2.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	if next == nil || next.Offer == nil {
		t.Fatal("no forward offer")
	}
	if d := exchange("node-b", "session-node-b", 11, "ready", next.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false); d == nil || d.Permit == nil {
		t.Fatal("no forward permit")
	}
	exchange("node-b", "session-node-b", 12, "committed", next.Offer.AttemptID, release.Version, strings.Repeat("a", 64), true)
	forward, err = s.Get(ctx, forward.ID)
	if err != nil {
		t.Fatal(err)
	}
	if forward.State != "succeeded" {
		t.Fatalf("forward not completed: %+v", forward)
	}
	request := Action{Action: "rollback", Revision: forward.Revision, InstanceID: "node-b", Reason: "operator requested"}
	badProof := au.SignHostReport(hostKeys["node-b"], au.HostReport{Challenge: au.LiveChallenge("session-node-b", "producer", 12), PublicKey: base64.RawURLEncoding.EncodeToString(hostKeys["node-b"].Public().(ed25519.PublicKey)), Arch: "amd64", Version: release.Version, Digest: strings.Repeat("a", 64), PreviousVersion: prior.Version, PreviousDigest: strings.Repeat("d", 64), AttemptID: next.Offer.AttemptID, State: "committed", UpdaterRevision: 1})
	badJSON, err := json.Marshal(badProof)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_report=$2 where instance_id=$1`, "node-b", badJSON); err != nil {
		t.Fatal(err)
	}
	badBatch, err := s.Get(ctx, forward.ID)
	if err != nil || badBatch.Targets[0].RollbackReady {
		t.Fatal("stale predecessor advertised rollback")
	}
	if _, err = s.Act(ctx, forward.ID, request, "stale-rollback", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatal("stale predecessor accepted rollback")
	}
	exchange("node-b", "session-node-b", 13, "committed", next.Offer.AttemptID, release.Version, strings.Repeat("a", 64), false)
	back, err := s.Act(ctx, forward.ID, request, "rollback-key", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if back.ID == forward.ID || back.Version != prior.Version || back.State != "running" {
		t.Fatalf("rollback must create a distinct batch: %+v", back)
	}
	replay, err := s.Act(ctx, forward.ID, request, "rollback-key", "admin")
	if err != nil || replay.ID != back.ID {
		t.Fatal("rollback idempotency receipt not replayed")
	}
	original, err := s.Get(ctx, forward.ID)
	if err != nil || original.State != "succeeded" || original.Targets[0].State != "succeeded" {
		t.Fatal("rollback changed original history")
	}
	backOffer := exchange("node-b", "session-node-b", 13, "committed", next.Offer.AttemptID, release.Version, strings.Repeat("a", 64), false)
	if backOffer == nil || backOffer.Offer == nil || !backOffer.Offer.Rollback || backOffer.Offer.SourceVersion != release.Version || backOffer.Offer.TargetDigest != strings.Repeat("c", 64) {
		t.Fatalf("incorrect rollback offer: %+v", backOffer)
	}
	exceptionInput := Selection{InstanceIDs: []string{"node-c", "node-d", "node-e"}, Version: release.Version, CanaryIDs: []string{"node-c"}, WaveSize: 1}
	exceptionPreview, err := s.Preview(ctx, exceptionInput)
	if err != nil {
		t.Fatal(err)
	}
	exceptionBatch, err := s.Create(ctx, CreateInput{Selection: exceptionInput, PreviewDigest: exceptionPreview.Digest}, "exception-batch", "admin")
	if err != nil {
		t.Fatal(err)
	}
	canary := exchange("node-c", "session-node-c", 2, "idle", "", "v1.2.3", strings.Repeat("c", 64), false)
	if canary == nil || canary.Offer == nil {
		t.Fatal("no exception canary offer")
	}
	if d := exchange("node-c", "session-node-c", 3, "ready", canary.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false); d == nil || d.Permit == nil {
		t.Fatal("no exception canary permit")
	}
	exchange("node-c", "session-node-c", 4, "not_started", canary.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	exceptionBatch, err = s.Get(ctx, exceptionBatch.ID)
	if err != nil || exceptionBatch.State != "failed" {
		t.Fatal("verified no-switch must stop batch")
	}
	if _, err = s.Act(ctx, exceptionBatch.ID, Action{Action: "release_wave", Revision: exceptionBatch.Revision, Reason: "do not skip canary"}, "canary-exception", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatal("failed canary must never be skipped")
	}
	if exceptionBatch.ActionReasons["release_wave"] != "canary_failed" {
		t.Fatalf("canary action reason: %+v", exceptionBatch.ActionReasons)
	}
	if _, err = db.Exec(ctx, `update monitoring_instances set binding_status='未绑定' where monitoring_instance_id='node-c'`); err != nil {
		t.Fatal(err)
	}
	invalidAuthority, err := s.Get(ctx, exceptionBatch.ID)
	if err != nil || invalidAuthority.Targets[0].ActionReasons["retry"] != "target_authority_changed" {
		t.Fatal("invalid retry authority was advertised")
	}
	if _, err = s.Act(ctx, exceptionBatch.ID, Action{Action: "retry", Revision: exceptionBatch.Revision, InstanceID: "node-c"}, "invalid-authority", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatal("retry accepted invalid binding")
	}
	if _, err = db.Exec(ctx, `update monitoring_instances set binding_status='已绑定' where monitoring_instance_id='node-c'`); err != nil {
		t.Fatal(err)
	}
	exceptionBatch, err = s.Act(ctx, exceptionBatch.ID, Action{Action: "retry", Revision: exceptionBatch.Revision, InstanceID: "node-c"}, "retry-canary", "admin")
	if err != nil {
		t.Fatal(err)
	}
	exceptionBatch, err = s.Act(ctx, exceptionBatch.ID, Action{Action: "resume", Revision: exceptionBatch.Revision}, "resume-canary", "admin")
	if err != nil {
		t.Fatal(err)
	}
	canary = exchange("node-c", "session-node-c", 5, "not_started", canary.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	if canary == nil || canary.Offer == nil {
		t.Fatal("no retried canary")
	}
	if d := exchange("node-c", "session-node-c", 6, "ready", canary.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false); d == nil || d.Permit == nil {
		t.Fatal("no retried canary permit")
	}
	exchange("node-c", "session-node-c", 7, "committed", canary.Offer.AttemptID, release.Version, strings.Repeat("a", 64), true)
	exceptionBatch, err = s.Get(ctx, exceptionBatch.ID)
	if err != nil {
		t.Fatal(err)
	}
	exceptionBatch, err = s.Act(ctx, exceptionBatch.ID, Action{Action: "release_wave", Revision: exceptionBatch.Revision}, "release-second", "admin")
	if err != nil {
		t.Fatal(err)
	}
	ordinary := exchange("node-d", "session-node-d", 2, "idle", "", "v1.2.3", strings.Repeat("c", 64), false)
	if ordinary == nil || ordinary.Offer == nil {
		t.Fatal("no ordinary offer")
	}
	if d := exchange("node-d", "session-node-d", 3, "ready", ordinary.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false); d == nil || d.Permit == nil {
		t.Fatal("no ordinary permit")
	}
	exchange("node-d", "session-node-d", 4, "not_started", ordinary.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	exceptionBatch, err = s.Get(ctx, exceptionBatch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Act(ctx, exceptionBatch.ID, Action{Action: "release_wave", Revision: exceptionBatch.Revision}, "missing-reason", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatal("ordinary wave exception must require reason")
	}
	exceptionBatch, err = s.Act(ctx, exceptionBatch.ID, Action{Action: "release_wave", Revision: exceptionBatch.Revision, Reason: "ordinary wave did not start"}, "allow-exception", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if exceptionBatch.Targets[1].State != "failed" || exceptionBatch.Targets[2].State != "authorized" {
		t.Fatal("exception hid history or did not release wave")
	}
	exceptionBatch, err = s.Act(ctx, exceptionBatch.ID, Action{Action: "pause", Revision: exceptionBatch.Revision}, "pause-exception", "admin")
	if err != nil {
		t.Fatal(err)
	}
	exceptionBatch, err = s.Act(ctx, exceptionBatch.ID, Action{Action: "resume", Revision: exceptionBatch.Revision}, "resume-exception", "admin")
	if err != nil {
		t.Fatal(err)
	}
	last := exchange("node-e", "session-node-e", 2, "idle", "", "v1.2.3", strings.Repeat("c", 64), false)
	if last == nil || last.Offer == nil {
		t.Fatal("no final-wave offer")
	}
	if d := exchange("node-e", "session-node-e", 3, "ready", last.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false); d == nil || d.Permit == nil {
		t.Fatal("no final-wave permit")
	}
	exchange("node-e", "session-node-e", 4, "committed", last.Offer.AttemptID, release.Version, strings.Repeat("a", 64), true)
	exceptionBatch, err = s.Get(ctx, exceptionBatch.ID)
	if err != nil || exceptionBatch.State != "completed_with_exceptions" {
		t.Fatalf("exception batch state: %+v, %v", exceptionBatch, err)
	}
	parallel := Selection{InstanceIDs: []string{"node-f", "node-g"}, Version: release.Version, CanaryIDs: []string{"node-f", "node-g"}, WaveSize: 1}
	pp, err := s.Preview(ctx, parallel)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := s.Create(ctx, CreateInput{Selection: parallel, PreviewDigest: pp.Digest}, "parallel-permits", "admin")
	if err != nil {
		t.Fatal(err)
	}
	f := exchange("node-f", "session-node-f", 2, "idle", "", "v1.2.3", strings.Repeat("c", 64), false)
	g := exchange("node-g", "session-node-g", 2, "idle", "", "v1.2.3", strings.Repeat("c", 64), false)
	if f == nil || f.Offer == nil || g == nil || g.Offer == nil {
		t.Fatal("missing canary offers")
	}
	if d := exchange("node-f", "session-node-f", 3, "ready", f.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false); d == nil || d.Permit == nil {
		t.Fatal("missing first permit")
	}
	issuedView, e := s.Get(ctx, pb.ID)
	if e != nil {
		t.Fatal(e)
	}
	if issuedView.Targets[0].ObservedVersion != "" {
		t.Fatal("pre-permit ready proof was exposed after issuance")
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_attempts set permit_expires_at=clock_timestamp()-interval '1 second' where attempt_id=$1`, f.Offer.AttemptID); err != nil {
		t.Fatal(err)
	}
	if d := exchange("node-g", "session-node-g", 3, "ready", g.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false); d != nil && d.Permit != nil {
		t.Fatal("issued permit despite expired sibling")
	}
	pb, err = s.Get(ctx, pb.ID)
	if err != nil || pb.State != "paused" || pb.Targets[0].State != "uncertain" {
		t.Fatalf("expired sibling not paused: %+v %v", pb, err)
	}
	for i, state := range []string{"running", "recovery_blocked", "ready"} {
		exchange("node-g", "session-node-g", int64(4+i), state, g.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
		view, e := s.Get(ctx, pb.ID)
		if e != nil {
			t.Fatal(e)
		}
		if state == "ready" && view.Targets[1].ObservedVersion != "v1.2.3" {
			t.Fatal("readiness-verified version was hidden")
		}
		if state != "ready" && view.Targets[1].ObservedVersion != "" {
			t.Fatalf("%s exposed an unverified running version", state)
		}
		listing, e := s.List(ctx, "node-g")
		if e != nil || len(listing) != 1 || listing[0].Targets[1].ObservedVersion != view.Targets[1].ObservedVersion {
			t.Fatal("list and detail disagree on observed version")
		}
	}
	if _, err = db.Exec(ctx, `update monitoring_agent_sessions set capability='evidence_only',ended_at=now() where session_id='session-node-f'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability) values('replacement-node-f','node-f','full')`); err != nil {
		t.Fatal(err)
	}
	rc := exchange("node-f", "replacement-node-f", 4, "ready", f.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	if rc == nil || rc.Permit == nil || !rc.Permit.Body.ReconcileOnly {
		t.Fatal("replacement session lacked reconciliation-only permit")
	}
	exchange("node-f", "replacement-node-f", 5, "not_started", f.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	pb, err = s.Get(ctx, pb.ID)
	if err != nil || pb.Targets[0].State != "failed" {
		t.Fatal("replacement terminal proof did not close reservation")
	}
	if len(pb.Targets[0].Attempts) == 0 || pb.Targets[0].Attempts[0].Outcome != "not_started" || strings.Contains(string(pb.Targets[0].Attempts[0].Evidence), "session_id") {
		t.Fatal("missing or unsanitized immutable evidence")
	}
	if pb.Targets[0].ActionReasons["retry"] != "target_authority_changed" || strings.Contains(strings.Join(pb.Targets[0].AllowedActions, ","), "retry") {
		t.Fatalf("stale retry was advertised: %+v", pb.Targets[0])
	}
	if _, e := s.Act(ctx, pb.ID, Action{Action: "retry", Revision: pb.Revision, InstanceID: "node-f"}, "stale-session-retry", "admin"); !errors.Is(e, ErrConflict) {
		t.Fatal("stale retry accepted")
	}
	if _, e := s.Act(ctx, pb.ID, Action{Action: "resume", Revision: pb.Revision}, "stale-session-resume", "admin"); !errors.Is(e, ErrConflict) {
		t.Fatal("batch resumed after rejected retry")
	}
	newInput := Selection{InstanceIDs: []string{"node-f"}, Version: release.Version}
	newPreview, e := s.Preview(ctx, newInput)
	if e != nil || !newPreview.Targets[0].Eligible {
		t.Fatalf("replacement session is not previewable: %+v %v", newPreview, e)
	}
	newBatch, e := s.Create(ctx, CreateInput{Selection: newInput, PreviewDigest: newPreview.Digest}, "replacement-preview", "admin")
	if e != nil || newBatch.ID == pb.ID {
		t.Fatalf("replacement batch create: %+v %v", newBatch, e)
	}
	newOffer := exchange("node-f", "replacement-node-f", 6, "not_started", f.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false)
	if newOffer == nil || newOffer.Offer == nil {
		t.Fatal("replacement session received no new offer")
	}
	if permit := exchange("node-f", "replacement-node-f", 7, "ready", newOffer.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false); permit == nil || permit.Permit == nil || permit.Permit.Body.ReconcileOnly {
		t.Fatal("replacement session received no executable permit")
	}
	priorCancelled, err := s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	fromCancelled, err := s.Act(ctx, priorCancelled.ID, Action{Action: "rollback", Revision: priorCancelled.Revision, InstanceID: "node-a", Reason: "recover successful target"}, "rollback-cancelled", "admin")
	if err != nil || fromCancelled.RollbackSourceID != priorCancelled.ID {
		t.Fatalf("cancelled batch rollback: %+v %v", fromCancelled, err)
	}
	singleH := Selection{InstanceIDs: []string{"node-h"}, Version: release.Version}
	hp, err := s.Preview(ctx, singleH)
	if err != nil {
		t.Fatal(err)
	}
	hb, err := s.Create(ctx, CreateInput{Selection: singleH, PreviewDigest: hp.Digest}, "replacement-commit", "admin")
	if err != nil {
		t.Fatal(err)
	}
	h := exchange("node-h", "session-node-h", 2, "idle", "", "v1.2.3", strings.Repeat("c", 64), false)
	if h == nil || h.Offer == nil {
		t.Fatal("missing replacement offer")
	}
	if d := exchange("node-h", "session-node-h", 3, "ready", h.Offer.AttemptID, "v1.2.3", strings.Repeat("c", 64), false); d == nil || d.Permit == nil {
		t.Fatal("missing replacement permit")
	}
	if _, err = db.Exec(ctx, `update monitoring_agent_sessions set capability='evidence_only',ended_at=now() where session_id='session-node-h'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability) values('replacement-node-h','node-h','full')`); err != nil {
		t.Fatal(err)
	}
	exchange("node-h", "replacement-node-h", 4, "committed", h.Offer.AttemptID, release.Version, strings.Repeat("a", 64), false)
	hb, err = s.Get(ctx, hb.ID)
	if err != nil || hb.Targets[0].State != "failed" || hb.Targets[0].Reason != "reconciled_installed" {
		t.Fatal("replacement-session sample incorrectly confirmed upgrade")
	}
}
