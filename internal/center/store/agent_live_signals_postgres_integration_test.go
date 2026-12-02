package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/agentupgrade"
	"houfeng/internal/center/enrollment"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/syncing"
	"houfeng/internal/contracts/agentapi"
	au "houfeng/internal/contracts/agentupgrade"
)

func TestPostgresIntegrationSessionLiveEvidenceAndRetirement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "session-live-evidence", 4)
	if _, err := fixture.db.Exec(ctx, `insert into vps_assets(vps_id,display_name,lifecycle_status) values('vps_live','Live evidence','active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(ctx, `insert into monitoring_instances(monitoring_instance_id,vps_id,display_name,region,city,provider,lifecycle_status,monitoring_status,binding_status,binding_fingerprint) values('mi_live','vps_live','Live evidence','','','','待接入','暂停','已绑定','fp_live')`); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(ctx, `insert into monitoring_agent_sessions(session_id,monitoring_instance_id,token_hash,fingerprint_hash) values('mas_live','mi_live',$1,'fp_live')`, hashSyncToken("mas_live.secret")); err != nil {
		t.Fatal(err)
	}
	repo := NewPostgresSyncRepository(pool)
	var dbBefore time.Time
	if err := fixture.db.QueryRow(ctx, `select clock_timestamp()`).Scan(&dbBefore); err != nil {
		t.Fatal(err)
	}
	// Deliberately put the process clock behind PostgreSQL beyond the archive
	// threshold. A newly received signal must still block archive.
	now := dbBefore.Add(-4 * time.Hour)
	repo.now = func() time.Time { return now }
	if _, err := fixture.db.Exec(ctx, `update monitoring_agent_sessions set started_at=clock_timestamp()-interval '1 day'; insert into receiver_health(id,boot_id,healthy_since,checked_at,healthy) values(true,'signal-clock-test',clock_timestamp()-interval '181 minutes',clock_timestamp(),true)`); err != nil {
		t.Fatal(err)
	}
	batch := syncing.Batch{SessionID: "mas_live", MonitoringInstanceID: "mi_live", SyncToken: "mas_live.secret", LiveSignal: &agentapi.LiveSignal{Sequence: 1, Fingerprint: "fp_live"}}
	result, err := repo.ApplyBatch(ctx, prepareSyncFixture(batch))
	if err != nil {
		t.Fatal(err)
	}
	if !result.StopCollection {
		t.Fatal("paused instance must suppress collection")
	}
	var received time.Time
	var lifecycle string
	var ever bool
	if err := fixture.db.QueryRow(ctx, `select last_trusted_online_at,lifecycle_status,ever_connected from monitoring_instances where monitoring_instance_id='mi_live'`).Scan(&received, &lifecycle, &ever); err != nil {
		t.Fatal(err)
	}
	if received.Before(dbBefore) || lifecycle != "已接入" || !ever {
		t.Fatalf("first heartbeat: %v %s %v", received, lifecycle, ever)
	}
	review, err := NewPostgresAssetLifecycleRepository(pool).GetVPSArchiveReview(ctx, "vps_live")
	if err != nil {
		t.Fatal(err)
	}
	if review.Eligible {
		t.Fatal("process clock skew made fresh signal archivable")
	}
	firstReceived := received
	now = now.Add(time.Hour)
	if _, err := repo.ApplyBatch(ctx, prepareSyncFixture(batch)); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.QueryRow(ctx, `select last_trusted_online_at from monitoring_instances where monitoring_instance_id='mi_live'`).Scan(&received); err != nil {
		t.Fatal(err)
	}
	if !received.Equal(firstReceived) {
		t.Fatal("duplicate refreshed online evidence")
	}
	if _, err := fixture.db.Exec(ctx, `update monitoring_agent_sessions set capability='evidence_only',ended_at=now() where session_id='mas_live'`); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(ctx, `update monitoring_instances set lifecycle_status='已退役',binding_status='未绑定',binding_fingerprint=null where monitoring_instance_id='mi_live'`); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(ctx, `update vps_assets set lifecycle_status='archived' where vps_id='vps_live'`); err != nil {
		t.Fatal(err)
	}
	batch.LiveSignal.Sequence = 2
	if result, err = repo.ApplyBatch(ctx, prepareSyncFixture(batch)); err != nil || !result.StopCollection {
		t.Fatalf("old session must remain evidence-only: %#v %v", result, err)
	}
	batch.LiveSignal.Sequence = 3
	if _, err := repo.ApplyBatch(ctx, prepareSyncFixture(batch)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := fixture.db.QueryRow(ctx, `select count(*) from vps_followups where vps_id='vps_live' and kind='archived_online'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("reappearance followups=%d", count)
	}
}

