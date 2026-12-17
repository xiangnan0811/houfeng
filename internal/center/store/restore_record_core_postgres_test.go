package store

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// testRestoredCoreDamage runs against the terminal C88 restored fixture. Each
// mutation is confined to a rolled-back transaction on the test owner pool.
func testRestoredCoreDamage(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, recordID string) {
	t.Helper()
	cases := []struct {
		name string
		sql  string
	}{
		{"preview identity", `update public.record_deletion_previews p set actor_scope_digest=set_byte(p.actor_scope_digest,0,get_byte(p.actor_scope_digest,0) # 1)
			where p.record_id=$1 and p.operation_id is not null`},
		{"terminal owner", `update public.deletion_reservations r set owner_generation=1
			from public.record_deletion_gates g where g.record_id=$1 and r.reservation_id=(select o.reservation_id from public.record_purge_operations o where o.operation_id=g.operation_id)`},
		{"aggregate", `update public.record_purge_operations o set receipt_digest=set_byte(o.receipt_digest,0,get_byte(o.receipt_digest,0) # 1)
			from public.record_deletion_gates g where g.record_id=$1 and o.operation_id=g.operation_id`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := f.Data.platform.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
			if err != nil {
				t.Fatalf("begin corruption test: %v", err)
			}
			defer tx.Rollback(ctx)
			if err := validateRestoredRecordCore(ctx, tx); err != nil {
				t.Fatalf("valid restored core rejected: %v", err)
			}
			// The database owner simulates a damaged archive, including changes
			// that normal immutable-row triggers correctly prevent.
			if _, err := tx.Exec(ctx, `set local session_replication_role = replica`); err != nil {
				t.Fatalf("prepare corruption test: %v", err)
			}
			result, err := tx.Exec(ctx, tc.sql, recordID)
			if err != nil || result.RowsAffected() != 1 {
				t.Fatalf("apply corruption rows=%d: %v", result.RowsAffected(), err)
			}
			if err := validateRestoredRecordCore(ctx, tx); err == nil {
				t.Fatal("damaged restored core was accepted")
			}
		})
	}
}
