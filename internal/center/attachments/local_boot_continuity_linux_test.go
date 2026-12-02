//go:build linux

package attachments

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type continuityTestRepository struct {
	*localBlobTestRepository
	enrolled bool
	err      error
}

func (repository *continuityTestRepository) ComposeSourceEnrolled(context.Context) (bool, error) {
	return repository.enrolled, repository.err
}

func TestLocalBootContinuityMatching(t *testing.T) {
	ctx := context.Background()
	fixture := newTestLocalBlobStore(t, "", localBlobHooks{})
	if err := fixture.Close(); err != nil {
		t.Fatal(err)
	}
	repository := &continuityTestRepository{localBlobTestRepository: fixture.repository}
	physical := repository.namespace
	oldBoot := "11111111-1111-4111-8111-111111111111"
	if oldBoot == physical.BootID {
		oldBoot = "22222222-2222-4222-8222-222222222222"
	}
	repository.namespace.BootID = oldBoot
	proof := LocalBootContinuity{PreviousBootID: oldBoot, CurrentBootID: physical.BootID, MarkerSHA256: physical.MarkerDigest}
	readProof := func() (LocalBootContinuity, error) { return proof, nil }
	request := LocalProvisionRequest{Root: physical.RootPath, NamespaceID: physical.NamespaceID, IncarnationID: physical.IncarnationID, RequestID: physical.RequestID, OwnerUID: physical.OwnerUID, OwnerGID: physical.OwnerGID}
	if err := PreflightLocalNamespace(ctx, request, &repository.namespace); err == nil {
		t.Fatal("strict preflight accepted a different boot")
	}
	if err := PreflightLocalNamespaceWithBootContinuity(ctx, request, &repository.namespace, proof); err != nil {
		t.Fatalf("valid preflight rejected: %v", err)
	}
	if err := PreflightLocalNamespaceWithBootContinuity(ctx, request, nil, proof); err == nil {
		t.Fatal("proof accepted without an existing namespace")
	}
	stale := proof
	stale.MarkerSHA256 = strings.Repeat("0", 64)
	if err := PreflightLocalNamespaceWithBootContinuity(ctx, request, &repository.namespace, stale); err == nil {
		t.Fatal("preflight accepted a stale marker digest")
	}
	open := func(p LocalBootContinuity, reader func() (LocalBootContinuity, error)) (*LocalBlobStore, error) {
		return newLocalBlobStoreWithContinuity(ctx, physical.RootPath, repository, localBlobHooks{}, p, reader)
	}
	store, err := open(proof, readProof)
	if err != nil {
		t.Fatalf("valid continuity rejected: %v", err)
	}
	defer store.Close()
	if err := store.validateIdentity(ctx); err != nil {
		t.Fatalf("valid identity rejected: %v", err)
	}
	cases := []struct {
		name   string
		change func()
	}{
		{"wrong old boot", func() { repository.namespace.BootID = physical.BootID }},
		{"wrong new boot", func() { proof.CurrentBootID = oldBoot }},
		{"wrong marker digest", func() { proof.MarkerSHA256 = strings.Repeat("0", 64) }},
		{"wrong device", func() { repository.namespace.Device++ }},
		{"wrong inode", func() { repository.namespace.RootInode++ }},
		{"source recovery", func() { source := "source"; repository.namespace.SourceRecoveryID = &source }},
		{"closed", func() { repository.namespace.AdmissionState = "closed" }},
		{"enrolled source", func() { repository.enrolled = true }},
		{"enrollment unavailable", func() { repository.err = errors.New("unavailable") }},
	}
	original := repository.namespace
	originalProof := proof
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repository.namespace, proof = original, originalProof
			repository.enrolled, repository.err = false, nil
			tc.change()
			if opened, err := open(proof, readProof); err == nil {
				opened.Close()
				t.Fatal("mismatched continuity accepted")
			}
		})
	}
	repository.namespace, proof = original, originalProof
	repository.enrolled, repository.err = false, nil
	if proof.MarkerSHA256[0] == 'a' {
		proof.MarkerSHA256 = "b" + proof.MarkerSHA256[1:]
	} else {
		proof.MarkerSHA256 = "a" + proof.MarkerSHA256[1:]
	}
	if err := store.validateIdentity(ctx); err == nil {
		t.Fatal("changed proof accepted after opening")
	}
	proof = LocalBootContinuity{}
	if err := store.validateIdentity(ctx); err == nil {
		t.Fatal("proof removal after opening accepted")
	}
	proof = originalProof
	if err := store.validateIdentity(ctx); err != nil {
		t.Fatalf("restored proof rejected: %v", err)
	}
	repository.enrolled = true
	if err := store.validateIdentity(ctx); err == nil {
		t.Fatal("source enrollment after opening accepted")
	}
	repository.enrolled = false
	repository.namespace = physical
	if _, err := open(originalProof, func() (LocalBootContinuity, error) { return originalProof, nil }); err == nil {
		t.Fatal("selected stale proof accepted despite strict identity match")
	}
	if err := PreflightLocalNamespaceWithBootContinuity(ctx, request, &repository.namespace, originalProof); err == nil {
		t.Fatal("preflight accepted a stale proof when strict identity matched")
	}
	plain, err := newLocalBlobStoreWithContinuity(ctx, physical.RootPath, repository, localBlobHooks{}, LocalBootContinuity{}, nil)
	if err != nil {
		t.Fatalf("un-pinned ordinary namespace rejected: %v", err)
	}
	plain.Close()
}

