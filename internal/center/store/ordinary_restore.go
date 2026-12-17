package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// RecoverOrdinaryRestoredRecords runs inside the authenticated C88 local
// restore participant's private transaction. The caller must roll back on
// error. A false result without an error preserves legacy-incomplete evidence.
func RecoverOrdinaryRestoredRecords(ctx context.Context, tx pgx.Tx) (bool, error) {
	complete, err := RecoverRestoredEvidence(ctx, tx)
	if err != nil {
		return false, err
	}
	// Validate only facts at the archive cut. Live deletion eligibility can
	// change after capture, for example when a retained export expires.
	if err := validateRestoredRecordCore(ctx, tx); err != nil {
		return false, fmt.Errorf("restore record core: %w", err)
	}
	if err := validateRestoredPurgeReceipts(ctx, tx); err != nil {
		return false, fmt.Errorf("restore purge receipts: %w", err)
	}
	if err := validateRestoredCollaboration(ctx, tx); err != nil {
		return false, fmt.Errorf("restore collaboration: %w", err)
	}
	if err := validateRestoredPortability(ctx, tx); err != nil {
		return false, fmt.Errorf("restore portability: %w", err)
	}
	return complete, nil
}
