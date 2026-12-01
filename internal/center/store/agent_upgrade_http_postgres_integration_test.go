package store_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/agentupgrade"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/store"
	"houfeng/internal/center/syncing"
	"houfeng/internal/contracts/agentapi"
	upgradeapi "houfeng/internal/contracts/agentupgrade"
)

func TestPostgresIntegrationAgentUpgradeReportPreservesReplay(t *testing.T) {
	store.RunAgentReplayWindowAcceptance(t, func(pool *pgxpool.Pool, request agentapi.SyncRequest) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, `update monitoring_instances set monitoring_status=$2,lifecycle_status=$3 where monitoring_instance_id=$1`, request.MonitoringInstanceID, monitoringinstances.MonitoringEnabled, monitoringinstances.LifecycleInUse); err != nil {
			t.Fatal(err)
		}
		const version = "v1.30.0"
		now := time.Now().UTC()
		heartbeat := request.Heartbeats[0]
		heartbeat.ObservedAt = now
		heartbeat.AgentVersion = version
		heartbeat.IsBackfilled = false
		request.Heartbeats = []agentapi.MonitoringInstanceHeartbeat{heartbeat}
		request.HostSamples = []agentapi.HostSamplePayload{{
			ObservedAt: now, AgentVersion: version + agentapi.HostNetworkUplinkVersionSuffix,
			Fingerprint: heartbeat.Fingerprint, SyncBatchID: heartbeat.SyncBatchID,
			MemTotalBytes: 4096, MemAvailableBytes: 1024,
		}}
		report := upgradeapi.SignedHostReport{Body: upgradeapi.HostReport{
			Challenge: upgradeapi.LiveChallenge(request.SessionID, request.ProducerID, request.LiveSignal.Sequence),
			Version:   version, State: "committed",
		}}
		reportBytes, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		repository := store.NewPostgresSyncRepository(pool)
		exchanges := make(chan agentupgrade.SyncInput, 2)
		repository.SetAgentUpgradeExchange(func(ctx context.Context, tx pgx.Tx, in agentupgrade.SyncInput) (*upgradeapi.SyncDirective, error) {
			var saved int
			if err := tx.QueryRow(ctx, `select count(*) from host_samples where monitoring_instance_id=$1 and sync_batch_id=$2`, in.InstanceID, heartbeat.SyncBatchID).Scan(&saved); err != nil {
				return nil, err
			}
			// An upgrade query failure may not roll back the ordinary sync facts.
			if saved != 1 {
				in.RecordedSample = false
			}
			exchanges <- in
			_, err := tx.Exec(ctx, `select 1 / 0`)
			return nil, err
		})
		serve := handlers.AgentSync(syncing.NewService(repository))
		post := func(header string) agentapi.SyncResponse {
			t.Helper()
			payload, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			incoming := httptest.NewRequest(http.MethodPost, agentapi.SyncPath, bytes.NewReader(payload)).WithContext(ctx)
			incoming.Header.Set("Authorization", "Bearer "+request.SyncToken)
			incoming.Header.Set(agentapi.SyncProtocolHeader, "2")
			incoming.Header.Set(upgradeapi.ReportHeader, header)
			result := httptest.NewRecorder()
			serve.ServeHTTP(result, incoming)
			if result.Code != http.StatusOK {
				t.Fatalf("sync HTTP %d: %s", result.Code, result.Body)
			}
			var ack agentapi.SyncResponse
			if err := json.Unmarshal(result.Body.Bytes(), &ack); err != nil {
				t.Fatal(err)
			}
			return ack
		}
		header := base64.RawURLEncoding.EncodeToString(reportBytes)
		ack := post(header)
		if ack.Disposition != agentapi.SyncDispositionRecorded || ack.Upgrade != nil {
			t.Fatalf("ordinary facts were not recorded independently: %+v", ack)
		}
		select {
		case in := <-exchanges:
			if !in.FreshLive || !in.Eligible || !in.RecordedSample || in.SampleVersion != version || in.BatchDigest != ack.BatchDigest || in.Report.Body.Challenge != report.Body.Challenge {
				t.Fatalf("exchange received incorrect sync evidence: %+v", in)
			}
		default:
			t.Fatal("eligible recorded sync did not reach the upgrade exchange")
		}
		replay := post(header)
		if replay.Disposition != agentapi.SyncDispositionExactDuplicate || replay.BatchDigest != ack.BatchDigest || len(exchanges) != 0 {
			t.Fatalf("duplicate sync reprocessed or changed its digest: %+v", replay)
		}
	})
}
