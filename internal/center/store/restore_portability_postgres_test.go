package store

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// testRestoredPortabilityDamage runs against the terminal C88 capability cut.
// The outer rollback preserves the fixture for subsequent recovery checks.
func testRestoredPortabilityDamage(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, recordID string) {
	t.Helper()
	tx, err := f.Data.platform.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	complete, err := RecoverOrdinaryRestoredRecords(ctx, tx)
	if err != nil || !complete {
		t.Fatalf("recover valid portability cut: complete=%t err=%v", complete, err)
	}
	var purgedID string
	if err := tx.QueryRow(ctx, `select r.object_id from public.record_purge_operations op
		join public.deletion_reservations r on r.reservation_id=op.reservation_id
		where op.deletion_contract_version=2 and op.operation_state='online_purged'
		order by op.operation_id limit 1`).Scan(&purgedID); err != nil {
		t.Fatal(err)
	}
	result, err := tx.Exec(ctx, `update public.record_origins set source_record_id=$1
		where origin_id='ror_c88recoverysurvivor' and source_record_id=$2`, purgedID, recordID)
	if err != nil || result.RowsAffected() != 1 {
		t.Fatalf("damage survivor origin: rows=%d err=%v", result.RowsAffected(), err)
	}
	if _, err := RecoverOrdinaryRestoredRecords(ctx, tx); err == nil {
		t.Fatal("restore accepted an origin owned by a purged record")
	}
}
