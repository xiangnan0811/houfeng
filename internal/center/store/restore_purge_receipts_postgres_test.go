package store

import (
	"context"
	"testing"
)

func testRestoredReceiptDamage(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, recordID string) {
	t.Helper()
	var operation string
	if err := f.Data.platform.db.QueryRow(ctx, `select o.operation_id from public.record_purge_operations o join public.deletion_reservations r on r.reservation_id=o.reservation_id where o.deletion_contract_version=2 and r.object_id=$1`, recordID).Scan(&operation); err != nil {
		t.Fatalf("find restored terminal operation: %v", err)
	}
	baseline, err := f.Data.platform.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateRestoredPurgeReceipts(ctx, baseline); err != nil {
		_ = baseline.Rollback(ctx)
		t.Fatalf("valid restored receipts rejected: %v", err)
	}
	if err := baseline.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, query string
	}{
		{"core", `update public.record_core_purge_receipts set receipt_digest=set_byte(receipt_digest,0,get_byte(receipt_digest,0) # 1) where operation_id=$1`},
		{"attachment marker", `update public.attachment_purge_receipts set receipt_digest=set_byte(receipt_digest,0,get_byte(receipt_digest,0) # 1) where operation_id=$1 and surface_kind='logical_attachment'`},
		{"attachment manifest", `update public.attachment_purge_preparations set workspace_digest=set_byte(workspace_digest,0,get_byte(workspace_digest,0) # 1) where operation_id=$1`},
		{"evidence", `update public.evidence_purge_receipts set receipt_digest=set_byte(receipt_digest,0,get_byte(receipt_digest,0) # 1) where operation_id=$1 and surface_kind='record_evidence'`},
		{"markdown", `update public.record_markdown_client_purge_receipts set receipt_digest=set_byte(receipt_digest,0,get_byte(receipt_digest,0) # 1) where operation_id=$1`},
		{"search surface", `update public.record_search_purge_receipts set removed_surface_digest=set_byte(removed_surface_digest,0,get_byte(removed_surface_digest,0) # 1) where operation_id=$1`},
		{"activity", `update public.record_activity_purge_receipts set receipt_digest=set_byte(receipt_digest,0,get_byte(receipt_digest,0) # 1) where operation_id=$1`},
		{"comparison", `update public.record_comparison_purge_receipts set receipt_digest=set_byte(receipt_digest,0,get_byte(receipt_digest,0) # 1) where operation_id=$1`},
		{"collaboration", `update public.record_collaboration_purge_receipts set receipt_digest=set_byte(receipt_digest,0,get_byte(receipt_digest,0) # 1) where operation_id=$1`},
		{"portability", `update public.record_portability_purge_receipts set receipt_digest=set_byte(receipt_digest,0,get_byte(receipt_digest,0) # 1) where operation_id=$1`},
		{"missing receipt", `delete from public.record_search_purge_receipts where operation_id=$1`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := f.Data.platform.db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `set local session_replication_role=replica`); err != nil {
				t.Fatal(err)
			}
			changed, err := tx.Exec(ctx, tc.query, operation)
			if err != nil {
				t.Fatal(err)
			}
			if changed.RowsAffected() != 1 {
				t.Fatalf("damage affected %d rows", changed.RowsAffected())
			}
			if err := validateRestoredPurgeReceipts(ctx, tx); err == nil {
				t.Fatal("restored damaged receipt was accepted")
			}
		})
	}
}
