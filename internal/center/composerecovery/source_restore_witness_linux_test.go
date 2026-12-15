//go:build linux

package composerecovery

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/platformmigrate"
)

// The strict runner supplies independent PostgreSQL instances with the same
// bootstrap role and database name. No schema or role mutation is necessary.
func TestPostgresIntegrationSourceRestoreWitnessSessions(t *testing.T) {
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" {
		t.Skip("requires the strict PostgreSQL integration runner")
	}
	witnessURL := os.Getenv("HOUFENG_DELETION_WITNESS_DATABASE_URL")
	otherURL := os.Getenv("HOUFENG_DATABASE_URL")
	if witnessURL == "" || otherURL == "" {
		t.Fatal("strict runner did not supply both PostgreSQL instances")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	open := func(url string) *pgxpool.Pool {
		t.Helper()
		config, err := pgxpool.ParseConfig(url)
		if err != nil {
			t.Fatal("invalid integration connection")
		}
		// A nominal pool lifetime would expire the connection on its first
		// release. Recovery keeps the qualified session for later effects.
		config.MaxConnLifetime = time.Nanosecond
		config.MaxConnLifetimeJitter = 0
		platformmigrate.PinSourceRecoverySession(config)
		pool, err := pgxpool.NewWithConfig(ctx, config)
		if err != nil {
			t.Fatal("cannot open integration connection")
		}
		t.Cleanup(pool.Close)
		return pool
	}
	bootstrap := open(witnessURL)
	reader := open(witnessURL)
	other := open(otherURL)
	if err := sourceRestoreSameW2Sessions(ctx, bootstrap, sourceRestoreWitnessParticipant{pool: reader}); err != nil {
		t.Fatal("same-instance witness sessions rejected")
	}
	if err := sourceRestoreSameW2Sessions(ctx, bootstrap, sourceRestoreWitnessParticipant{pool: other}); err == nil {
		t.Fatal("different PostgreSQL instance accepted as witness")
	}
	var readerPID int32
	if err := reader.QueryRow(ctx, `select pg_catalog.pg_backend_pid()`).Scan(&readerPID); err != nil {
		t.Fatal("cannot inspect pinned session")
	}
	var terminated bool
	if err := bootstrap.QueryRow(ctx, `select pg_catalog.pg_terminate_backend($1)`, readerPID).Scan(&terminated); err != nil || !terminated {
		t.Fatal("cannot terminate pinned session")
	}
	if err := sourceRestoreSameW2Sessions(ctx, bootstrap, sourceRestoreWitnessParticipant{pool: reader}); err == nil {
		t.Fatal("replacement connection accepted after witness proof")
	}
}
