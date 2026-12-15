package sourceretirement

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresIntegrationLegacyInventorySnapshot(t *testing.T) {
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set HOUFENG_POSTGRES_INTEGRATION=1 through the strict PostgreSQL runner")
	}
	url := os.Getenv("HOUFENG_DATABASE_URL")
	if os.Getenv("HOUFENG_RECORD_PLATFORM_EPHEMERAL_OWNER") == "" || os.Getenv("HOUFENG_RECORDS_RUN_ID") == "" || url == "" {
		t.Fatal("requires the ownership-checked isolated PostgreSQL runner")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig(url)
	if err != nil || config.ConnConfig.User != "postgres" {
		t.Fatal("requires a direct postgres bootstrap connection")
	}
	admin, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	name := "legacy_inventory_" + hex.EncodeToString(random[:])
	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "create database "+quoted); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(context.Background(), "drop database "+quoted); err != nil {
			t.Errorf("drop isolated database: %v", err)
		}
	}()
	config.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `create table public.deletion_witness_entries (
		sequence bigint primary key, deployment_id text not null, project_id text not null,
		object_kind text not null, object_id text not null, route text not null)`)
	if err != nil {
		t.Fatal(err)
	}
	other := "dp-" + strings.Repeat("a", 64)
	same := "dp-" + strings.Repeat("b", 64)
	if _, err := pool.Exec(ctx, `insert into public.deletion_witness_entries values
		(1, $1, 'default', 'record', 'record_1', 'record_permanent_delete')`, other); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	var first RecoveryInventory
	if err := readLegacyInventory(ctx, tx, &first); err != nil {
		t.Fatal(err)
	}
	if _, ok := first.LegacyDeployments[other]; !ok || len(first.LegacyDeployments) != 1 || len(first.LegacyBlockers) != 0 {
		t.Fatalf("record history projected incorrectly: %+v", first)
	}
	if _, err := pool.Exec(ctx, `insert into public.deletion_witness_entries values
		(2, $1, 'default', 'record', 'record_2', 'record_permanent_delete'),
		(3, $1, 'default', 'vps', 'vps_0123456789abcdef', 'source_permanent_delete'),
		(4, $2, 'default', 'vps', 'legacy_vps', 'source_permanent_delete'),
		(5, $2, 'default', 'record', 'record_3', 'source_permanent_delete')`, same, other); err != nil {
		t.Fatal(err)
	}
	var pinned RecoveryInventory
	if err := readLegacyInventory(ctx, tx, &pinned); err != nil {
		t.Fatal(err)
	}
	if _, ok := pinned.LegacyDeployments[same]; ok || len(pinned.LegacyBlockers) != 0 {
		t.Fatalf("snapshot included later history: %+v", pinned)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	freshTx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer freshTx.Rollback(context.Background())
	var fresh RecoveryInventory
	if err := readLegacyInventory(ctx, freshTx, &fresh); err != nil {
		t.Fatal(err)
	}
	if _, ok := fresh.LegacyDeployments[same]; !ok || len(fresh.LegacyDeployments) != 2 || len(fresh.LegacyBlockers) != 3 {
		t.Fatalf("fresh history projected incorrectly: %+v", fresh)
	}
	for i, want := range []struct {
		deployment, kind, id string
		unlocatable          bool
	}{
		{same, "vps", "vps_0123456789abcdef", false},
		{other, "vps", "legacy_vps", true},
		{other, "record", "record_3", true},
	} {
		got := fresh.LegacyBlockers[i]
		if got.Source.DeploymentID != want.deployment || got.Source.ProjectID != "default" || string(got.Source.Kind) != want.kind || got.Source.ID != want.id || got.Unlocatable != want.unlocatable {
			t.Errorf("legacy blocker %d = %+v; want %+v", i, got, want)
		}
	}
}
