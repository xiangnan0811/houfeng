package migrate

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// These directly seeded rows exercise database guards, not deletion issuer acceptance.
func TestPostgresIntegrationRecordDeletionGuardMatrix(t *testing.T) {
	ctx := context.Background()
	db := openTemporaryPostgresDatabase(t, ctx)
	applyPostgresMigrationsThrough(t, ctx, db, recordDeletionSuccessorMigration)
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatalf("execute fixture statement: %v", err)
		}
	}
	reject := func(name, sql string, wantMessage ...string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, err = sp.Exec(ctx, sql)
			requirePostgresSQLState(t, err, "55000")
			if len(wantMessage) != 0 {
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Message != wantMessage[0] {
					t.Fatalf("PostgreSQL error = %v, want message %q", err, wantMessage[0])
				}
			}
			if err := sp.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
	exec(`insert into public.deletion_reservations
		(reservation_id,object_kind,object_id,deletion_token_commitment,request_fingerprint,state,fence_epoch,
		 expires_at,completed_at,actor_scope_digest,preview_binding_digest,preview_current_revision_id,preview_lock_version,
		 preview_authorization_epoch,preview_content_delivery_epoch,adapter_readiness_digest,adapter_preview_digest,deletion_contract_version)
		values ('drs_guard','record','rec_guard',decode(repeat('11',32),'hex'),decode(repeat('11',32),'hex'),'committed',1,
		 clock_timestamp()+interval '1 hour',clock_timestamp(),decode(repeat('11',32),'hex'),decode(repeat('11',32),'hex'),
		 'rrv_guard',1,1,0,decode(repeat('11',32),'hex'),decode(repeat('11',32),'hex'),2)`)
	exec(`insert into public.deletion_reservations
		(reservation_id,object_kind,object_id,deletion_token_commitment,request_fingerprint,state,expires_at,completed_at,recovery_replayed)
		values ('drs_legacy','record','rec_legacy',decode(repeat('22',32),'hex'),decode(repeat('22',32),'hex'),
		 'committed',now()+interval '1 hour',now(),true)`)
	exec(`insert into public.record_purge_operations
		(operation_id,reservation_id,operation_state,deployment_id,actor_id,reason_code,deletion_contract_version,owner_id,owner_generation,owner_expires_at)
		values ('rpo_guard','drs_guard','online_purging','dp-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
		 'usr_guard','user_confirmed',2,'guard_worker',1,clock_timestamp()+interval '1 hour')`)
	exec(`insert into public.record_purge_operations
		(operation_id,reservation_id,operation_state,ledger_sequence,ledger_entry_hash,completed_at,deployment_id,actor_id,
		 reason_code,deletion_contract_version,ledger_entry_type,witness_proof_digest,release_epoch)
		values ('rpo_legacy','drs_legacy','not_committed',1,decode(repeat('33',32),'hex'),now(),
		 'dp-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','usr_guard','user_confirmed',1,
		 'attempt_not_committed',decode(repeat('44',32),'hex'),1)`)
	reject("reservation_version_mismatch", `insert into public.record_purge_operations
		(operation_id,reservation_id,operation_state,deployment_id,actor_id,reason_code,deletion_contract_version)
		values ('rpo_mismatch','drs_guard','online_purging','dp-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
		 'usr_guard','user_confirmed',1)`, "record purge operation contract version does not match its reservation")
	reject("operation_version_immutable", `update public.record_purge_operations set deletion_contract_version=1 where operation_id='rpo_guard'`, "record purge operation contract version is immutable")
	reject("reservation_rebinding_mismatch", `update public.record_purge_operations set reservation_id='drs_legacy' where operation_id='rpo_guard'`, "record purge operation contract version does not match its reservation")
	gate := `insert into public.record_deletion_gates
		(operation_id,record_id,expected_lifecycle,expected_revision_id,expected_lock_version,expected_authorization_epoch,
		 fence_epoch,actor_id,actor_scope_digest,request_fingerprint,binding_digest,authorization_evidence)
		values ($1,'rec_guard','active','rrv_guard',1,1,7,'usr_guard',decode(repeat('11',32),'hex'),
		 decode(repeat('11',32),'hex'),decode(repeat('11',32),'hex'),convert_to('fixture','utf8'))`
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sp.Exec(ctx, gate, "rpo_legacy")
	requirePostgresSQLState(t, err, "55000")
	if err := sp.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	sp, err = tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, gate, "rpo_guard"); err != nil {
		t.Fatalf("insert abortable gate: %v", err)
	}
	if err := sp.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var gates, events int
	if err := tx.QueryRow(ctx, `select (select count(*) from public.record_deletion_gates), (select count(*) from public.browser_record_cleanup_events)`).Scan(&gates, &events); err != nil || gates != 0 || events != 0 {
		t.Fatalf("rolled back gate/events = %d/%d, error %v", gates, events, err)
	}
	if _, err := tx.Exec(ctx, gate, "rpo_guard"); err != nil {
		t.Fatalf("insert gate: %v", err)
	}
	var cursor int64
	var operation, record, project string
	var epoch int64
	var scopes []string
	if err := tx.QueryRow(ctx, `select cursor,operation_id,record_id,project_id,cleanup_epoch,scopes from public.browser_record_cleanup_events`).Scan(&cursor, &operation, &record, &project, &epoch, &scopes); err != nil {
		t.Fatal(err)
	}
	if operation != "rpo_guard" || record != "rec_guard" || project != "default" || epoch != 7 || !reflect.DeepEqual(scopes, []string{"markdown_draft_buffer", "markdown_workspace", "comparison_workbench", "comparison_save_attempt"}) {
		t.Fatalf("gate event mismatch: %q %q %q %d %v", operation, record, project, epoch, scopes)
	}
	reject("gate_update", `update public.record_deletion_gates set fence_epoch=8 where operation_id='rpo_guard'`)
	reject("gate_delete", `delete from public.record_deletion_gates where operation_id='rpo_guard'`)
	exec(`insert into public.record_deletion_previews
		(deletion_token_commitment,reservation_id,record_id,deployment_id,expected_lifecycle,expected_revision_id,
		 expected_lock_version,expected_authorization_epoch,content_delivery_epoch,dependency_graph_digest,processor_inventory_digest,
		 obligation_inventory_digest,adapter_readiness_digest,adapter_preview_digest,actor_id,actor_scope_digest,request_fingerprint,
		 binding_digest,authorization_evidence,expires_at)
		values (decode(repeat('11',32),'hex'),'drs_guard','rec_guard',
		 'dp-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','active','rrv_guard',1,1,0,
		 decode(repeat('11',32),'hex'),decode(repeat('11',32),'hex'),decode(repeat('11',32),'hex'),
		 decode(repeat('11',32),'hex'),decode(repeat('11',32),'hex'),'usr_guard',decode(repeat('11',32),'hex'),
		 decode(repeat('11',32),'hex'),decode(repeat('11',32),'hex'),convert_to('fixture','utf8'),clock_timestamp()+interval '1 hour')`)
	reject("preview_mutation_before_binding", `update public.record_deletion_previews set actor_id='usr_other',operation_id='rpo_guard' where reservation_id='drs_guard'`)
	exec(`update public.record_deletion_previews set operation_id='rpo_guard' where reservation_id='drs_guard'`)
	reject("preview_rebinding", `update public.record_deletion_previews set operation_id='rpo_legacy' where reservation_id='drs_guard'`)
	reject("preview_mutation", `update public.record_deletion_previews set actor_id='usr_other' where reservation_id='drs_guard'`)
	reject("preview_delete", `delete from public.record_deletion_previews where reservation_id='drs_guard'`)
	exec(`insert into public.browser_record_cleanup_targets(user_id,browser_id,record_id) values ('usr_guard','browser_guard','rec_guard')`)
	if _, err := tx.Exec(ctx, `insert into public.browser_record_cleanup_receipts(user_id,browser_id,event_cursor,operation_id,record_id,cleanup_epoch) values ('usr_guard','browser_guard',$1,'rpo_guard','rec_guard',7)`, cursor); err != nil {
		t.Fatal(err)
	}
	reject("event_update", `update public.browser_record_cleanup_events set cleanup_epoch=8 where operation_id='rpo_guard'`)
	reject("event_delete", `delete from public.browser_record_cleanup_events where operation_id='rpo_guard'`)
	reject("receipt_update", `update public.browser_record_cleanup_receipts set cleanup_epoch=8 where operation_id='rpo_guard'`)
	reject("receipt_delete", `delete from public.browser_record_cleanup_receipts where operation_id='rpo_guard'`)
	var bound string
	if err := tx.QueryRow(ctx, `select operation_id from public.record_deletion_previews where reservation_id='drs_guard'`).Scan(&bound); err != nil || bound != "rpo_guard" {
		t.Fatalf("preview binding = %q, error %v", bound, err)
	}
	if err := tx.QueryRow(ctx, `select (select count(*) from public.record_deletion_gates), (select count(*) from public.browser_record_cleanup_events)`).Scan(&gates, &events); err != nil || gates != 1 || events != 1 {
		t.Fatalf("retained gate/events = %d/%d, error %v", gates, events, err)
	}
}
