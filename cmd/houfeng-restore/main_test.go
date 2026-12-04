package main

import (
	"errors"
	"testing"

	"houfeng/internal/center/recordrestore"
)

func TestRestoreCLIRefusesUnsupportedProfileBeforeHostAccess(t *testing.T) {
	for _, command := range []string{"plan", "apply", "verify"} {
		t.Run(command, func(t *testing.T) {
			if err := run(t.Context(), []string{command, "--profile", "s3"}); !errors.Is(err, recordrestore.ErrRestoreUnavailable) {
				t.Fatalf("unsupported profile error = %v", err)
			}
		})
	}
}
