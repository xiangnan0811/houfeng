//go:build linux

package upgradehost

import (
	"encoding/json"
	"fmt"
	"testing"

	au "houfeng/internal/contracts/agentupgrade"
)

func TestInterruptedAttemptsRemainUnambiguousAfterRestart(t *testing.T) {
	cases := []struct{ phase, actual, want string }{
		{"backup", "old", "not_started"},
		{"backup", "new", "blocked"},
		{"switching", "old", "source_restart"},
		{"switching", "new", "verify"},
		{"source_restart", "old", "source_restart"},
		{"source_restart", "new", "blocked"},
		{"switched", "new", "verify"},
		{"switched", "old", "blocked"},
		{"rollback", "new", "rollback"},
		{"rollback", "old", "rollback"},
		{"rollback", "unknown", "blocked"},
		{"unrecognized", "new", "blocked"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s-%s", tc.phase, tc.actual), func(t *testing.T) {
			before := diskState{FormatVersion: 1, Installed: installed{Version: "v1.0.0", SHA256: "old"}, Consumed: map[string]bool{"upa_0123456789abcdef": true}, Pending: &pending{Attempt: "upa_0123456789abcdef", Before: installed{Version: "v1.0.0", SHA256: "old"}, After: installed{Version: "v1.0.1", SHA256: "new"}, Phase: tc.phase}}
			data, err := json.Marshal(before)
			if err != nil {
				t.Fatal(err)
			}
			var after diskState
			if err = json.Unmarshal(data, &after); err != nil {
				t.Fatal(err)
			}
			if !after.Consumed[after.Pending.Attempt] {
				t.Fatal("restart lost consumed attempt")
			}
			if got := recoveryAction(*after.Pending, tc.actual); got != tc.want {
				t.Fatalf("recovery action = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestReplayJournalCapacityFitsStateLimit(t *testing.T) {
	s := diskState{FormatVersion: 1, Installed: installed{Version: "v1.0.0", SHA256: "old"}, Consumed: make(map[string]bool, maxConsumedAttempts)}
	for i := range maxConsumedAttempts {
		s.Consumed[fmt.Sprintf("upa_%016x", i)] = true
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	// Leave room for the bounded pending offer and last report.
	if len(data) > 2<<20-au.MaxHostMessage*2 {
		t.Fatalf("journal exceeds state limit: %d bytes", len(data))
	}
}
