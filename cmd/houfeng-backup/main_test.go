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

func TestMissingAgentStateFlagOnlyForCapture(t *testing.T) {
	for _, command := range []string{"plan", "create"} {
		if err := run(t.Context(), []string{command, "--allow-missing-agent-state", "--profile", "s3"}); !errors.Is(err, recordbackup.ErrBackupUnavailable) {
			t.Fatalf("%s did not accept opt-in: %v", command, err)
		}
	}
	if err := run(t.Context(), []string{"verify", "--allow-missing-agent-state", "--profile", "s3"}); err == nil || errors.Is(err, recordbackup.ErrBackupUnavailable) {
		t.Fatalf("verify accepted capture opt-in: %v", err)
	}
}
