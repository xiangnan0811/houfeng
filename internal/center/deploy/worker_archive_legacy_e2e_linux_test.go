//go:build linux

package deploy

import (
	"context"
	"testing"

	"houfeng/internal/center/attachments"
)

// A V1 operation is outside the new V2 guard. Keep the synthetic row inside
// a rolled-back transaction in the isolated fixture database.
func (c *workerArchiveCut) assertLegacyClassifier(t *testing.T) {
	t.Helper()
	tx, err := c.classifierPool.Begin(c.f.ctx)
	if err != nil {
		t.Fatal("begin legacy classifier fixture")
	}
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(c.f.ctx, `insert into public.deletion_reservations
		(reservation_id,project_id,object_kind,object_id,deletion_token_commitment,request_fingerprint,state,fence_epoch,owner_id,owner_generation,owner_expires_at,expires_at,actor_scope_digest,preview_binding_digest,preview_current_revision_id,preview_lock_version,preview_authorization_epoch,preview_content_delivery_epoch,preview_dependency_graph_digest,preview_backup_inventory_digest,preview_processor_inventory_digest,adapter_readiness_digest,adapter_preview_digest,preview_witness_sequence,preview_witness_entry_hash,deletion_contract_version)
		values ('drs_classifierlegacy','default','record','rec_classifierlegacy',decode(repeat('ab',32),'hex'),decode(repeat('ab',32),'hex'),'fenced',1,'classifier_fixture',1,now()+interval '1 hour',now()+interval '1 hour',decode(repeat('ab',32),'hex'),decode(repeat('ab',32),'hex'),'rrv_classifierlegacy',1,1,0,decode(repeat('ab',32),'hex'),decode(repeat('ab',32),'hex'),decode(repeat('ab',32),'hex'),decode(repeat('ab',32),'hex'),decode(repeat('ab',32),'hex'),1,decode(repeat('ab',32),'hex'),1);
		insert into public.record_purge_operations
		(operation_id,reservation_id,project_id,operation_state,ledger_sequence,ledger_entry_hash,deployment_id,actor_id,reason_code,deletion_contract_version,ledger_entry_type,witness_proof_digest,owner_id,owner_generation,owner_expires_at)
		values ('rpo_classifierlegacy','drs_classifierlegacy','default','online_purging',1,decode(repeat('ab',32),'hex'),'dp-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','usr_classifier','user_confirmed',1,'delete_commit',decode(repeat('ab',32),'hex'),'classifier_fixture',1,now()+interval '1 hour')`)
	if err != nil {
		t.Fatalf("seed legacy classifier fixture: %v", err)
	}
	var n attachments.LocalNamespace
	if err := tx.QueryRow(c.f.ctx, `select namespace_id::text,current_incarnation_id::text from public.local_blob_namespaces`).Scan(&n.NamespaceID, &n.IncarnationID); err != nil {
		t.Fatal("load legacy classifier namespace")
	}
	if err := composeRestoreClassify(c.f.ctx, tx, n); err != nil {
		t.Fatalf("legacy operation rejected: %v", err)
	}
	t.Log("verified V1 operation remains eligible for classifier")
}
