package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/store"
)

func TestCenterDiagnosticsColdStartDoesNotAcquireOrExposeDSN(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://test:private-sentinel@127.0.0.1:1/test?pool_max_conns=7&pool_min_conns=0")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	d := centerDiagnostics{version: "v1.test", started: time.Now().Add(-90 * time.Second), pool: pool,
		storage: store.NewDiagnosticSampler(pool), local: diagnostics.NewLocal(nil)}
	d.sync.Record(diagnostics.SyncEvent{Outcome: "success", LiveInstance: "private-sentinel"})
	s := d.snapshot()
	if s.Version != d.version || s.Uptime < 90 || s.Pool.Max != 7 || s.Sync.ActiveAgents != 1 || s.Receiver.Status != "unknown" || s.Storage.Status != "pending" {
		t.Fatalf("incorrect process snapshot: %+v", s)
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), "private-sentinel") || pool.Stat().AcquireCount() != 0 || pool.Stat().CanceledAcquireCount() != 0 {
		t.Fatalf("snapshot must be private and use no database connections: %v", err)
	}
	for _, want := range []string{`"tables":[]`, `"history":[]`, `"interfaces":[]`, `"last_success_at":null`, `"database_bytes":null`, `"filesystem":null`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("missing cold start representation %s in %s", want, b)
		}
	}
}
