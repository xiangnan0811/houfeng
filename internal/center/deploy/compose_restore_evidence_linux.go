//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/store"
)

// RecoverComposeRestoredEvidence runs only in the isolated restore participant.
// The host has verified the exact database container and the namespace readback.
// The existing evidence outcome is published only after the other ordinary
// record checks have passed in the same transaction.
func RecoverComposeRestoredEvidence(ctx context.Context) (bool, error) {
	if ctx == nil || os.Getuid() != 0 || os.Geteuid() != 0 {
		return false, errors.New("restore participant requires root")
	}
	intent, err := composeRestoreReadIntent()
	if err != nil {
		return false, fmt.Errorf("restore intent: %w", err)
	}
	state, err := recordauthority.LoadComposeState("/var/lib/houfeng/records-authority")
	if err != nil || state.MembershipVersion != 2 || state.MembershipRotation == nil || recordauthority.VerifyActivationReceipt("/var/lib/houfeng/records-authority", state) != nil || recordauthority.VerifyMembershipRotationReceipt("/var/lib/houfeng/records-authority", state) != nil || string(state.DeploymentID) != intent.DeploymentID {
		return false, errors.New("restore authority identity mismatch")
	}
	published, err := os.ReadFile("/var/lib/houfeng/center-config/deployment-id")
	if err != nil || string(published) != intent.DeploymentID+"\n" {
		return false, errors.New("restore published deployment identity mismatch")
	}
	password, err := composeRestoreReadFile(composeRestoreMigratorPassword, 10002, 0400, 4096)
	if err != nil || !validComposePassword(string(password)) {
		clear(password)
		return false, errors.New("restore migrator credential unavailable")
	}
	defer clear(password)
	pool, err := openComposePostgres(ctx, composePostgresEndpoint{Host: composeDatabaseHost, Port: composeDatabasePort, Database: composeDatabaseName, Role: composeMigratorRole, Password: string(password)})
	if err != nil {
		return false, fmt.Errorf("restore database connection: %w", err)
	}
	defer pool.Close()
	if err = composeRestoreVerifyCurrent(ctx, pool, state, ""); err != nil {
		return false, err
	}
	if err = restoreComposeLocalNamespace(ctx, pool, composeNamespaceRoot, composeNamespaceIdentityDir, intent, true); err != nil {
		return false, err
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	if err = composeRestoreQualify(ctx, tx, intent); err != nil {
		return false, err
	}
	var others bool
	if err = tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_stat_activity where backend_type='client backend' and datname=current_database() and pid<>pg_backend_pid() and state is distinct from 'idle') or exists(select 1 from pg_catalog.pg_prepared_xacts where database=current_database())`).Scan(&others); err != nil || others {
		return false, errors.New("restore database has active clients or prepared transactions")
	}
	complete, err := store.RecoverOrdinaryRestoredRecords(ctx, tx)
	if err != nil {
		return false, err
	}
	if intent.DisasterRecovery {
		var excluded []string
		if err = json.Unmarshal([]byte(intent.ExcludedSessions), &excluded); err != nil {
			return false, errors.New("invalid disaster recovery session selection")
		}
		if err = store.RecoverOrdinaryDisasterAgents(ctx, tx, intent.OperationID, excluded); err != nil {
			return false, fmt.Errorf("restore Agent disaster recovery: %w", err)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return complete, nil
}
