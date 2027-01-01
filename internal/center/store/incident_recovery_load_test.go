package store

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/incidents"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/settings"
	"houfeng/internal/center/syncing"
	"houfeng/internal/center/targets"
	"houfeng/internal/contracts/agentapi"
)

// Compare only the read paths on the same recovery schedule. Keep HTTP,
// admission, projections, CAS and delivery common to both runs.
type recoveryWideReads struct {
	*PostgresMonitoringInstanceRepository
	*PostgresTargetRepository
	*PostgresSettingsRepository
}

func (w recoveryWideReads) ListIncidentMonitoringInstanceIDs(ctx context.Context) ([]string, error) {
	rows, err := w.ListMonitoringInstances(ctx)
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.MonitoringInstanceID
	}
	return ids, err
}
func (w recoveryWideReads) ListIncidentTargetIDs(ctx context.Context) ([]string, error) {
	rows, err := w.ListTargets(ctx)
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.TargetID
	}
	return ids, err
}
func (w recoveryWideReads) GetIncidentTargetState(ctx context.Context, id string) (targets.TargetRecord, error) {
	return w.GetTarget(ctx, id)
}
func (w recoveryWideReads) GetSettings(ctx context.Context) (settings.CenterSettings, error) {
	_, exists, err := w.GetEffectiveIncidentDefaults(ctx)
	if err != nil {
		return settings.CenterSettings{}, err
	}
	if !exists {
		if _, err := w.PostgresSettingsRepository.GetSettings(ctx); err != nil {
			return settings.CenterSettings{}, err
		}
	}
	return w.PostgresSettingsRepository.GetSettings(ctx)
}

type recoveryQueryCounter struct{ atomic.Int64 }

