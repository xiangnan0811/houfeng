//go:build linux

package composerecovery

import "testing"

func TestDisasterRecoverySelection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options Options
		want    string
		valid   bool
	}{
		{"ordinary", Options{}, "", true},
		{"empty disaster", Options{DisasterRecovery: true}, "[]", true},
		{"canonical order", Options{DisasterRecovery: true, ExcludedSessions: []string{"mas_b", "mas_a"}}, `["mas_a","mas_b"]`, true},
		{"requires mode", Options{ExcludedSessions: []string{"mas_a"}}, "", false},
		{"duplicate", Options{DisasterRecovery: true, ExcludedSessions: []string{"mas_a", "mas_a"}}, "", false},
		{"malformed", Options{DisasterRecovery: true, ExcludedSessions: []string{"../mas_a"}}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := restoreDRSelection(tc.options)
			if (err == nil) != tc.valid || (tc.valid && got != tc.want) {
				t.Fatalf("selection=%q error=%v", got, err)
			}
		})
	}
}
