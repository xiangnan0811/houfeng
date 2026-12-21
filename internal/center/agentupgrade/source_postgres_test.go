package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func TestSourcePolicyPostgres(t *testing.T) {
	ctx := context.Background()
	db := upgradeTestDB(t)
	_, centerKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public := base64.RawURLEncoding.EncodeToString(hostKey.Public().(ed25519.PublicKey))
	release := au.Release{Version: "v1.2.4", Revision: au.SyncRevision, QueueFormat: au.QueueFormat, Compatibility: au.Compatibility, MinUpdater: 1, Assets: map[string]au.Asset{"amd64": {SHA256: strings.Repeat("a", 64), Size: 100}}}
	prior := release
	prior.Version = "v1.2.3"
	prior.Assets = map[string]au.Asset{"amd64": {SHA256: strings.Repeat("c", 64), Size: 100}}
	s := &Service{db: db, key: centerKey, now: func() time.Time { return time.Now().UTC() }, loadRelease: func(_ context.Context, version string) (au.Release, error) {
		if version == prior.Version {
			return prior, nil
		}
		return release, nil
	}}
	now := time.Now().UTC()
	if _, err = db.Exec(ctx, `insert into vps_assets values('vps','active')`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `insert into monitoring_instances values('node','node','vps','已接入','启用','已绑定',$1)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `insert into monitoring_agent_sessions(session_id,monitoring_instance_id,capability) values('session','node','full')`); err != nil {
		t.Fatal(err)
	}
	makeReport := func(sequence int64, state, attempt, reason, version, digest string, revision int) au.SignedHostReport {
		body := au.HostReport{Challenge: au.LiveChallenge("session", "producer", sequence), PublicKey: public, Arch: "amd64", Version: version, Digest: digest, State: state, AttemptID: attempt, Reason: reason, UpdaterRevision: revision}
		if version == release.Version {
			body.PreviousVersion, body.PreviousDigest = prior.Version, prior.Assets["amd64"].SHA256
		}
		return au.SignHostReport(hostKey, body)
	}
	initial := makeReport(1, "idle", "", "", prior.Version, prior.Assets["amd64"].SHA256, 1)
	initialJSON, _ := json.Marshal(initial)
	if _, err = db.Exec(ctx, `insert into agent_upgrade_hosts(instance_id,public_key,last_report,last_report_at,last_session_id,last_producer_id,last_live_sequence,created_at,updated_at) values('node',$1,$2,$3,'session','producer',1,$3,$3)`, public, initialJSON, now); err != nil {
		t.Fatal(err)
	}
	view, err := s.SourcePolicy(ctx, "node")
	if err != nil || view.Revision != 0 || view.Policy != nil || view.Effective.Mode != "direct" || view.Capability != "direct_only" || view.History == nil || len(view.History) != 0 {
		t.Fatalf("initial policy: %+v %v", view, err)
	}
	initialEvents, err := sourceEvents(ctx, db, []string{"node"})
	if err != nil || effectiveSource(initialEvents, "node") != nil {
		t.Fatalf("no policy must use local source: %+v %v", initialEvents, err)
	}
	if _, err = s.SourcePolicy(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing node: %v", err)
	}
	if _, err = s.SaveSourcePolicy(ctx, "", "admin", 0, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("global reset: %v", err)
	}
	if _, err = s.SaveSourcePolicy(ctx, "node", "admin", 0, &au.ReleaseSource{Mode: "proxy", Proxy: "http://bad"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid proxy: %v", err)
	}
	view, err = s.SaveSourcePolicy(ctx, "node", "admin", 0, nil)
	if err != nil || view.Revision == 0 || view.Policy != nil || view.Effective.Mode != "direct" {
		t.Fatalf("node reset: %+v %v", view, err)
	}
	resetRevision := view.Revision
	events, err := sourceEvents(ctx, db, []string{"node"})
	if err != nil || effectiveSource(events, "node") == nil || effectiveSource(events, "node").Mode != "direct" {
		t.Fatalf("reset must override local policy: %+v %v", events, err)
	}
	global, err := s.SaveSourcePolicy(ctx, "", "admin", 0, &au.ReleaseSource{Mode: "center"})
	if err != nil {
		t.Fatal(err)
	}
	view, err = s.SourcePolicy(ctx, "node")
	if err != nil || view.Revision != global.Revision || view.Effective.Mode != "center" {
		t.Fatalf("inherited revision: %+v %v", view, err)
	}
	if _, err = s.SaveSourcePolicy(ctx, "node", "admin", resetRevision, &au.ReleaseSource{Mode: "direct"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale inherited revision: %v", err)
	}
	selection := Selection{InstanceIDs: []string{"node"}, Version: release.Version}
	preview, err := s.Preview(ctx, selection)
	if err != nil || preview.Targets[0].Reason != "release_source_unsupported" {
		t.Fatalf("old helper: %+v %v", preview, err)
	}
	current := makeReport(2, "idle", "", "", prior.Version, prior.Assets["amd64"].SHA256, 2)
	raw, _ := json.Marshal(current)
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_report=$1,last_live_sequence=2,last_report_at=$2 where instance_id='node'`, raw, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	preview, err = s.Preview(ctx, selection)
	if err != nil || !preview.Targets[0].Eligible {
		t.Fatalf("supported helper: %+v %v", preview, err)
	}
	global, err = s.SaveSourcePolicy(ctx, "", "admin", global.Revision, &au.ReleaseSource{Mode: "proxy", Proxy: "https://mirror.example/releases/"})
	if err != nil || global.Effective.Proxy != "https://mirror.example/releases" {
		t.Fatalf("save proxy: %+v %v", global, err)
	}
	if _, err = s.Create(ctx, CreateInput{Selection: selection, PreviewDigest: preview.Digest}, "stale-preview", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed policy accepted stale preview: %v", err)
	}
	preview, err = s.Preview(ctx, selection)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := s.Create(ctx, CreateInput{Selection: selection, PreviewDigest: preview.Digest}, "frozen", "admin")
	if err != nil {
		t.Fatal(err)
	}
	exchange := func(report au.SignedHostReport, seq int64) *au.SyncDirective {
		t.Helper()
		tx, e := db.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback(ctx)
		directive, e := s.Exchange(ctx, tx, SyncInput{InstanceID: "node", SessionID: "session", ProducerID: "producer", LiveSequence: seq, FreshLive: true, Eligible: true, Report: &report})
		if e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(ctx); e != nil {
			t.Fatal(e)
		}
		return directive
	}
	offer := exchange(makeReport(3, "idle", "", "", prior.Version, prior.Assets["amd64"].SHA256, 2), 3)
	if offer == nil || offer.Offer == nil {
		t.Fatal("missing offer")
	}
	global, err = s.SaveSourcePolicy(ctx, "", "admin", global.Revision, &au.ReleaseSource{Mode: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	binding := au.LocalAuthority{InstanceID: "node", SessionID: "session", ProducerID: "producer"}
	body := au.HostReport{PublicKey: public, AttemptID: offer.Offer.AttemptID, Challenge: au.SourceChallenge(binding, offer.Offer.AttemptID), UpdaterRevision: 2}
	request := au.SourceRequest{Binding: binding, Proof: au.SignHostReport(hostKey, body)}
	response, err := s.AttemptSource(ctx, request)
	if err != nil || response.Source == nil || response.Source.Mode != "proxy" || response.Source.Proxy != "https://mirror.example/releases" {
		t.Fatalf("frozen source: %+v %v", response, err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_session_id='old' where instance_id='node'`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AttemptSource(ctx, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale session accepted: %v", err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_session_id='session' where instance_id='node'`); err != nil {
		t.Fatal(err)
	}
	bad := request
	bad.Binding.ProducerID = "other"
	if _, err = s.AttemptSource(ctx, bad); !errors.Is(err, ErrGrant) {
		t.Fatalf("wrong challenge accepted: %v", err)
	}
	bad = request
	bad.Proof.Body.AttemptID = "other"
	bad.Proof = au.SignHostReport(hostKey, bad.Proof.Body)
	if _, err = s.AttemptSource(ctx, bad); !errors.Is(err, ErrGrant) {
		t.Fatalf("wrong attempt challenge accepted: %v", err)
	}
	permit := exchange(makeReport(4, "ready", offer.Offer.AttemptID, "source:proxy", prior.Version, prior.Assets["amd64"].SHA256, 2), 4)
	if permit == nil || permit.Permit == nil {
		t.Fatal("missing permit")
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_batches set state='paused' where batch_id=$1`, batch.ID); err != nil {
		t.Fatal(err)
	}
	response, err = s.AttemptSource(ctx, request)
	if err != nil || response.Source == nil || response.Source.Mode != "proxy" {
		t.Fatalf("issued restart during pause: %+v %v", response, err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_attempts set permit_expires_at=$2 where attempt_id=$1`, offer.Offer.AttemptID, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AttemptSource(ctx, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("expired permit accepted: %v", err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_attempts set permit_expires_at=$2 where attempt_id=$1`, offer.Offer.AttemptID, time.Unix(permit.Permit.Body.ExpiresAt, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_batches set state='running' where batch_id=$1`, batch.ID); err != nil {
		t.Fatal(err)
	}
	batchAudit, err := s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	var observedReason string
	for _, audit := range batchAudit.Audit {
		if audit.Action == "source_observed" {
			observedReason = audit.Reason
		}
	}
	if observedReason != "source:proxy" {
		t.Fatalf("source audit reason: %q", observedReason)
	}
	view, err = s.SourcePolicy(ctx, "node")
	if err != nil || view.Capability != "supported" || view.ObservedSource != "proxy" || view.ObservedAt == nil {
		t.Fatalf("observed source: %+v %v", view, err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_report_at=clock_timestamp()-interval '10 minutes' where instance_id='node'`); err != nil {
		t.Fatal(err)
	}
	view, err = s.SourcePolicy(ctx, "node")
	if err != nil || view.Capability != "unknown" || view.ObservedSource != "proxy" || view.ObservedAt == nil {
		t.Fatalf("stale capability must preserve last source: %+v %v", view, err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_session_id='old' where instance_id='node'`); err != nil {
		t.Fatal(err)
	}
	view, err = s.SourcePolicy(ctx, "node")
	if err != nil || view.Capability != "unknown" || view.ObservedSource != "" || view.ObservedAt != nil {
		t.Fatalf("stale source: %+v %v", view, err)
	}
	committed := makeReport(5, "committed", offer.Offer.AttemptID, "", release.Version, release.Assets["amd64"].SHA256, 2)
	committedJSON, _ := json.Marshal(committed)
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_report=$1,last_session_id='session',last_live_sequence=5,last_report_at=$2 where instance_id='node'`, committedJSON, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_attempts set state='succeeded' where attempt_id=$1`, offer.Offer.AttemptID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_targets set state='succeeded' where batch_id=$1`, batch.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_batches set state='succeeded' where batch_id=$1`, batch.ID); err != nil {
		t.Fatal(err)
	}
	oldCommitted := makeReport(5, "committed", offer.Offer.AttemptID, "", release.Version, release.Assets["amd64"].SHA256, 1)
	oldJSON, _ := json.Marshal(oldCommitted)
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_report=$1 where instance_id='node'`, oldJSON); err != nil {
		t.Fatal(err)
	}
	global, err = s.SaveSourcePolicy(ctx, "", "admin", global.Revision, &au.ReleaseSource{Mode: "center"})
	if err != nil {
		t.Fatal(err)
	}
	batch, err = s.Get(ctx, batch.ID)
	if err != nil || batch.Targets[0].RollbackReady || batch.Targets[0].ActionReasons["rollback"] != "release_source_unsupported" {
		t.Fatalf("old helper rollback: %+v %v", batch.Targets, err)
	}
	if _, err = s.Act(ctx, batch.ID, Action{Action: "rollback", Revision: batch.Revision, InstanceID: "node", Reason: "restore"}, "unsupported-rollback", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatalf("unsupported rollback accepted: %v", err)
	}
	global, err = s.SaveSourcePolicy(ctx, "", "admin", global.Revision, &au.ReleaseSource{Mode: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	batch, err = s.Get(ctx, batch.ID)
	if err != nil || !batch.Targets[0].RollbackReady || batch.Targets[0].ActionReasons["rollback"] != "" {
		t.Fatalf("direct policy should permit old helper rollback: %+v %v", batch.Targets, err)
	}
	if _, err = db.Exec(ctx, `update agent_upgrade_hosts set last_report=$1 where instance_id='node'`, committedJSON); err != nil {
		t.Fatal(err)
	}
	batch, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	rollback, err := s.Act(ctx, batch.ID, Action{Action: "rollback", Revision: batch.Revision, InstanceID: "node", Reason: "restore"}, "rollback-source", "admin")
	if err != nil {
		t.Fatal(err)
	}
	var snapshotRaw []byte
	if err = db.QueryRow(ctx, `select snapshot from agent_upgrade_targets where batch_id=$1`, rollback.ID).Scan(&snapshotRaw); err != nil {
		t.Fatal(err)
	}
	var snapshot targetSnapshot
	if err = json.Unmarshal(snapshotRaw, &snapshot); err != nil || snapshot.ReleaseSource == nil || snapshot.ReleaseSource.Mode != "direct" {
		t.Fatalf("rollback source: %+v %v", snapshot.ReleaseSource, err)
	}
	invalid := makeReport(4, "ready", offer.Offer.AttemptID, "source:secret", prior.Version, prior.Assets["amd64"].SHA256, 2)
	forgedDetails, _ := json.Marshal(map[string]any{"report": invalid, "session": "session", "producer": "producer", "sequence": 4, "reason": "secret"})
	if _, err = db.Exec(ctx, `insert into agent_upgrade_audit(batch_id,instance_id,target_id,attempt_id,actor,action,details,created_at) select batch_id,instance_id,target_id,attempt_id,'system','source_observed',$2,$3 from agent_upgrade_targets where batch_id=$1`, batch.ID, forgedDetails, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	batchAudit, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := batchAudit.Audit[len(batchAudit.Audit)-1]
	if last.Action != "source_observed" || last.Reason != "" {
		t.Fatalf("unapproved audit reason leaked: %+v", last)
	}
	invalid.Body.Reason = "source:direct"
	forgedDetails, _ = json.Marshal(map[string]any{"report": invalid, "session": "session", "producer": "producer", "sequence": 4})
	if _, err = db.Exec(ctx, `insert into agent_upgrade_audit(batch_id,instance_id,target_id,attempt_id,actor,action,details,created_at) select batch_id,instance_id,target_id,attempt_id,'system','source_observed',$2,$3 from agent_upgrade_targets where batch_id=$1`, batch.ID, forgedDetails, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	batchAudit, err = s.Get(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last = batchAudit.Audit[len(batchAudit.Audit)-1]; last.Reason != "" {
		t.Fatalf("unsigned audit reason exposed: %+v", last)
	}
}

func TestSourcePolicyPostgresConcurrentRevision(t *testing.T) {
	ctx := context.Background()
	db := upgradeTestDB(t)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{db: db, key: key, now: func() time.Time { return time.Now().UTC() }}
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = s.SaveSourcePolicy(ctx, "", "admin", 0, &au.ReleaseSource{Mode: "direct"})
		}(i)
	}
	wg.Wait()
	if !((results[0] == nil && errors.Is(results[1], ErrConflict)) || (results[1] == nil && errors.Is(results[0], ErrConflict))) {
		t.Fatalf("concurrent writes: %v", results)
	}
	view, err := s.SourcePolicy(ctx, "")
	if err != nil || len(view.History) != 1 {
		t.Fatalf("initial history: %+v %v", view, err)
	}
	firstRevision := view.Revision
	for range 12 {
		view, err = s.SaveSourcePolicy(ctx, "", "admin", view.Revision, &au.ReleaseSource{Mode: "direct"})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(view.History) != 10 || view.History[0].Revision != view.Revision || view.History[9].Revision <= firstRevision {
		t.Fatalf("history bound/order: %+v", view.History)
	}
	for i, change := range view.History {
		if change.Actor != "admin" || change.At.IsZero() || change.Policy == nil || change.Policy.Mode != "direct" || (i > 0 && view.History[i-1].Revision <= change.Revision) {
			t.Fatalf("invalid history: %+v", view.History)
		}
	}
	if _, err = db.Exec(ctx, `insert into vps_assets values('vps','active')`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `insert into monitoring_instances values('node','node','vps','已接入','启用','已绑定',null)`); err != nil {
		t.Fatal(err)
	}
	node, err := s.SourcePolicy(ctx, "node")
	if err != nil || len(node.History) != 0 || node.History == nil || node.Revision != view.Revision {
		t.Fatalf("node history scope: %+v %v", node, err)
	}
	node, err = s.SaveSourcePolicy(ctx, "node", "node-admin", node.Revision, nil)
	if err != nil || len(node.History) != 1 || node.History[0].Policy != nil || node.History[0].Actor != "node-admin" {
		t.Fatalf("node reset history: %+v %v", node, err)
	}
	global, err := s.SourcePolicy(ctx, "")
	if err != nil || len(global.History) != 10 || global.History[0].Revision != view.Revision {
		t.Fatalf("global history scope: %+v %v", global, err)
	}
}
