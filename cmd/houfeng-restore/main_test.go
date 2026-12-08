package main

import (
	"errors"
	"strings"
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

func TestRestoreVerifyRefusesReplacingRecordedTargetImage(t *testing.T) {
	image := "sha256:" + strings.Repeat("a", 64)
	err := run(t.Context(), []string{"verify", "--target-image-id", image})
	if err == nil || !strings.Contains(err.Error(), "flag provided but not defined: -target-image-id") {
		t.Fatalf("verify with target override = %v", err)
	}
}