func TestPostgresIntegrationFreshInstanceEnrollmentAfterRetiredPredecessor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "fresh-instance-after-retirement", 4)
	if _, err := fixture.db.Exec(ctx, `insert into vps_assets(vps_id,display_name,provider_name,region,city,lifecycle_status) values('vps_replacement','Replacement','Fixture','Region','City','active')`); err != nil {
		t.Fatal(err)
	}
	repo := NewPostgresMonitoringInstanceRepository(pool)
	wire := monitoringinstances.LinkedCreateWireIdentity{DisplayName: "Old instance", Provider: "Fixture", Region: "Region", City: "City"}
	old, _, _, err := repo.CreateLinkedMonitoringInstanceIdempotent(ctx, "vps_replacement", wire, "create-predecessor")
	if err != nil {
		t.Fatal(err)
	}
	issue, err := repo.IssueMonitoringInstanceEnrollmentToken(ctx, old.MonitoringInstanceID)
	if err != nil {
		t.Fatal(err)
	}
	upgrade, err := agentupgrade.New(pool, "", "", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	syncRepo := NewPostgresSyncRepository(pool)
	upgrade.SetSyncTokenVerifier(syncRepo.MatchesUpgradeSyncToken)
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	proofFor := func(grant string, binding au.LocalAuthority) au.SignedHostReport {
		sum := sha256.Sum256([]byte(grant + "\n" + binding.InstanceID + "\n" + binding.SessionID + "\n" + binding.ProducerID))
		return au.SignHostReport(hostKey, au.HostReport{PublicKey: base64.RawURLEncoding.EncodeToString(hostKey.Public().(ed25519.PublicKey)), Challenge: "houfeng-upgrade-setup:" + hex.EncodeToString(sum[:])})
	}
	oldGrant, _, err := upgrade.EnrollmentGrant(ctx, old.MonitoringInstanceID, "admin", issue.IssuedAt, issue.TokenHash)
	if err != nil {
		t.Fatal(err)
	}
	_, oldToken, err := repo.ApplyEnrollment(ctx, enrollment.EnrollInput{Token: issue.Token, Fingerprint: "same-host"})
	if err != nil {
		t.Fatal(err)
	}
	oldSession, _, _ := strings.Cut(oldToken, ".")
	oldBatch := prepareSyncFixture(syncing.Batch{SessionID: oldSession, MonitoringInstanceID: old.MonitoringInstanceID, SyncToken: oldToken, LiveSignal: &agentapi.LiveSignal{Sequence: 1, Fingerprint: "same-host"}})
	if _, err = syncRepo.ApplyBatch(ctx, oldBatch); err != nil {
		t.Fatal(err)
	}
	oldBinding := au.LocalAuthority{InstanceID: old.MonitoringInstanceID, SessionID: oldSession, ProducerID: oldBatch.ProducerID}
	if err = upgrade.ClaimSetup(ctx, oldGrant, oldBinding, oldToken, proofFor(oldGrant, oldBinding)); err != nil {
		t.Fatalf("pin predecessor: %v", err)
	}
	if _, err := repo.RetireMonitoringInstance(ctx, old.MonitoringInstanceID, monitoringinstances.LifecycleActionInput{Reason: "replace predecessor", IdempotencyKey: "retire-predecessor"}); err != nil {
		t.Fatal(err)
	}
	wire.DisplayName = "New instance"
	current, _, _, err := repo.CreateLinkedMonitoringInstanceIdempotent(ctx, "vps_replacement", wire, "create-replacement")
	if err != nil {
		t.Fatal(err)
	}
	if current.MonitoringInstanceID == old.MonitoringInstanceID {
		t.Fatal("new instance reused predecessor identity")
	}
	issue, err = repo.IssueMonitoringInstanceEnrollmentToken(ctx, current.MonitoringInstanceID)
	if err != nil {
		t.Fatal(err)
	}
	grant, _, err := upgrade.EnrollmentGrant(ctx, current.MonitoringInstanceID, "admin", issue.IssuedAt, issue.TokenHash)
	if err != nil {
		t.Fatal(err)
	}
	binding := au.LocalAuthority{InstanceID: current.MonitoringInstanceID, SessionID: "not-enrolled", ProducerID: "11111111-1111-4111-8111-111111111111"}
	if err = upgrade.ClaimSetup(ctx, grant, binding, "not-enrolled.secret", proofFor(grant, binding)); !errors.Is(err, agentupgrade.ErrConflict) {
		t.Fatalf("unprepared claim: %v", err)
	}
	enrolled, newToken, err := repo.ApplyEnrollment(ctx, enrollment.EnrollInput{Token: issue.Token, Fingerprint: "same-host"})
	if err != nil {
		t.Fatal(err)
	}
	newSession, _, _ := strings.Cut(newToken, ".")
	var consumedAt, startedAt time.Time
	if err = pool.QueryRow(ctx, `select mi.enrollment_token_consumed_at,s.started_at from monitoring_instances mi join monitoring_agent_sessions s on s.monitoring_instance_id=mi.monitoring_instance_id where mi.monitoring_instance_id=$1 and s.session_id=$2 and s.capability='full' and s.ended_at is null`, current.MonitoringInstanceID, newSession).Scan(&consumedAt, &startedAt); err != nil {
		t.Fatal(err)
	}
	if enrolled.EnrollmentTokenConsumedAt == nil || !enrolled.EnrollmentTokenConsumedAt.Equal(consumedAt) || !startedAt.Equal(consumedAt) {
		t.Fatalf("enrollment times returned=%v consumed=%v started=%v", enrolled.EnrollmentTokenConsumedAt, consumedAt, startedAt)
	}
	oldResult, err := syncRepo.ApplyBatch(ctx, prepareSyncFixture(syncing.Batch{SessionID: oldSession, MonitoringInstanceID: old.MonitoringInstanceID, SyncToken: oldToken, LiveSignal: &agentapi.LiveSignal{Sequence: 1, Fingerprint: "same-host"}}))
	if err != nil || !oldResult.StopCollection {
		t.Fatalf("predecessor regained collection: %#v %v", oldResult, err)
	}
	batch := prepareSyncFixture(syncing.Batch{SessionID: newSession, MonitoringInstanceID: current.MonitoringInstanceID, SyncToken: newToken, LiveSignal: &agentapi.LiveSignal{Sequence: 1, Fingerprint: "same-host"}})
	newResult, err := syncRepo.ApplyBatch(ctx, batch)
	if err != nil || newResult.StopCollection {
		t.Fatalf("replacement failed enrollment: %#v %v", newResult, err)
	}
	staleGrant := grant
	issue, err = repo.IssueMonitoringInstanceEnrollmentToken(ctx, current.MonitoringInstanceID)
	if err != nil {
		t.Fatal(err)
	}
	grant, _, err = upgrade.EnrollmentGrant(ctx, current.MonitoringInstanceID, "admin", issue.IssuedAt, issue.TokenHash)
	if err != nil {
		t.Fatal(err)
	}
	_, newToken, err = repo.ApplyEnrollment(ctx, enrollment.EnrollInput{Token: issue.Token, Fingerprint: "same-host"})
	if err != nil {
		t.Fatal(err)
	}
	newSession, _, _ = strings.Cut(newToken, ".")
	batch = prepareSyncFixture(syncing.Batch{SessionID: newSession, MonitoringInstanceID: current.MonitoringInstanceID, SyncToken: newToken, LiveSignal: &agentapi.LiveSignal{Sequence: 1, Fingerprint: "same-host"}})
	if newResult, err = syncRepo.ApplyBatch(ctx, batch); err != nil || newResult.StopCollection {
		t.Fatalf("replacement re-enrollment: %#v %v", newResult, err)
	}
	binding = au.LocalAuthority{InstanceID: current.MonitoringInstanceID, SessionID: newSession, ProducerID: batch.ProducerID}
	if err = upgrade.ClaimSetup(ctx, staleGrant, binding, newToken, proofFor(staleGrant, binding)); !errors.Is(err, agentupgrade.ErrConflict) {
		t.Fatalf("stale enrollment grant accepted: %v", err)
	}
	proof := proofFor(grant, binding)
	if err = upgrade.ClaimSetup(ctx, grant, binding, oldToken, proof); !errors.Is(err, agentupgrade.ErrGrant) {
		t.Fatalf("predecessor bearer accepted: %v", err)
	}
	if err = upgrade.ClaimSetup(ctx, grant, binding, newToken, proof); err != nil {
		t.Fatalf("enrolled host setup: %v", err)
	}
	if err = upgrade.ClaimSetup(ctx, grant, binding, newToken, proof); err != nil {
		t.Fatalf("enrolled host setup replay: %v", err)
	}
	var oldPins, newPins, oldAudits, newAudits int
	if err = pool.QueryRow(ctx, `select (select count(*) from agent_upgrade_hosts where instance_id=$1),(select count(*) from agent_upgrade_hosts where instance_id=$2),(select count(*) from agent_upgrade_audit where instance_id=$1 and action in ('register_host','transfer_host')),(select count(*) from agent_upgrade_audit where instance_id=$2 and action='register_host')`, old.MonitoringInstanceID, current.MonitoringInstanceID).Scan(&oldPins, &newPins, &oldAudits, &newAudits); err != nil {
		t.Fatal(err)
	}
	if oldPins != 0 || newPins != 1 || oldAudits != 2 || newAudits != 1 {
		t.Fatalf("transfer pins old=%d new=%d audits old=%d new=%d", oldPins, newPins, oldAudits, newAudits)
	}
	if _, err := fixture.db.Exec(ctx, `insert into monitoring_instance_heartbeats(monitoring_instance_id,observed_at,received_at,agent_version,fingerprint,sync_batch_id,is_backfilled) values($1,now(),now(),'v1.30.0','same-host','fixture',false)`, current.MonitoringInstanceID); err != nil {
		t.Fatal(err)
	}
	retrofit, _, version, retrofitBinding, err := upgrade.RetrofitGrant(ctx, current.MonitoringInstanceID, "admin")
	if err != nil || version != "v1.30.0" {
		t.Fatalf("retrofit version=%q error=%v", version, err)
	}
	if retrofitBinding != binding {
		t.Fatalf("retrofit binding = %#v, want %#v", retrofitBinding, binding)
	}
	proof = proofFor(retrofit, binding)
	if err = upgrade.ClaimSetup(ctx, retrofit, binding, newToken, proof); err != nil {
		t.Fatalf("retrofit replay: %v", err)
	}
	var currentCount int
	if err := fixture.db.QueryRow(ctx, `select count(*) from monitoring_instances where vps_id='vps_replacement' and lifecycle_status='已接入'`).Scan(&currentCount); err != nil {
		t.Fatal(err)
	}
	if currentCount != 1 {
		t.Fatalf("current enrolled instances=%d", currentCount)
	}
}

