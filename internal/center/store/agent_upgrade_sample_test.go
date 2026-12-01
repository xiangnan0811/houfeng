package store

import (
	"testing"
	"time"

	"houfeng/internal/center/observations"
	"houfeng/internal/center/syncing"
	"houfeng/internal/contracts/agentapi"
	"houfeng/internal/contracts/agentupgrade"
)

func TestUpgradeConfirmationRequiresFreshSameVersionSample(t *testing.T) {
	const version = "v1.30.0"
	const batchID = "producer:10"
	const receiveUnix = 1_800_000_000
	receivedAt := time.Unix(receiveUnix, 0).UTC()
	for _, test := range []struct {
		name, heartbeatVersion, sampleVersion, sampleBatch string
		backfilledHeartbeat, backfilledSample              bool
		available, total                                   int64
		heartbeatOffset, sampleOffset                      time.Duration
		want                                               string
	}{
		{"new sample with collector marker", version, version + agentapi.HostNetworkUplinkVersionSuffix, batchID, false, false, 0, 1, 0, 0, version},
		{"new sample without collector marker", version, version, batchID, false, false, 1, 1, 0, 0, version},
		{"backfilled heartbeat", version, version, batchID, true, false, 1, 1, 0, 0, ""},
		{"backfilled sample", version, version, batchID, false, true, 1, 1, 0, 0, ""},
		{"old running version", "v1.29.1", version, batchID, false, false, 1, 1, 0, 0, ""},
		{"sample from old executable", version, "v1.29.1", batchID, false, false, 1, 1, 0, 0, ""},
		{"sample from a different batch", version, version, "producer:9", false, false, 1, 1, 0, 0, ""},
		{"empty sample", version, version, batchID, false, false, 0, 0, 0, 0, ""},
		{"stale live facts", version, version, batchID, false, false, 1, 1, -4 * time.Minute, -4 * time.Minute, ""},
		{"future live facts", version, version, batchID, false, false, 1, 1, 2 * time.Minute, 2 * time.Minute, ""},
		{"mismatched observation instant", version, version, batchID, false, false, 1, 1, 0, -time.Second, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			batch := syncing.Batch{
				UpgradeReport: &agentupgrade.SignedHostReport{Body: agentupgrade.HostReport{Version: version}},
				Heartbeats: []syncing.HeartbeatPayload{{AgentVersion: test.heartbeatVersion, SyncBatchID: batchID,
					ObservedAt: receivedAt.Add(test.heartbeatOffset), IsBackfilled: test.backfilledHeartbeat}},
				Observations: observations.BatchWrite{HostSamples: []observations.HostSampleWrite{{
					AgentVersion: test.sampleVersion, SyncBatchID: test.sampleBatch, IsBackfilled: test.backfilledSample,
					ObservedAt:        receivedAt.Add(test.sampleOffset),
					MemAvailableBytes: test.available, MemTotalBytes: test.total,
				}}},
			}
			if got := recordedUpgradeSampleVersion(batch, receivedAt); got != test.want {
				t.Fatalf("upgrade sample version %q, want %q", got, test.want)
			}
		})
	}
}
