package main

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/activity"
	"houfeng/internal/center/portability"
	"houfeng/internal/center/recordreadiness"
	"houfeng/internal/center/recordsearch"
	"houfeng/internal/center/store"
)

func TestProductionRecordReadinessSearchRequiresWorkerAndGate(t *testing.T) {
	gate := store.AdmissionGateFunc(func(context.Context, pgx.Tx) error { return nil })
	worker, err := recordsearch.NewRebuildWorker(
		store.NewPostgresRecordSearchRebuildStore(nil, gate),
		recordsearch.RebuildWorkerOptions{
			OwnerID:            "rso_readiness_test",
			OwnerLeaseDuration: recordsearch.DefaultRebuildLeaseDuration,
			BatchSize:          recordsearch.DefaultRebuildBatchSize,
			PollInterval:       recordsearch.DefaultRebuildPollInterval,
		},
	)
	if err != nil {
		t.Fatalf("construct search worker: %v", err)
	}
	deletion := store.NewPostgresRecordDeletionRepository(nil, gate)
	activityDeletion, err := activity.NewDeletionAdapter(deletion)
	if err != nil {
		t.Fatalf("construct activity deletion adapter: %v", err)
	}
	portabilityDeletion, err := portability.NewDeletionAdapter(deletion)
	if err != nil {
		t.Fatalf("construct portability deletion adapter: %v", err)
	}
	var typedNilGate store.AdmissionGateFunc
	for _, tc := range []struct {
		name   string
		worker *recordsearch.RebuildWorker
		gate   store.AdmissionGate
		want   recordreadiness.CapabilityReason
	}{
		{name: "worker and gate", worker: worker, gate: gate, want: recordreadiness.CapabilityReasonPresent},
		{name: "missing worker", gate: gate, want: recordreadiness.CapabilityReasonMissing},
		{name: "missing gate", worker: worker, want: recordreadiness.CapabilityReasonMissing},
		{name: "typed nil gate", worker: worker, gate: typedNilGate, want: recordreadiness.CapabilityReasonMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry, err := newProductionRecordReadinessRegistry(
				deletion, &store.PostgresAttachmentRepository{}, nil, activityDeletion,
				portabilityDeletion, tc.worker, tc.gate, &store.WitnessedRecordSubjectTombstoneReader{}, nil, nil,
			)
			if err != nil {
				t.Fatalf("construct registry: %v", err)
			}
			matrix, err := registry.Evaluate(context.Background())
			if err != nil {
				t.Fatalf("evaluate registry: %v", err)
			}
			if matrix.PermanentDelete() != recordreadiness.PermanentDeleteDisabled {
				t.Fatalf("permanent delete = %s, want disabled", matrix.PermanentDelete())
			}
			for _, row := range matrix.Rows() {
				if row.Kind() == recordreadiness.CapabilityRecoveryRecordSearch {
					if row.Reason() != tc.want || row.Healthy() != (tc.want == recordreadiness.CapabilityReasonPresent) {
						t.Fatalf("search recovery = %s, healthy=%t; want %s", row.Reason(), row.Healthy(), tc.want)
					}
					return
				}
			}
			t.Fatal("search recovery row missing from matrix")
		})
	}
}
