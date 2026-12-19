//go:build linux

package composerecovery

import (
	"os"
	"path/filepath"
	"testing"

	"houfeng/internal/center/sourceretirement"
)

func TestSourceRestoreEvidenceRecordExactReplay(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("protected recovery journal requires root")
	}
	p := sourceRestorePrepared{Version: 1, RecoveryID: "recovery_1", Target: filepath.Join(t.TempDir(), "target"), TargetImage: "sha256:first", Manifest: [32]byte{1}}
	if err := os.Mkdir(p.directory(), 0700); err != nil {
		t.Fatal(err)
	}
	begin := []byte(`{"capture_id":"capture-1","generation":2,"endpoint_digest":"endpoint","target_application":{"database_oid":42}}`)
	// A transaction committed before its checkpoint has no authorization to
	// progress; an exact retry can publish the result and then continue.
	if sourceRestoreCheckEvidenceRecord(p, begin) == nil {
		t.Fatal("missing checkpoint accepted")
	}
	record := sourceRestoreEvidenceRecordFor(p, begin, "incomplete")
	if err := sourceRestoreRecordOnce(p.directory(), sourceRestoreEvidenceRecordName, record); err != nil {
		t.Fatal(err)
	}
	if err := sourceRestoreRecordOnce(p.directory(), sourceRestoreEvidenceRecordName, record); err != nil {
		t.Fatalf("exact checkpoint replay: %v", err)
	}
	if err := sourceRestoreCheckEvidenceRecord(p, begin); err != nil {
		t.Fatalf("incomplete checkpoint rejected: %v", err)
	}
	if outcome, err := sourceRestoreEvidenceOutcome(p, begin); err != nil || outcome != "legacy-incomplete" {
		t.Fatalf("incomplete outcome = %q, %v", outcome, err)
	}
	changed := p
	changed.RecoveryID = "other"
	if sourceRestoreCheckEvidenceRecord(changed, begin) == nil {
		t.Fatal("different recovery accepted")
	}
	changed = p
	changed.TargetImage = "sha256:other"
	if sourceRestoreCheckEvidenceRecord(changed, begin) == nil {
		t.Fatal("different image accepted")
	}
	changed = p
	changed.Manifest[0]++
	if sourceRestoreCheckEvidenceRecord(changed, begin) == nil {
		t.Fatal("different manifest accepted")
	}
	if sourceRestoreCheckEvidenceRecord(p, []byte(`{"capture_id":"capture-1","generation":2,"endpoint_digest":"other","target_application":{"database_oid":42}}`)) == nil {
		t.Fatal("different recovery endpoint accepted")
	}
	if sourceRestoreCheckEvidenceRecord(p, []byte(`{"capture_id":"other","generation":2,"endpoint_digest":"endpoint","target_application":{"database_oid":42}}`)) == nil {
		t.Fatal("different capture accepted")
	}
	if sourceRestoreCheckEvidenceRecord(p, []byte(`{"capture_id":"capture-1","generation":3,"endpoint_digest":"endpoint","target_application":{"database_oid":42}}`)) == nil {
		t.Fatal("different generation accepted")
	}
	if sourceRestoreCheckEvidenceRecord(p, []byte(`{"capture_id":"capture-1","generation":2,"endpoint_digest":"endpoint","target_application":{"database_oid":43}}`)) == nil {
		t.Fatal("different APP database accepted")
	}
	if err := sourceRestoreRecordOnce(p.directory(), sourceRestoreEvidenceRecordName, sourceRestoreEvidenceRecordFor(p, begin, "complete")); err == nil {
		t.Fatal("conflicting outcome replaced checkpoint")
	}
}

func TestSourceRestoreEvidenceRecordBindsBeginAndReportsComplete(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("protected recovery journal requires root")
	}
	p := sourceRestorePrepared{Version: 1, RecoveryID: "recovery_1", Target: filepath.Join(t.TempDir(), "target"), TargetImage: "sha256:first", Manifest: [32]byte{1}}
	p.Application.DatabaseOID = 42
	p.Summary.Source.Witness.DatabaseOID = 43
	capture := sourceretirement.RecoveryCapture{CaptureID: "capture-1", Generation: 2, DeploymentID: "deployment", ManifestDigest: [32]byte{2}, CiphertextDigest: [32]byte{3}}
	endpoint := [32]byte{4}
	begin, err := sourceRestoreBeginJSON(p, capture, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p.directory(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := sourceRestoreRecordOnce(p.directory(), sourceRestoreEvidenceRecordName, sourceRestoreEvidenceRecordFor(p, begin, "complete")); err != nil {
		t.Fatal(err)
	}
	if outcome, err := sourceRestoreEvidenceOutcome(p, begin); err != nil || outcome != "verified" {
		t.Fatalf("complete outcome = %q, %v", outcome, err)
	}
	for _, tc := range []struct {
		name   string
		change func(*sourceRestorePrepared, *sourceretirement.RecoveryCapture, *[32]byte)
	}{
		{"archive manifest", func(_ *sourceRestorePrepared, c *sourceretirement.RecoveryCapture, _ *[32]byte) {
			c.ManifestDigest[0]++
		}},
		{"archive ciphertext", func(_ *sourceRestorePrepared, c *sourceretirement.RecoveryCapture, _ *[32]byte) {
			c.CiphertextDigest[0]++
		}},
		{"physical APP", func(p *sourceRestorePrepared, _ *sourceretirement.RecoveryCapture, _ *[32]byte) {
			p.Application.DatabaseOID++
		}},
		{"physical W2", func(p *sourceRestorePrepared, _ *sourceretirement.RecoveryCapture, _ *[32]byte) {
			p.Summary.Source.Witness.DatabaseOID++
		}},
		{"endpoint", func(_ *sourceRestorePrepared, _ *sourceretirement.RecoveryCapture, e *[32]byte) { e[0]++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed, changedCapture, changedEndpoint := p, capture, endpoint
			tc.change(&changed, &changedCapture, &changedEndpoint)
			changedBegin, err := sourceRestoreBeginJSON(changed, changedCapture, changedEndpoint)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sourceRestoreEvidenceOutcome(changed, changedBegin); err == nil {
				t.Fatal("conflicting checkpoint accepted")
			}
		})
	}
}