func TestPostgresIntegrationReenrollmentNeverReactivatesOldSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "session-reenrollment", 4)
	if _, err := fixture.db.Exec(ctx, `insert into vps_assets(vps_id,display_name,lifecycle_status) values('vps_reenroll','Reenrollment','active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(ctx, `insert into monitoring_instances(monitoring_instance_id,vps_id,display_name,region,city,provider,lifecycle_status,monitoring_status,binding_status,enrollment_token_hash,enrollment_token_issued_at) values('mi_reenroll','vps_reenroll','Reenrollment','','','','待接入','启用','未绑定',$1,now())`, hashEnrollmentToken("enroll_first")); err != nil {
		t.Fatal(err)
	}
	repo := NewPostgresMonitoringInstanceRepository(pool)
	_, oldToken, err := repo.ApplyEnrollment(ctx, enrollment.EnrollInput{Token: "enroll_first", Fingerprint: "fp_old"})
	if err != nil {
		t.Fatal(err)
	}
	oldID, _, ok := strings.Cut(oldToken, ".")
	if !ok {
		t.Fatal("session credential lacks session identity")
	}
	if _, err := repo.ResetMonitoringInstanceBinding(ctx, "mi_reenroll"); err != nil {
		t.Fatal(err)
	}
	reenrollIssue, err := repo.IssueMonitoringInstanceEnrollmentToken(ctx, "mi_reenroll")
	if err != nil {
		t.Fatal(err)
	}
	_, newToken, err := repo.ApplyEnrollment(ctx, enrollment.EnrollInput{Token: reenrollIssue.Token, Fingerprint: "fp_new"})
	if err != nil {
		t.Fatal(err)
	}
	newID, _, ok := strings.Cut(newToken, ".")
	if !ok || newID == oldID {
		t.Fatal("reenrollment reused old identity")
	}
	syncRepo := NewPostgresSyncRepository(pool)
	oldBatch := syncing.Batch{SessionID: oldID, MonitoringInstanceID: "mi_reenroll", SyncToken: oldToken, LiveSignal: &agentapi.LiveSignal{Sequence: 1, Fingerprint: "fp_old"}}
	if result, err := syncRepo.ApplyBatch(ctx, prepareSyncFixture(oldBatch)); err != nil || !result.StopCollection {
		t.Fatalf("old credential regained permission or disappeared: %#v %v", result, err)
	}
	newBatch := syncing.Batch{SessionID: newID, MonitoringInstanceID: "mi_reenroll", SyncToken: newToken, LiveSignal: &agentapi.LiveSignal{Sequence: 1, Fingerprint: "fp_new"}}
	if result, err := syncRepo.ApplyBatch(ctx, prepareSyncFixture(newBatch)); err != nil || result.StopCollection {
		t.Fatalf("new credential failed full permission: %#v %v", result, err)
	}
	var capability string
	var ended bool
	if err := fixture.db.QueryRow(ctx, `select capability,ended_at is not null from monitoring_agent_sessions where session_id=$1`, oldID).Scan(&capability, &ended); err != nil {
		t.Fatal(err)
	}
	if capability != "evidence_only" || !ended {
		t.Fatal("old stage was not ended and downgraded")
	}
}