func (c *recoveryQueryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.Add(1)
	return ctx
}
func (*recoveryQueryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Hold the first target mutation until all ACKs and a competing periodic
// projection have completed. A single evaluation permit fixes the interleaving.
type recoveryWriter struct {
	*PostgresIncidentRepository
	ready, resume chan struct{}
	blocked       bool
}

func (w *recoveryWriter) ApplyIncidentMutation(ctx context.Context, m incidents.IncidentMutation) error {
	if !w.blocked && m.ObjectType == incidents.ObjectTypeTarget {
		w.blocked = true
		close(w.ready)
		select {
		case <-w.resume:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return w.PostgresIncidentRepository.ApplyIncidentMutation(ctx, m)
}

// RunIncidentRecoveryLoad takes the HTTP adapter from store_test to keep the
// production handlers -> store dependency one-way.
func RunIncidentRecoveryLoad(t *testing.T, serve func(*testing.T, context.Context, *syncing.Service, syncing.PostSyncProcessor, *diagnostics.Alerts, *diagnostics.Sync, int32) (http.Handler, func())) {
	var wideQueries int64
	for _, mode := range []string{"wide", "narrow"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			fixture := newRecordsPostgresFixture(t, ctx)
			prefixes := []string{"restore", "restore_pending"}
			for _, prefix := range prefixes {
				seedSyncInterleavingFixture(t, ctx, fixture, prefix, monitoringinstances.LifecycleInUse)
			}
			cfg := fixture.directRoleConfig(t, fixture.runtime, "incident-recovery")
			var queries recoveryQueryCounter
			cfg.MaxConns, cfg.ConnConfig.Tracer = 2, &queries
			pool, err := pgxpool.NewWithConfig(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			mi, tg := NewPostgresMonitoringInstanceRepository(pool), NewPostgresTargetRepository(pool)
			sr := NewPostgresSettingsRepository(pool, settings.DeploymentDefaults{})
			var hosts incidents.MonitoringInstanceRepository = mi
			var objects incidents.TargetRepository = tg
			var policy incidents.SettingsRepository = sr
			if mode == "wide" {
				w := recoveryWideReads{mi, tg, sr}
				hosts, objects, policy = w, w, w
			}
			var alerts diagnostics.Alerts
			var slots diagnostics.Sync
			notifier := &syncInterleavingNotifier{}
			makeService := func(writer incidents.MutationWriter) *incidents.Service {
				svc := incidents.NewSettingsBackedService(hosts, objects, incidents.NewPostgresSnapshotReader(pool), writer, notifier, policy, nil, 5*time.Second, time.Minute)
				svc.SetDiagnostics(&alerts)
				return svc
			}
			writer := &recoveryWriter{PostgresIncidentRepository: NewPostgresIncidentRepository(pool), ready: make(chan struct{}), resume: make(chan struct{})}
			h, drain := serve(t, ctx, syncing.NewService(NewPostgresSyncRepository(pool)), makeService(writer), &alerts, &slots, cfg.MaxConns)
			now := time.Now().UTC().Truncate(time.Microsecond)
			for seq := int64(1); seq <= 3; seq++ {
				for i, prefix := range prefixes {
					live, backfill := syncInterleavingBatches(prefix)
					b := backfill
					if seq == 3 {
						b = live
						b.Observations.HostSamples[0].DiskUsedPct = 99
					}
					at := now.Add(time.Duration(seq-3) * time.Minute)
					b.BatchSequence, b.AllocatedThrough, b.IPQualityReports = seq, seq, nil
					b.Heartbeats[0].ObservedAt, b.Observations.HostSamples[0].ObservedAt = at, at
					b.Observations.ProbeObservations = b.Observations.ProbeObservations[:1]
					probe := &b.Observations.ProbeObservations[0]
					probe.TargetID, probe.ProbeItemID, probe.ObservedAt = "tg_restore", "pb_restore", at
					body, err := json.Marshal(syncFixtureDTO(prepareSyncFixture(b)))
					if err != nil {
						t.Fatal(err)
					}
					req := httptest.NewRequestWithContext(ctx, http.MethodPost, agentapi.SyncPath, bytes.NewReader(body))
					req.Header.Set("Authorization", "Bearer "+b.SyncToken)
					req.Header.Set(agentapi.SyncProtocolHeader, "2")
					w := httptest.NewRecorder()
					h.ServeHTTP(w, req)
					if w.Code != 200 {
						t.Fatalf("batch %d host %d: HTTP %d %s", seq, i, w.Code, w.Body.String())
					}
					if i == 0 && seq == 1 {
						select {
						case <-writer.ready:
						case <-time.After(5 * time.Second):
							t.Fatalf("target guard not reached: %+v", alerts.Snapshot())
						}
					}
				}
			}
			blocked := slots.Snapshot()
			if blocked.Inflight != 6 || blocked.SlotOwnership.TaskOnly != 6 {
				t.Fatalf("leases after ACK: %+v", blocked)
			}
			if err := makeService(writer.PostgresIncidentRepository).EvaluatePeriodicState(ctx, now); err != nil {
				t.Fatal(err)
			}
			close(writer.resume)
			drain()
			a, s := alerts.Snapshot(), slots.Snapshot()
			if a.Completed != 6 || a.Failed != 0 || a.ProjectionConflicts.PostSync.Target.Retries != 1 || a.Exhausted != 0 || s.Inflight != 0 || s.Recorded != 6 {
				t.Fatalf("alerts=%+v sync=%+v", a, s)
			}
			for _, prefix := range prefixes {
				raw := readSyncInterleavingRawState(t, ctx, fixture, prefix)
				if raw.syncBatchCount != 3 || raw.heartbeatBackfilled != 2 || raw.probeCount != 3 || raw.eventCount != 1 || raw.notificationCount != 1 {
					t.Fatalf("%s recovery evidence: %+v", prefix, raw)
				}
			}
			if len(notifier.messages) != 2 {
				t.Fatalf("expected two disk alerts, got %d", len(notifier.messages))
			}
			q := queries.Load()
			t.Logf("pgx queries=%d pool empty waits=%d slot peak=%d conflicts=%d exhausted=%d sends=%d", q, pool.Stat().EmptyAcquireCount(), s.PeakInflight, a.Conflicts, a.Exhausted, len(notifier.messages))
			if mode == "wide" {
				wideQueries = q
			} else if wideQueries != 0 && q >= wideQueries {
				t.Fatalf("recovery queries %d >= %d", q, wideQueries)
			}
		})
	}
}
