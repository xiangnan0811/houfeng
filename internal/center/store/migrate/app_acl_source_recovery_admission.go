package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/attachments"
)

// The function is checked as part of the exact C85 catalog before it is called.
// It binds the current direct principal and active physical recovery anchor to
// the current C85 manifest and opened launch in the same transaction.
func verifySourceRecoveryRuntimeAnchor(ctx context.Context, tx pgx.Tx, _ AppACLManifestPersistedV1) error {
	boot, err := attachments.LiveLocalBootID()
	if err != nil {
		return fmt.Errorf("read source recovery boot: %w", err)
	}
	var admitted bool
	if err := tx.QueryRow(ctx, `select public.source_compose_recovery_admit($1::uuid)`, boot).Scan(&admitted); err != nil {
		return fmt.Errorf("read source recovery admission: %w", err)
	}
	if !admitted {
		return fmt.Errorf("source recovery anchor is not active for this launch")
	}
	return nil
}
