package store

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The C88 fixture supplies a real audit-only survivor and a completed deletion.
// Each case rolls back its damage before the next case or the fixture's checks.
func testRestoredCollaborationDamage(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, recordID string) {
	t.Helper()
	cases := []struct {
		name string
		sql  string
		want string
	}{
		{"audit subject", `insert into public.record_notification_audit_summaries
			(notification_id,project_id,record_id,event_kind,subject_kind,source_version,event_at,recipient_count,delivery_count,sent_count,unknown_count,permanent_failed_count,record_fence_epoch)
			values ('rnt_'||repeat('e',64),'default',$1,'record_owner_changed','action',1,now(),0,0,0,0,0,0)`, "survivor notification audit"},
		{"audit and live notification", `
			insert into public.record_notifications
			  (notification_id,project_id,record_id,event_kind,subject_kind,subject_id,source_version,actor_id,authorization_epoch,record_fence_epoch,event_at,details_delete_after)
			select notification_id,project_id,record_id,event_kind,subject_kind,'ract_restoredamage',source_version,'usr_restore',1,record_fence_epoch,event_at,now()+interval '1 day'
			from public.record_notification_audit_summaries where record_id=$1`, "survivor notification audit"},
		{"delivery start digest", `
			insert into public.record_notification_delivery_starts
			  (delivery_id,attempt_no,attempt_id,project_id,record_id,notification_id,recipient_user_id,channel,binding_id,
			   source_version,authorization_epoch,record_fence_epoch,started_at,outbox_row_id,owner_id,owner_generation,owner_expires_at,event_expires_at,correlation_digest)
			select 'rnd_restoredamage',1,'rna_'||encode(sha256(
			  record_platform_internal.source_retirement_field(convert_to('houfeng.record-collaboration.notification-delivery-attempt.v1','UTF8'))||
			  record_platform_internal.source_retirement_field(convert_to('rnd_restoredamage','UTF8'))||int8send(1)),'hex'),
			  'default',$1,'rnt_'||repeat('d',64),'usr_restore','telegram','restore',1,1,0,
			  now(),1,'restore',1,now()+interval '1 hour',now()+interval '2 hours',decode(repeat('00',32),'hex')`, "retained delivery evidence"},
		{"delivery fact digest", restoredCollaborationStartSQL(`select $1::text as record_id`) + `
			insert into public.record_notification_delivery_facts
			  (attempt_id,fact_kind,evidence_digest,project_id,record_id,outcome,reason_code,reported_at)
			select attempt_id,'provider_report',decode(repeat('00',32),'hex'),project_id,record_id,'sent','provider_sent',now() from inserted`, "retained delivery evidence"},
		{"missing terminal handoff", restoredCollaborationStartSQL(`
			select r.object_id as record_id from public.record_purge_operations o
			join public.deletion_reservations r on r.reservation_id=o.reservation_id
			where o.deletion_contract_version=2 and o.operation_state='online_purged' and r.object_id<>$1 limit 1`) + `
			select count(*) from inserted`, "delivery handoff"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := f.Data.platform.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
			if err != nil {
				t.Fatalf("begin collaboration damage transaction: %v", err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if err := validateRestoredCollaboration(ctx, tx); err != nil {
				t.Fatalf("valid collaboration cut rejected: %v", err)
			}
			if tc.name == "missing terminal handoff" {
				var count int
				if err := tx.QueryRow(ctx, tc.sql, recordID).Scan(&count); err != nil || count != 1 {
					t.Fatalf("seed missing handoff: rows=%d error=%v", count, err)
				}
			} else {
				result, err := tx.Exec(ctx, tc.sql, recordID)
				if err != nil || result.RowsAffected() != 1 {
					t.Fatalf("seed collaboration damage: rows=%d error=%v", result.RowsAffected(), err)
				}
			}
			if err := validateRestoredCollaboration(ctx, tx); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("collaboration validator did not reject %s: %v", tc.name, err)
			}
			if _, err := RecoverOrdinaryRestoredRecords(ctx, tx); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ordinary recovery did not reject %s: %v", tc.name, err)
			}
		})
	}
}

