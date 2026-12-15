//go:build linux

package composerecovery

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/sourceretirement"
)

func sourceRestoreCredentialsFixture(t *testing.T) (sourceRestorePrepared, sourceRestoreCredentials) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("protected recovery journal requires root")
	}
	base := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		base = resolved
	}
	p := sourceRestorePrepared{Version: 1, RecoveryID: "recovery_1", Target: filepath.Join(base, "target"), Application: recordbackup.ComposeSourceDomain{ID: "app", SystemIdentifier: "123", DatabaseOID: 123, DatabaseName: "houfeng", Epoch: 2}}
	p.Summary.Source.CaptureID = "capture-1"
	p.Summary.Source.PredecessorGeneration = 1
	if err := os.Mkdir(p.directory(), 0700); err != nil {
		t.Fatal(err)
	}
	c, err := sourceRestoreCredentialsLoadOrCreate(p)
	if err != nil {
		t.Fatal(err)
	}
	return p, c
}

func TestSourceRestoreCredentialsPersistAndRejectConflictingBinding(t *testing.T) {
	p, first := sourceRestoreCredentialsFixture(t)
	again, err := sourceRestoreCredentialsLoadOrCreate(p)
	if err != nil || first != again {
		t.Fatalf("credential replay differed: %v", err)
	}
	if !sourceRestoreCredentialsCurrent(p, first) {
		t.Fatal("durable credentials not accepted")
	}
	changed := first
	changed.Runtime.Password = strings.Repeat("a", 64)
	if sourceRestoreCredentialsCurrent(p, changed) {
		t.Fatal("undurable replacement accepted")
	}
	p.Project = "different"
	if _, err := sourceRestoreCredentialsLoadOrCreate(p); err == nil {
		t.Fatal("different prepared binding accepted")
	}
}

func TestSourceRestoreCredentialManifestBindsExactRecovery(t *testing.T) {
	p, c := sourceRestoreCredentialsFixture(t)
	seal, namespace := [32]byte{1}, [32]byte{2}
	status := sourceretirement.RecoveryStatus{ID: p.RecoveryID, Generation: 2, Phase: "coverage_sealed", EndpointDigest: [32]byte{3}, CoverageSeal: &seal, NamespaceHandoffDigest: &namespace}
	binding := sourceretirement.RecoveryBinding{RecoveryID: p.RecoveryID, CaptureID: p.Summary.Source.CaptureID, RecoveryPrincipal: c.Recovery.Principal, Target: sourceretirement.DomainIdentity{SystemIdentifier: p.Application.SystemIdentifier, DatabaseOID: p.Application.DatabaseOID, DatabaseName: p.Application.DatabaseName, Epoch: uint64(p.Application.Epoch)}}
	evidence, err := sourceRestoreCredentialManifest(p, c, status, binding)
	if err != nil || evidence.Manifest == [32]byte{} {
		t.Fatalf("valid binding rejected: %v", err)
	}
	status.Phase = "credentials_staged"
	status.CredentialManifestDigest = &evidence.Manifest
	if replay, err := sourceRestoreCredentialManifest(p, c, status, binding); err != nil || replay != evidence {
		t.Fatalf("exact replay differed: %v", err)
	}
	changed := binding
	changed.Target.DatabaseOID++
	if _, err := sourceRestoreCredentialManifest(p, c, status, changed); err == nil {
		t.Fatal("different target accepted")
	}
	status.CredentialManifestDigest = &[32]byte{4}
	if _, err := sourceRestoreCredentialManifest(p, c, status, binding); err == nil {
		t.Fatal("different witness manifest accepted")
	}
}

func TestSourceRestoreEnvironmentPreservesUnrelatedMultilineValues(t *testing.T) {
	c := sourceRestoreCredentials{Runtime: sourceRestoreCredential{Password: "newruntime"}, Admin: sourceRestoreCredential{Password: "newadmin"}, Worker: sourceRestoreCredential{Password: "newworker"}, Migrator: sourceRestoreCredential{Password: "newmigrator"}}
	original := []byte("# protected\nOTHER='one\nHOUFENG_RUNTIME_PASSWORD=inside\nthree'\nHOUFENG_RUNTIME_PASSWORD=old\nHOUFENG_PLATFORM_ADMIN_PASSWORD=old\nHOUFENG_RECORD_DELETION_WORKER_PASSWORD=old\nHOUFENG_MIGRATOR_PASSWORD=old\n")
	updated, err := sourceRestoreProjectEnvironment(original, c)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(updated, []byte("OTHER='one\nHOUFENG_RUNTIME_PASSWORD=inside\nthree'\n")) || !bytes.Contains(updated, []byte("HOUFENG_RUNTIME_PASSWORD=newruntime\n")) {
		t.Fatalf("unrelated multiline content was changed: %s", updated)
	}
	again, err := sourceRestoreProjectEnvironment(updated, c)
	if err != nil || !bytes.Equal(updated, again) {
		t.Fatalf("environment replay differed: %v", err)
	}
	if _, err := sourceRestoreProjectEnvironment(append(original, []byte("HOUFENG_RUNTIME_PASSWORD=other\n")...), c); err == nil {
		t.Fatal("duplicate credential accepted")
	}
}

func TestSourceRestoreSCRAMVerifierUsesFreshSalt(t *testing.T) {
	password := strings.Repeat("a1", 32)
	first, err := sourceRestoreSCRAMVerifier(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := sourceRestoreSCRAMVerifier(password)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || strings.Contains(first, password) || strings.Contains(second, password) {
		t.Fatal("SCRAM verifiers disclose or reuse their password or salt")
	}
	if !sourceRestoreSCRAMMatches(first, password) || !sourceRestoreSCRAMMatches(second, password) || sourceRestoreSCRAMMatches(first, strings.Repeat("b2", 32)) {
		t.Fatal("SCRAM verifier does not authenticate the intended credential")
	}
}
