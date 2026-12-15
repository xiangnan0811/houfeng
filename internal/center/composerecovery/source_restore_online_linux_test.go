//go:build linux

package composerecovery

import (
	"errors"
	"testing"
)

func TestSourceRestoreStaleBootDrainDecision(t *testing.T) {
	const rid = "11111111-1111-4111-8111-111111111111"
	const otherRID = "22222222-2222-4222-8222-222222222222"
	const boot = "33333333-3333-4333-8333-333333333333"
	const oldBoot = "44444444-4444-4444-8444-444444444444"
	const zeroBoot = "00000000-0000-0000-0000-000000000000"
	current, previous, zero := boot, oldBoot, zeroBoot
	open := sourceRestoreOpenState{RID: rid, Generation: 2, Revision: 3, Opened: true}
	closed := open
	closed.Opened = false
	wrongGeneration := open
	wrongGeneration.Generation = 1
	wrongRevision := open
	wrongRevision.Revision = 0
	wrongRID := open
	wrongRID.RID = otherRID
	cases := []struct {
		name                 string
		state                sourceRestoreOpenState
		proofRID, liveBoot   string
		storedBoot           *string
		wantDrain, wantError bool
	}{
		{"open from previous boot closes and drains", open, rid, boot, &previous, true, false},
		{"open on same boot stays open", open, rid, boot, &current, false, false},
		{"closed from previous boot stays closed", closed, rid, boot, &previous, false, false},
		{"first closed launch has no boot proof", closed, rid, boot, nil, false, false},
		{"open without boot proof is rejected", open, rid, boot, nil, false, true},
		{"different proof RID is rejected", open, otherRID, boot, &previous, false, true},
		{"different active RID is rejected", wrongRID, rid, boot, &previous, false, true},
		{"different generation is rejected", wrongGeneration, rid, boot, &previous, false, true},
		{"missing revision is rejected", wrongRevision, rid, boot, &previous, false, true},
		{"zero stored boot is rejected", open, rid, boot, &zero, false, true},
		{"zero live boot is rejected", open, rid, zeroBoot, &previous, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := sourceRestoreStaleBootNeedsDrain(tc.state, rid, tc.proofRID, tc.liveBoot, tc.storedBoot)
			if got != tc.wantDrain || (err != nil) != tc.wantError || (err != nil && !errors.Is(err, errSourceRestoreOnline)) {
				t.Fatalf("drain=%v error=%v; want drain=%v error=%v", got, err, tc.wantDrain, tc.wantError)
			}
		})
	}
}

func TestSourceRestoreNamespaceWorkerCapabilityReadback(t *testing.T) {
	rebind := []string{"CHOWN", "DAC_OVERRIDE", "FOWNER"}
	observer := []string{"DAC_OVERRIDE"}
	for _, tc := range []struct {
		name               string
		observed, expected []string
		valid              bool
	}{
		{"rebind bare", []string{"CHOWN", "DAC_OVERRIDE", "FOWNER"}, rebind, true},
		{"rebind prefixed", []string{"CAP_CHOWN", "CAP_DAC_OVERRIDE", "CAP_FOWNER"}, rebind, true},
		{"rebind mixed", []string{"CHOWN", "CAP_DAC_OVERRIDE", "FOWNER"}, rebind, true},
		{"observer bare", []string{"DAC_OVERRIDE"}, observer, true},
		{"observer prefixed", []string{"CAP_DAC_OVERRIDE"}, observer, true},
		{"observer missing", nil, observer, false},
		{"observer extra", []string{"CAP_DAC_OVERRIDE", "CAP_CHOWN"}, observer, false},
		{"rebind missing", []string{"CAP_CHOWN", "CAP_FOWNER"}, rebind, false},
		{"rebind extra", []string{"CAP_CHOWN", "CAP_DAC_OVERRIDE", "CAP_FOWNER", "CAP_SYS_ADMIN"}, rebind, false},
		{"rebind duplicate", []string{"CAP_CHOWN", "CAP_DAC_OVERRIDE", "CAP_DAC_OVERRIDE"}, rebind, false},
		{"rebind reordered", []string{"CAP_FOWNER", "CAP_DAC_OVERRIDE", "CAP_CHOWN"}, rebind, false},
		{"rebind unknown", []string{"CAP_CHOWN", "CAP_DAC_OVERRIDE", "CAP_SYS_ADMIN"}, rebind, false},
		{"observer lowercase", []string{"cap_dac_override"}, observer, false},
		{"observer double prefix", []string{"CAP_CAP_DAC_OVERRIDE"}, observer, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceRestoreCapabilitiesMatch(tc.observed, tc.expected...); got != tc.valid {
				t.Fatalf("capabilities %v against %v = %t, want %t", tc.observed, tc.expected, got, tc.valid)
			}
		})
	}
}
