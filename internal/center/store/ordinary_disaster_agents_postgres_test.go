package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/syncing"
)

func TestPostgresIntegrationOrdinaryDisasterAgents(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	for _, prefix := range []string{"dr_survivor", "dr_excluded"} {
		seedSyncInterleavingFixture(t, ctx, fixture, prefix, monitoringinstances.LifecycleInUse)
	}
	_, err := fixture.db.Exec(ctx, `update monitoring_instances set pending_action_id='action-old',pending_action_command_id='uptime',last_action='{"status":"pending","action_id":"action-old","command_id":"uptime"}',enrollment_token_hash='old-enrollment',enrollment_token_issued_at=now(),enrollment_token_consumed_at=null where monitoring_instance_id='mi_dr_survivor'`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fixture.db.Exec(ctx, `insert into agent_upgrade_batches(batch_id,idempotency_key,request_digest,preview_digest,release,state,canary_count,wave_size,created_by,created_at,updated_at) values ('dr-batch','dr-key','digest','preview','{}','running',1,1,'admin',now(),now());
		insert into agent_upgrade_targets(target_id,batch_id,instance_id,vps_id,host_public_key,wave,state,attempt_id,created_at,updated_at) values ('dr-offer','dr-batch','mi_dr_survivor','vps_dr_survivor','key1',1,'authorized','dr-offer-attempt',now(),now()),('dr-issued','dr-batch','mi_dr_excluded','vps_dr_excluded','key2',1,'issued','dr-issued-attempt',now(),now());
		insert into agent_upgrade_attempts(attempt_id,target_id,instance_id,session_id,producer_id,state,offer,permit,permit_expires_at,created_at,updated_at) values ('dr-offer-attempt','dr-offer','mi_dr_survivor','mas_dr_survivor','producer','offered','{}',null,null,now(),now()),('dr-issued-attempt','dr-issued','mi_dr_excluded','mas_dr_excluded','producer','issued','{}','{}',now()+interval '90 seconds',now(),now())`)
	if err != nil {
		t.Fatal(err)
	}
	// Use the actual migrator role: the runtime role must never gain the
	// ability to replace session credentials or disable the identity guard.
	pool := fixture.openDirectRolePool(t, ctx, fixture.migrator, "disaster-restore", 1)
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = RecoverOrdinaryDisasterAgents(ctx, tx, "dr-operation", []string{"mas_dr_missing"}); err == nil {
		t.Fatal("missing exclusion accepted")
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err = pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = RecoverOrdinaryDisasterAgents(ctx, tx, "dr-operation", []string{"mas_dr_excluded"}); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err = pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = RecoverOrdinaryDisasterAgents(ctx, tx, "dr-operation", []string{"mas_dr_survivor"}); err == nil {
		t.Fatal("changed exclusion accepted for completed operation")
	}
	if err = RecoverOrdinaryDisasterAgents(ctx, tx, "dr-operation", []string{"mas_dr_excluded"}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var pending, enrollment, capability, hash, batchState, offerState, targetState, issuedState, guard string
	var cancelled int
	err = fixture.db.QueryRow(ctx, `select coalesce(pending_action_id,''),coalesce(enrollment_token_hash,''),
		(select capability from monitoring_agent_sessions where session_id='mas_dr_excluded'),
		(select token_hash from monitoring_agent_sessions where session_id='mas_dr_excluded'),
		(select state from agent_upgrade_batches where batch_id='dr-batch'),
		(select state from agent_upgrade_attempts where attempt_id='dr-offer-attempt'),
		(select state from agent_upgrade_targets where target_id='dr-offer'),
		(select state from agent_upgrade_attempts where attempt_id='dr-issued-attempt'),
		(select tgenabled::text from pg_trigger where tgrelid='monitoring_agent_sessions'::regclass and tgname='monitoring_session_identity_immutable'),
		(select count(*) from monitoring_instance_command_action_audit where action_id='action-old' and event_type='cancelled')
		from monitoring_instances where monitoring_instance_id='mi_dr_survivor'`).Scan(&pending, &enrollment, &capability, &hash, &batchState, &offerState, &targetState, &issuedState, &guard, &cancelled)
	if err != nil {
		t.Fatal(err)
	}
	if pending != "" || enrollment != "" || capability != "evidence_only" || hash == hashSyncToken("token_dr_excluded") || batchState != "cancelled" || offerState != "cancelled" || targetState != "cancelled" || issuedState != "issued" || guard != "O" || cancelled != 1 {
		t.Fatalf("unexpected DR state: pending=%q enrollment=%q capability=%q hash_changed=%v batch=%q offer=%q target=%q issued=%q guard=%q audit=%d", pending, enrollment, capability, hash != hashSyncToken("token_dr_excluded"), batchState, offerState, targetState, issuedState, guard, cancelled)
	}
	runtime := fixture.openDirectRuntimePool(t, ctx, "disaster-surviving-agent", 2)
	repo := NewPostgresSyncRepository(runtime)
	makeBatch := func(prefix string) syncing.Batch {
		b, _ := syncInterleavingBatches(prefix)
		b.Observations.HostSamples, b.Observations.ProbeObservations, b.IPQualityReports = nil, nil, nil
		b.BatchSequence, b.AllocatedThrough, b.RetiredThrough = 200001, 200001, 200000
		return prepareSyncFixture(b)
	}
	survivor := makeBatch("dr_survivor")
	result, err := repo.ApplyBatch(ctx, survivor)
	if err != nil || result.Disposition != syncing.ResultDispositionRecorded || result.Plan.PendingAction != nil {
		t.Fatalf("survivor: result=%+v error=%v", result, err)
	}
	result, err = repo.ApplyBatch(ctx, survivor)
	if err != nil || result.Disposition != syncing.ResultDispositionExactDuplicate || result.Plan.PendingAction != nil {
		t.Fatalf("replayed survivor: result=%+v error=%v", result, err)
	}
	excluded := makeBatch("dr_excluded")
	if _, err = repo.ApplyBatch(ctx, excluded); !errors.Is(err, syncing.ErrInvalidSyncToken) {
		t.Fatalf("excluded session error=%v", err)
	}
	var floor int64
	if err = fixture.db.QueryRow(ctx, `select retired_through from agent_replay_states where session_id='mas_dr_survivor'`).Scan(&floor); err != nil || floor != 200000 {
		t.Fatalf("advanced floor=%d error=%v", floor, err)
	}
}