// The writer tests exercise real handoffs. Project the operation to terminal
// only inside these rolled-back transactions so the archived-cut reverse check
// sees the retained queue; the rest of the deletion coordinator is not faked.
func checkRestoredWriterHandoff(t *testing.T, ctx context.Context, db *pgxpool.Pool, operationID, deliveryID string, outboxID int64, damage ...string) {
	t.Helper()
	for _, scenario := range append([]string{"valid", "expired queue removed"}, damage...) {
		t.Run("restore "+scenario, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			result, err := tx.Exec(ctx, `update public.record_purge_operations
				set operation_state='online_purged',receipt_digest=decode(repeat('00',32),'hex'),completed_at=clock_timestamp(),
				owner_id='',owner_generation=0,owner_expires_at=null where operation_id=$1`, operationID)
			if err != nil || result.RowsAffected() != 1 {
				t.Fatalf("project terminal operation: %v", err)
			}
			if err := validateRestoredCollaboration(ctx, tx); err != nil {
				t.Fatalf("valid writer handoff rejected: %v", err)
			}
			switch scenario {
			case "valid":
				return
			case "expired queue removed":
				result, err = tx.Exec(ctx, `delete from public.record_outbox where outbox_row_id=$1`, outboxID)
				if err != nil || result.RowsAffected() != 1 {
					t.Fatalf("remove retained queue as after expiry: %v", err)
				}
				if err := validateRestoredCollaboration(ctx, tx); err != nil {
					t.Fatalf("handoff after queue expiry rejected: %v", err)
				}
				return
			}
			if _, err := tx.Exec(ctx, `alter table public.record_notification_delivery_handoffs disable trigger record_notification_delivery_handoffs_immutable`); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "missing handoff":
				result, err = tx.Exec(ctx, `delete from public.record_notification_delivery_handoffs where operation_id=$1 and delivery_id=$2`, operationID, deliveryID)
			case "changed legacy outcome":
				result, err = tx.Exec(ctx, `update public.record_notification_delivery_handoffs set observed_status='not_sent' where operation_id=$1 and delivery_id=$2`, operationID, deliveryID)
			case "changed unstarted identity":
				result, err = tx.Exec(ctx, `with replacement as (
					select operation_id,delivery_id,attempt_no,convert_to(jsonb_set(convert_from(legacy_observation,'UTF8')::jsonb,
					  '{3}',to_jsonb('rnd_wrongidentity'::text))::text,'UTF8') as bytes
					from public.record_notification_delivery_handoffs where operation_id=$1 and delivery_id=$2
				) update public.record_notification_delivery_handoffs h set legacy_observation=r.bytes,legacy_observation_digest=sha256(r.bytes)
				  from replacement r where h.operation_id=r.operation_id and h.delivery_id=r.delivery_id and h.attempt_no=r.attempt_no`, operationID, deliveryID)
			default:
				t.Fatalf("unknown handoff damage: %s", scenario)
			}
			if err != nil || result.RowsAffected() != 1 {
				t.Fatalf("damage handoff: %v", err)
			}
			if err := validateRestoredCollaboration(ctx, tx); err == nil || !strings.Contains(err.Error(), "delivery handoff") {
				t.Fatalf("damaged handoff accepted: %v", err)
			}
		})
	}
}

// recordQuery supplies one survivor or purged record to a valid retained
// start. It needs no live notification or completion at the archived cut.
func restoredCollaborationStartSQL(recordQuery string) string {
	return `with target as (` + recordQuery + `), s as (
	  select 'rnd_restoredamage'::text as delivery_id,1::integer as attempt_no,
	    'rna_'||encode(sha256(record_platform_internal.source_retirement_field(convert_to('houfeng.record-collaboration.notification-delivery-attempt.v1','UTF8'))||
	      record_platform_internal.source_retirement_field(convert_to('rnd_restoredamage','UTF8'))||int8send(1)),'hex') as attempt_id,
	    'default'::text as project_id,target.record_id,'rnt_'||repeat('d',64) as notification_id,
	    'usr_restore'::text as recipient_user_id,'telegram'::text as channel,'restore'::text as binding_id,
	    1::bigint as source_version,1::bigint as authorization_epoch,0::bigint as record_fence_epoch,
	    now() as started_at,1::bigint as outbox_row_id,'restore'::text as owner_id,1::bigint as owner_generation,
	    now()+interval '1 hour' as owner_expires_at,now()+interval '2 hours' as event_expires_at
	  from target
	), inserted as (
	  insert into public.record_notification_delivery_starts
	    (delivery_id,attempt_no,attempt_id,project_id,record_id,notification_id,recipient_user_id,channel,binding_id,
	     source_version,authorization_epoch,record_fence_epoch,started_at,outbox_row_id,owner_id,owner_generation,owner_expires_at,event_expires_at,correlation_digest)
	  select s.*,record_platform_internal.record_external_delivery_correlation(to_jsonb(s),s.attempt_no::bigint,s.started_at) from s
	  returning *
	) `
}
