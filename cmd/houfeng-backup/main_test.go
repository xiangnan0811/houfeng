package main

import (
	"errors"
	"testing"

	"houfeng/internal/center/recordbackup"
)

func TestBackupCLIRefusesUnsupportedProfileBeforeHostAccess(t *testing.T) {
	for _, command := range []string{"plan", "create", "verify"} {
		t.Run(command, func(t *testing.T) {
			if err := run(t.Context(), []string{command, "--profile", "s3"}); !errors.Is(err, recordbackup.ErrBackupUnavailable) {
				t.Fatalf("unsupported profile error = %v", err)
			}
		})
	}
}
