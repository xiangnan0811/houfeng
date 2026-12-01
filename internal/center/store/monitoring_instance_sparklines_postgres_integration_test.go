package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"houfeng/internal/contracts/agentapi"
)

func TestPostgresIntegrationMonitoringSparklinesNetworkScopes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := openTemporaryRuntimeFactsPostgresDatabase(t, ctx)
	valid, invalid := true, false
	legacy := "v1.27.4"
	uplink := "dev" + agentapi.HostNetworkUplinkVersionSuffix
	samples := []struct {
		bucket  int
		version string
		valid   *bool
		in, out int64
	}{
		{0, legacy, &valid, 20, 40},
		{0, legacy, &valid, 60, 80},
		{1, uplink, &valid, 100, 200},
		{1, uplink, &valid, 300, 400},
		{2, uplink, &valid, 250, 350},
		{3, legacy, &valid, 1000, 2000},
		{3, uplink, &valid, 10, 20},
		{4, uplink, &valid, 7, 9},
		{4, legacy, &invalid, 9999, 9999},
		{5, legacy, nil, 1000, 1000},
		{5, uplink, &invalid, 1000, 1000},
		{6, legacy, &valid, 0, 0},
		{6, uplink, &invalid, 9999, 9999},
	}
	wantIn := []*float64{new(float64(40)), nil, new(float64(250)), nil, new(float64(7)), nil, new(float64(0)), nil}
	wantOut := []*float64{new(float64(60)), nil, new(float64(350)), nil, new(float64(9)), nil, new(float64(0)), nil}
	for _, duration := range []time.Duration{8 * time.Hour, 80 * time.Hour} {
		t.Run(duration.String(), func(t *testing.T) {
			start := time.Now().UTC().Add(-duration)
			id := fmt.Sprintf("mi_sparkline_network_%d", int(duration.Hours()))
			insertRuntimeFactsMonitoringInstance(t, ctx, db, id, "fp-network", start.Add(-time.Hour))
			for index, sample := range samples {
				observedAt := start.Add(duration*time.Duration(2*sample.bucket+1)/16 + time.Duration(index)*time.Second)
				batchID := fmt.Sprintf("sparkline-network-%d", index)
				insertRuntimeFactsHostSample(t, ctx, db, id, observedAt, observedAt.Add(time.Second), "fp-network", 20, sample.in, false, batchID)
				if _, err := db.Exec(ctx, `update host_samples set agent_version = $1, network_rates_valid = $2,
					net_out_bytes_per_sec = $3 where monitoring_instance_id = $4 and sync_batch_id = $5`,
					sample.version, sample.valid, sample.out, id, batchID); err != nil {
					t.Fatalf("set network sample %s: %v", batchID, err)
				}
			}
			repo := NewPostgresMonitoringInstanceSparklinesRepository(db)
			for _, metrics := range [][]string{{"net_in_bytes_per_sec", "net_out_bytes_per_sec", "mem_used_pct"}, {"mem_used_pct"}} {
				result, err := repo.GetMonitoringInstanceSparklines(ctx, metrics, start, 8)
				if err != nil {
					t.Fatal(err)
				}
				memory := result[id]["mem_used_pct"]
				if len(memory) != 8 || memory[3] == nil || *memory[3] != 0 {
					t.Fatalf("memory buckets = %v, want 8 buckets retaining mixed-scope samples", memory)
				}
				if len(metrics) == 1 {
					continue
				}
				for metric, want := range map[string][]*float64{"net_in_bytes_per_sec": wantIn, "net_out_bytes_per_sec": wantOut} {
					got := result[id][metric]
					if len(got) != len(want) {
						t.Fatalf("%s bucket count = %d, want %d", metric, len(got), len(want))
					}
					for index := range want {
						if (got[index] == nil) != (want[index] == nil) || got[index] != nil && *got[index] != *want[index] {
							t.Errorf("%s bucket %d = %v, want %v", metric, index, got[index], want[index])
						}
					}
				}
			}
		})
	}
}
