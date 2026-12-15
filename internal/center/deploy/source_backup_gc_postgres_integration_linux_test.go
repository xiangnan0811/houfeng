//go:build linux

package deploy

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func sourceBackupScratchDatabase(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set HOUFENG_POSTGRES_INTEGRATION=1 through the strict PostgreSQL runner")
	}
	url := os.Getenv("HOUFENG_DATABASE_URL")
	if os.Getenv("HOUFENG_RECORD_PLATFORM_EPHEMERAL_OWNER") == "" || os.Getenv("HOUFENG_RECORDS_RUN_ID") == "" || url == "" {
		t.Fatal("requires the ownership-checked isolated PostgreSQL runner")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	config, err := pgxpool.ParseConfig(url)
	if err != nil || config.ConnConfig.User != "postgres" {
		t.Fatal("requires a direct postgres bootstrap connection")
	}
	admin, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	assertComposeIntegrationFixtureHasNoProductionState(t, ctx, admin)
	fixture := uniqueComposeIntegrationConfig(t, config.ConnConfig.Password)
	database := pgx.Identifier{fixture.DatabaseName}.Sanitize()
	if _, err := admin.Exec(ctx, "create database "+database); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "drop database "+database); err != nil {
			t.Errorf("drop isolated database: %v", err)
		}
	})
	targetConfig := config.Copy()
	targetConfig.ConnConfig.Database = fixture.DatabaseName
	pool, err := pgxpool.NewWithConfig(ctx, targetConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return ctx, pool
}

func TestPostgresIntegrationSourceBackupFinalGCEligibility(t *testing.T) {
	ctx, pool := sourceBackupScratchDatabase(t)
	if _, err := pool.Exec(ctx, `create table public.blob_gc_deletions (
		namespace_id text, incarnation_id text, deletion_state text, backend_kind text,
		local_contract_version integer, purge_mode text, operation_id text)`); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		row    string
		reject bool
	}{
		{"supported pending", `('n','i','pending','local',2,'ordinary',null)`, false},
		{"completed unsupported", `('n','old','completed','local',1,'ordinary','operation')`, false},
		{"unrelated namespace", `('other','old','pending','local',1,'ordinary','operation')`, false},
		{"different incarnation", `('n','old','pending','local',2,'ordinary',null)`, true},
		{"unsupported contract", `('n','i','pending','local',1,'ordinary',null)`, true},
		{"operation linked", `('n','i','pending','local',2,'ordinary','operation')`, true},
		{"unknown contract", `('n','i','pending','local',null,'ordinary',null)`, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(context.Background())
			if _, err := tx.Exec(ctx, `insert into public.blob_gc_deletions values `+test.row); err != nil {
				t.Fatal(err)
			}
			err = sourceBackupFinalGCCheck(ctx, tx, "n", "i")
			if (err != nil) != test.reject {
				t.Fatalf("rejected = %v; want %v", err != nil, test.reject)
			}
		})
	}
}