func TestReadLocalBootContinuity(t *testing.T) {
	if os.Geteuid() != 0 || os.Getegid() != 0 {
		t.Skip("root ownership is required to create a valid proof")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "proof.json")
	proof := LocalBootContinuity{PreviousBootID: "11111111-1111-4111-8111-111111111111", CurrentBootID: "22222222-2222-4222-8222-222222222222", MarkerSHA256: strings.Repeat("a", 64)}
	data, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if got, err := readLocalBootContinuity(path); err != nil || got != (LocalBootContinuity{}) {
		t.Fatalf("absent proof: %v, %v", got, err)
	}

	write := func(body []byte, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, body, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	write(data, 0o444)
	if got, err := readLocalBootContinuity(path); err != nil || got != proof {
		t.Fatalf("valid proof: %v, %v", got, err)
	}
	for _, tc := range []struct {
		name string
		body []byte
		mode os.FileMode
	}{
		{"missing newline", data[:len(data)-1], 0o444},
		{"extra whitespace", append(append([]byte{}, data...), ' '), 0o444},
		{"unknown field", []byte(`{"previous_boot_id":"11111111-1111-4111-8111-111111111111","current_boot_id":"22222222-2222-4222-8222-222222222222","marker_sha256":"` + strings.Repeat("a", 64) + `","extra":1}` + "\n"), 0o444},
		{"uppercase digest", []byte(strings.Replace(string(data), strings.Repeat("a", 64), strings.Repeat("A", 64), 1)), 0o444},
		{"writable", data, 0o644},
		{"oversize", []byte(strings.Repeat("x", 257)), 0o444},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			write(tc.body, tc.mode)
			if _, err := readLocalBootContinuity(path); err == nil {
				t.Fatal("malformed proof accepted")
			}
		})
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write(data, 0o444)
	link := filepath.Join(dir, "hardlink")
	if err := os.Link(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readLocalBootContinuity(path); err == nil {
		t.Fatal("hardlinked proof accepted")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", path); err != nil {
		t.Fatal(err)
	}
	if _, err := readLocalBootContinuity(path); err == nil {
		t.Fatal("symlink proof accepted")
	}
}

func TestLocalBootContinuityValid(t *testing.T) {
	proof := LocalBootContinuity{PreviousBootID: "11111111-1111-4111-8111-111111111111", CurrentBootID: "22222222-2222-4222-8222-222222222222", MarkerSHA256: strings.Repeat("a", 64)}
	if !proof.Valid() {
		t.Fatal("valid proof rejected")
	}
	for _, invalid := range []LocalBootContinuity{
		{},
		{PreviousBootID: proof.PreviousBootID, CurrentBootID: proof.PreviousBootID, MarkerSHA256: proof.MarkerSHA256},
		{PreviousBootID: "not-a-uuid", CurrentBootID: proof.CurrentBootID, MarkerSHA256: proof.MarkerSHA256},
		{PreviousBootID: proof.PreviousBootID, CurrentBootID: proof.CurrentBootID, MarkerSHA256: strings.Repeat("A", 64)},
		{PreviousBootID: proof.PreviousBootID, CurrentBootID: proof.CurrentBootID, MarkerSHA256: strings.Repeat("a", 63)},
	} {
		if invalid.Valid() {
			t.Fatalf("invalid proof accepted: %+v", invalid)
		}
	}
}
