package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRecordTrashPolicyReportsSchedulerReadiness(t *testing.T) {
	for _, tc := range []struct {
		gate, stored, want string
		dates              bool
	}{
		{"disabled", "active", "disabled", false},
		{"blocked", "active", "blocked", false},
		{"active", "active", "active", true},
		{"active", "disabled", "disabled", false},
	} {
		expiry := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		input := RecordTrashStatus{Status: tc.stored, NextExpiryAt: &expiry, Record: &RecordTrashRecordStatus{ExpectedExpiryAt: &expiry}}
		result := recordTrashStatusWithReadiness(input, tc.gate)
		if result.Status != tc.want || (result.NextExpiryAt != nil) != tc.dates || (result.Record.ExpectedExpiryAt != nil) != tc.dates {
			t.Fatalf("gate=%q stored=%q result=%+v record=%+v", tc.gate, tc.stored, result, result.Record)
		}
	}
}

func TestRecordTrashPolicyUnavailableWithoutPool(t *testing.T) {
	policy := NewPostgresRecordTrashPolicy(nil)
	status, err := policy.Read(context.Background(), "")
	if err != nil || status.Status != "unavailable" || status.RetentionDays != 30 || status.CapacityBytes != 1_000_000_000 || status.ManagedBytes != nil || status.NextExpiryAt != nil {
		t.Fatalf("unavailable read: %+v, %v", status, err)
	}
	_, err = policy.Update(context.Background(), "user", 1, 30, 1_000_000_000)
	if !errors.Is(err, ErrRecordTrashUnavailable) {
		t.Fatalf("update error %v, want unavailable", err)
	}
}
