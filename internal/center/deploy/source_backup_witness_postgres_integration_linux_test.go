//go:build linux

package deploy

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestPostgresIntegrationSourceBackupWitnessSessions(t *testing.T) {
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set HOUFENG_POSTGRES_INTEGRATION=1 through the strict PostgreSQL runner")
	}
	witnessURL := os.Getenv("HOUFENG_DELETION_WITNESS_DATABASE_URL")
	appURL := os.Getenv("HOUFENG_DATABASE_URL")
	if os.Getenv("HOUFENG_RECORD_PLATFORM_EPHEMERAL_OWNER") == "" || os.Getenv("HOUFENG_RECORDS_RUN_ID") == "" || witnessURL == "" || appURL == "" {
		t.Fatal("requires ownership-checked independent APP and W2 databases")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bootstrap, err := sourceBackupPinnedWitnessPool(ctx, witnessURL)
	if err != nil {
		t.Fatal(err)
	}
	defer bootstrap.Close()
	same, err := sourceBackupPinnedWitnessPool(ctx, witnessURL)
	if err != nil {
		t.Fatal(err)
	}
	defer same.Close()
	provisioner, err := sourceBackupPinnedWitnessPool(ctx, witnessURL)
	if err != nil {
		t.Fatal(err)
	}
	defer provisioner.Close()
	other, err := sourceBackupPinnedWitnessPool(ctx, appURL)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := sourceBackupSameWitness(ctx, bootstrap, same, provisioner); err != nil {
		t.Fatalf("same W2 sessions rejected: %v", err)
	}
	if err := sourceBackupSameWitness(ctx, bootstrap, same, other); err == nil {
		t.Fatal("accepted a management session on a different PostgreSQL instance")
	}
	conn, err := same.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Conn().Close(ctx); err != nil {
		conn.Release()
		t.Fatal(err)
	}
	conn.Release()
	probeCtx, probeCancel := context.WithTimeout(ctx, time.Second)
	defer probeCancel()
	if err := same.Ping(probeCtx); err == nil {
		t.Fatal("reconnected after the verified W2 session was closed")
	}
}
