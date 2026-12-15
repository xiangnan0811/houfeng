package main

import (
	"strings"
	"testing"
)

func TestSourceBackupNamespaceRejectsUnsupportedScope(t *testing.T) {
	for _, args := range [][]string{
		{"deploy-verify-source-backup-local-namespace"},
		{"deploy-verify-source-backup-local-namespace", "--scope", "ordinary"},
		{"deploy-verify-source-backup-local-namespace", "--scope", "compose", "extra"},
	} {
		if err := run(args); err == nil || !strings.Contains(err.Error(), "only deploy-verify-source-backup-local-namespace --scope compose is supported") {
			t.Fatalf("unexpected response for %q: %v", args, err)
		}
	}
}

func TestRestoredSourceBackupNamespaceRejectsUnsupportedScope(t *testing.T) {
	for _, args := range [][]string{
		{"deploy-verify-restored-source-backup-local-namespace"},
		{"deploy-verify-restored-source-backup-local-namespace", "--scope", "ordinary"},
		{"deploy-verify-restored-source-backup-local-namespace", "--scope", "compose", "extra"},
	} {
		if err := run(args); err == nil || !strings.Contains(err.Error(), "only deploy-verify-restored-source-backup-local-namespace --scope compose is supported") {
			t.Fatalf("unexpected response for %q: %v", args, err)
		}
	}
}
