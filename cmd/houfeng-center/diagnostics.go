package main

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/retention"
	"houfeng/internal/center/store"
)

// Only immutable snapshots cross the management API boundary. In particular,
// this handler never waits for a fresh storage sample or checks the cache disk.
type centerDiagnostics struct {
	version   string
	started   time.Time
	pool      *pgxpool.Pool
	receiver  *store.ReceiverHealthObserver
	storage   *store.DiagnosticSampler
	local     *diagnostics.Local
	retention *retention.Worker
	sync      diagnostics.Sync
	alerts    diagnostics.Alerts
}

type centerSnapshot struct {
	Version    string                       `json:"version"`
	StartedAt  time.Time                    `json:"started_at"`
	Uptime     int64                        `json:"uptime_seconds"`
	ObservedAt time.Time                    `json:"observed_at"`
	Pool       poolSnapshot                 `json:"pool"`
	Receiver   store.ReceiverSnapshot       `json:"receiver"`
	Sync       diagnostics.SyncSnapshot     `json:"sync"`
	Alerts     diagnostics.AlertSnapshot    `json:"alerts"`
	Storage    store.StorageSnapshot        `json:"storage"`
	Retention  retention.DiagnosticSnapshot `json:"retention"`
	diagnostics.LocalSnapshot
}

type poolSnapshot struct {
	Max      int32 `json:"max"`
	Total    int32 `json:"total"`
	Acquired int32 `json:"acquired"`
	Idle     int32 `json:"idle"`
	Waits    int64 `json:"waits"`
	WaitMS   int64 `json:"wait_ms"`
	Canceled int64 `json:"canceled"`
}

func (d *centerDiagnostics) snapshot() centerSnapshot {
	stat := d.pool.Stat()
	receiver := store.ReceiverSnapshot{Status: "unknown"}
	if d.receiver != nil {
		receiver = d.receiver.DiagnosticSnapshot()
	}
	snapshot := centerSnapshot{
		Version: d.version, StartedAt: d.started.UTC(),
		Pool: poolSnapshot{
			Max: stat.MaxConns(), Total: stat.TotalConns(), Acquired: stat.AcquiredConns(), Idle: stat.IdleConns(),
			Waits: stat.EmptyAcquireCount(), WaitMS: stat.EmptyAcquireWaitTime().Milliseconds(), Canceled: stat.CanceledAcquireCount(),
		},
		Receiver: receiver, Sync: d.sync.Snapshot(), Alerts: d.alerts.Snapshot(),
		Storage: d.storage.Snapshot(), Retention: d.retention.DiagnosticSnapshot(), LocalSnapshot: d.local.Snapshot(),
	}
	now := time.Now()
	snapshot.ObservedAt = now.UTC()
	snapshot.Uptime = int64(now.Sub(d.started) / time.Second)
	return snapshot
}
