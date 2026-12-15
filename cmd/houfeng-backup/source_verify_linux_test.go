//go:build linux

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"houfeng/internal/center/recordbackup"
)

func TestVerifyIdentifiesSourceAndPreservesOrdinaryReport(t *testing.T) {
	base := t.TempDir()
	stage := filepath.Join(base, "stage")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(stage, "deployment"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"database.dump", "roles.sql", "sequences.json"} {
		if err := os.WriteFile(filepath.Join(stage, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(base, "identity")
	if err := os.WriteFile(key, []byte(id.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	identity := recordbackup.ComposeBundleIdentity{Build: "sha256:" + strings.Repeat("a", 64), DatabaseImage: "sha256:" + strings.Repeat("b", 64), Platform: "linux/amd64", DeploymentID: "dp-" + strings.Repeat("c", 64)}
	source := recordbackup.ComposeSourceBundleMetadata{CaptureID: "12345678-1234-1234-1234-123456789abc", Purpose: "final_transfer", PredecessorGeneration: 12, Application: recordbackup.ComposeSourceDomain{ID: "rd-" + strings.Repeat("d", 64), SystemIdentifier: "123", DatabaseOID: 1, DatabaseName: "app", Epoch: 1}, Witness: recordbackup.ComposeSourceDomain{ID: "rd-" + strings.Repeat("e", 64), SystemIdentifier: "456", DatabaseOID: 2, DatabaseName: "witness", Epoch: 1}, StoppedWriterProofSHA256: strings.Repeat("f", 64), RecoveryInventorySHA256: strings.Repeat("0", 64)}
	ordinary, archive := filepath.Join(base, "ordinary"), filepath.Join(base, "source")
	if _, err := recordbackup.SealComposeBundle(context.Background(), stage, ordinary, id.Recipient().String(), identity); err != nil {
		t.Fatal(err)
	}
	sealed, err := recordbackup.SealComposeSourceBundle(context.Background(), stage, archive, id.Recipient().String(), identity, source)
	if err != nil {
		t.Fatal(err)
	}
	verify := func(path string) (map[string]json.RawMessage, string) {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdout
		os.Stdout = w
		err = run(context.Background(), []string{"verify", "--archive", path, "--identity-file", key})
		os.Stdout = old
		w.Close()
		body, readErr := io.ReadAll(r)
		r.Close()
		if err != nil || readErr != nil {
			t.Fatalf("verify: %v %v", err, readErr)
		}
		var report map[string]json.RawMessage
		if err := json.Unmarshal(body, &report); err != nil {
			t.Fatal(err)
		}
		return report, string(body)
	}
	ordinaryReport, _ := verify(ordinary)
	if len(ordinaryReport) != 5 || ordinaryReport["stage"] == nil || ordinaryReport["identity"] == nil || ordinaryReport["files"] == nil || ordinaryReport["bytes"] == nil || ordinaryReport["agent_state"] == nil {
		t.Fatalf("ordinary report changed: %s", ordinaryReport)
	}
	report, body := verify(archive)
	var got sourceVerificationReport
	if err := json.Unmarshal(report["source"], &got); err != nil {
		t.Fatal(err)
	}
	if got.CaptureID != source.CaptureID || got.Purpose != source.Purpose || got.PredecessorGeneration != source.PredecessorGeneration || got.ManifestSHA256 != sealed.Bundle.ManifestSHA256 || got.CiphertextSHA256 != sealed.CiphertextSHA256 {
		t.Fatalf("source report: %+v", got)
	}
	if strings.Contains(body, source.Application.ID) || strings.Contains(body, source.Witness.ID) || strings.Contains(body, "system_identifier") || strings.Contains(body, source.StoppedWriterProofSHA256) || strings.Contains(body, source.RecoveryInventorySHA256) {
		t.Fatalf("source report exposed private facts: %s", body)
	}
}
