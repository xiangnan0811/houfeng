package recordreadiness

import (
	"context"
	"errors"
	"testing"
)

func ordinaryEvaluatorFixture(t *testing.T) *OrdinaryEvaluator {
	t.Helper()
	input := completeRegistryInput(t)
	input.RecoveryAdapters = []RecoveryAdapter{
		NewPresentRecovery(CapabilityRecoveryRecordAttachments, CapabilityContractVersionV1),
		NewPresentRecovery(CapabilityRecoveryRecordSearch, CapabilityContractVersionV1),
		NewPresentRecovery(CapabilityRecoveryRecordActivityProjection, CapabilityContractVersionV1),
	}
	input.Backup, input.Restore = nil, nil
	base, err := NewRegistry(input)
	if err != nil {
		t.Fatal(err)
	}
	return &OrdinaryEvaluator{
		base:          base,
		qualification: func(context.Context) ([32]byte, error) { return [32]byte{1}, nil },
		authority:     func(context.Context) ([32]byte, bool, bool) { return [32]byte{2}, true, true },
		search:        func(context.Context) error { return nil },
		activity:      func(context.Context) error { return nil },
	}
}

func ordinaryRow(t *testing.T, matrix StatusMatrix, kind CapabilityKind) CapabilityStatus {
	t.Helper()
	for _, row := range matrix.Rows() {
		if row.Kind() == kind {
			return row
		}
	}
	t.Fatalf("missing matrix row %s", kind)
	return CapabilityStatus{}
}

func TestOrdinaryEvaluatorSharedObservationAndIndependentAuthority(t *testing.T) {
	evaluator := ordinaryEvaluatorFixture(t)
	qualified, observed, search, activity := 0, 0, 0, 0
	evaluator.qualification = func(context.Context) ([32]byte, error) { qualified++; return [32]byte{1}, nil }
	evaluator.authority = func(context.Context) ([32]byte, bool, bool) { observed++; return [32]byte{2}, true, false }
	evaluator.search = func(context.Context) error { search++; return nil }
	evaluator.activity = func(context.Context) error { activity++; return nil }
	matrix, err := evaluator.Evaluate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if qualified != 1 || observed != 1 || search != 1 || activity != 1 {
		t.Fatalf("probes: qualification=%d authority=%d search=%d activity=%d", qualified, observed, search, activity)
	}
	if matrix.PermanentDelete() != PermanentDeleteDisabled || ordinaryRow(t, matrix, CapabilityAuthorityMembership).Reason() != CapabilityReasonPresent || ordinaryRow(t, matrix, CapabilityAuthorityWitness).Reason() != CapabilityReasonClosed {
		t.Fatalf("authority failure did not close matrix independently: %+v", matrix.Rows())
	}
	for _, row := range matrix.Rows() {
		if row.Family() == "recovery" || row.Family() == "backup" || row.Family() == "restore" {
			if row.Reason() != CapabilityReasonUnhealthy {
				t.Fatalf("%s reason = %s, want unhealthy", row.Kind(), row.Reason())
			}
		}
	}
}

func TestOrdinaryEvaluatorMissingAndUnhealthyAreDistinct(t *testing.T) {
	evaluator := ordinaryEvaluatorFixture(t)
	delete(evaluator.base.deletion, CapabilityDeletionRecordCore)
	delete(evaluator.base.recovery, CapabilityRecoveryRecordSearch)
	evaluator.qualification = nil
	matrix, err := evaluator.Evaluate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []CapabilityKind{CapabilityDeletionRecordCore, CapabilityRecoveryRecordCore, CapabilityRecoveryRecordSearch, CapabilityBackupOrchestration} {
		if got := ordinaryRow(t, matrix, kind).Reason(); got != CapabilityReasonMissing {
			t.Fatalf("%s reason = %s, want missing", kind, got)
		}
	}
	if got := ordinaryRow(t, matrix, CapabilityRecoveryRecordAttachments).Reason(); got != CapabilityReasonUnhealthy {
		t.Fatalf("attachments reason = %s, want unhealthy", got)
	}
	evaluator.qualification = func(context.Context) ([32]byte, error) { return [32]byte{}, errors.New("mount changed") }
	matrix, err = evaluator.Evaluate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := ordinaryRow(t, matrix, CapabilityRecoveryRecordCore).Reason(); got != CapabilityReasonUnhealthy {
		t.Fatalf("installed invalid qualification reason = %s, want unhealthy", got)
	}
	if got := ordinaryRow(t, matrix, CapabilityRecoveryRecordSearch).Reason(); got != CapabilityReasonMissing {
		t.Fatalf("unregistered search reason = %s, want missing", got)
	}
}

func TestOrdinaryEvaluatorProbesRegisteredRecovery(t *testing.T) {
	evaluator := ordinaryEvaluatorFixture(t)
	evaluator.search = func(context.Context) error { return errors.New("search unavailable") }
	evaluator.activity = nil
	matrix, err := evaluator.Evaluate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []CapabilityKind{CapabilityRecoveryRecordSearch, CapabilityRecoveryRecordActivityProjection} {
		if got := ordinaryRow(t, matrix, kind).Reason(); got != CapabilityReasonUnhealthy {
			t.Fatalf("%s reason = %s, want unhealthy", kind, got)
		}
	}
	if matrix.PermanentDelete() != PermanentDeleteDisabled {
		t.Fatal("unhealthy recovery admitted deletion")
	}
}

func TestOrdinaryEvaluatorAdmissionRechecksIdentity(t *testing.T) {
	evaluator := ordinaryEvaluatorFixture(t)
	first, err := evaluator.RequireNewDeletion(context.Background())
	if err != nil || first == ([32]byte{}) {
		t.Fatalf("healthy admission = %x, %v", first, err)
	}
	next, err := evaluator.RequireNewDeletion(context.Background())
	if err != nil || next != first {
		t.Fatalf("stable admission = %x, %v; want %x", next, err, first)
	}
	calls := 0
	evaluator.qualification = func(context.Context) ([32]byte, error) {
		calls++
		return [32]byte{byte(calls)}, nil
	}
	if identity, err := evaluator.RequireNewDeletion(context.Background()); !errors.Is(err, ErrReadinessUnavailable) || identity != ([32]byte{}) {
		t.Fatalf("changed generation admitted: %x, %v", identity, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := evaluator.RequireNewDeletion(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled admission error = %v", err)
	}
}
