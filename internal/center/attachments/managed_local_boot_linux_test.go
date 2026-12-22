//go:build linux

package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

func TestManagedLocalBootStorage(t *testing.T) {
	ctx := context.Background()
	fixture := newTestLocalBlobStore(t, "", localBlobHooks{})
	if err := fixture.Close(); err != nil {
		t.Fatal(err)
	}
	repository := &continuityTestRepository{localBlobTestRepository: fixture.repository}
	physical := repository.namespace
	admission := ManagedLocalBootAdmission{
		Version: 1, OriginalBootID: physical.BootID, CurrentBootID: physical.BootID,
		MarkerSHA256: physical.MarkerDigest, NamespaceID: physical.NamespaceID,
		IncarnationID: physical.IncarnationID, RequestID: physical.RequestID,
	}
	open := func() (*LocalBlobStore, error) {
		return newLocalBlobStoreWithAdmission(ctx, physical.RootPath, repository, localBlobHooks{}, LocalBootContinuity{}, nil, &admission)
	}
	store, err := open()
	if err != nil {
		t.Fatalf("fresh managed boot: %v", err)
	}
	repository.enrolled = true
	if opened, err := open(); err == nil {
		opened.Close()
		t.Fatal("source enrollment accepted at first-boot startup")
	}
	if err := store.validateIdentity(ctx); err == nil {
		t.Fatal("source enrollment accepted by first-boot store")
	}
	repository.enrolled = false
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// The namespace remains bound to boot A even after a receipt for B and then C.
	original := "33333333-3333-4333-8333-333333333333"
	if original == physical.BootID {
		original = "44444444-4444-4444-8444-444444444444"
	}
	repository.namespace.BootID = original
	admission.OriginalBootID = original
	admission.RequestID = physical.RequestID
	store, err = open()
	if err != nil {
		t.Fatalf("A to B to current boot rejected: %v", err)
	}
	defer store.Close()
	if err := store.validateIdentity(ctx); err != nil {
		t.Fatalf("managed identity rejected: %v", err)
	}
	baseline := repository.namespace
	for _, tc := range []struct {
		name   string
		change func()
	}{
		{"device", func() { repository.namespace.Device++ }},
		{"inode", func() { repository.namespace.RootInode++ }},
		{"source binding", func() { source := "source"; repository.namespace.SourceRecoveryID = &source }},
		{"source enrollment", func() { repository.enrolled = true }},
		{"closed namespace", func() { repository.namespace.AdmissionState = "closed" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository.namespace, repository.enrolled = baseline, false
			tc.change()
			if opened, err := open(); err == nil {
				opened.Close()
				t.Fatal("managed identity drift accepted")
			}
			if err := store.validateIdentity(ctx); err == nil {
				t.Fatal("running store accepted managed identity drift")
			}
		})
	}
	repository.namespace, repository.enrolled = baseline, false
	for _, tc := range []struct {
		name   string
		change func(*ManagedLocalBootAdmission)
	}{
		{"invalid receipt", func(a *ManagedLocalBootAdmission) { a.Version = 0 }},
		{"original boot", func(a *ManagedLocalBootAdmission) { a.OriginalBootID = physical.BootID }},
		{"marker", func(a *ManagedLocalBootAdmission) { a.MarkerSHA256 = strings.Repeat("0", 64) }},
		{"namespace", func(a *ManagedLocalBootAdmission) { a.NamespaceID = "55555555-5555-4555-8555-555555555555" }},
		{"incarnation", func(a *ManagedLocalBootAdmission) { a.IncarnationID = "55555555-5555-4555-8555-555555555555" }},
		{"request", func(a *ManagedLocalBootAdmission) { a.RequestID = "55555555-5555-4555-8555-555555555555" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := admission
			tc.change(&admission)
			defer func() { admission = original }()
			if opened, err := open(); err == nil {
				opened.Close()
				t.Fatal("mismatched admission accepted at startup")
			}
			if err := store.validateIdentity(ctx); err != nil {
				t.Fatalf("running store depends on changed admission: %v", err)
			}
		})
	}
}

func TestManagedLocalBootAdmissionValidation(t *testing.T) {
	a := ManagedLocalBootAdmission{
		Version:        1,
		OriginalBootID: "11111111-1111-4111-8111-111111111111",
		CurrentBootID:  "22222222-2222-4222-8222-222222222222",
		MarkerSHA256:   strings.Repeat("a", 64),
		NamespaceID:    "33333333-3333-4333-8333-333333333333",
		IncarnationID:  "44444444-4444-4444-8444-444444444444",
		RequestID:      "55555555-5555-4555-8555-555555555555",
	}
	if !a.Valid() || a.Continuity().PreviousBootID != a.OriginalBootID {
		t.Fatal("recovered admission rejected")
	}
	fresh := a
	fresh.OriginalBootID = fresh.CurrentBootID
	if !fresh.Valid() || fresh.Continuity() != (LocalBootContinuity{}) {
		t.Fatal("fresh admission did not preserve strict identity")
	}
	for _, mutate := range []func(*ManagedLocalBootAdmission){
		func(p *ManagedLocalBootAdmission) { p.Version = 0 },
		func(p *ManagedLocalBootAdmission) { p.CurrentBootID = "invalid" },
		func(p *ManagedLocalBootAdmission) { p.MarkerSHA256 = strings.Repeat("A", 64) },
		func(p *ManagedLocalBootAdmission) { p.NamespaceID = "invalid" },
	} {
		bad := a
		mutate(&bad)
		if bad.Valid() {
			t.Fatalf("accepted invalid admission: %+v", bad)
		}
	}
}

func TestReadManagedLocalBootAdmission(t *testing.T) {
	if os.Geteuid() != 0 || os.Getegid() != 0 {
		t.Skip("root ownership required")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "admission.json")
	a := ManagedLocalBootAdmission{Version: 1,
		OriginalBootID: "11111111-1111-4111-8111-111111111111", CurrentBootID: "11111111-1111-4111-8111-111111111111",
		MarkerSHA256: strings.Repeat("a", 64), NamespaceID: "22222222-2222-4222-8222-222222222222", IncarnationID: "33333333-3333-4333-8333-333333333333", RequestID: "44444444-4444-4444-8444-444444444444"}
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if _, err := ReadManagedLocalBootAdmission(path); err == nil {
		t.Fatal("missing receipt accepted")
	}
	if err := os.WriteFile(path, data, 0444); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadManagedLocalBootAdmission(path); err != nil || got != a {
		t.Fatalf("valid receipt: %+v, %v", got, err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadManagedLocalBootAdmission(path); err == nil {
		t.Fatal("writable receipt accepted")
	}
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Link(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadManagedLocalBootAdmission(path); err == nil {
		t.Fatal("hardlinked receipt accepted")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadManagedLocalBootAdmission(path); err == nil {
		t.Fatal("unprotected directory accepted")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append([]byte(" "), data...), 0444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadManagedLocalBootAdmission(path); err == nil {
		t.Fatal("noncanonical receipt accepted")
	}
}

func TestManagedLocalBootStartupDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pending := true
		if err := waitManagedBootPublication(t.Context(), func() error {
			if pending {
				pending = false
				return errors.Join(ErrLocalIdentityChanged, errManagedBootPending)
			}
			return nil
		}); err != nil {
			t.Fatalf("newly published receipt rejected: %v", err)
		}
		start := time.Now()
		if err := waitManagedBootPublication(t.Context(), func() error { return ErrLocalIdentityChanged }); !errors.Is(err, ErrLocalIdentityChanged) || time.Since(start) != 0 {
			t.Fatalf("identity failure did not stop startup immediately: %v", err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		err := waitManagedBootPublication(ctx, func() error { return errManagedBootPending })
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unpublished gate: %v", err)
		}
		ctx, stop := context.WithCancel(t.Context())
		err = waitManagedBootPublication(ctx, func() error {
			stop()
			return errManagedBootPending
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("shutdown during publication: %v", err)
		}
	})
}

func TestManagedLocalBootReadyRuntimeAndStore(t *testing.T) {
	if os.Geteuid() != 0 || os.Getegid() != 0 {
		t.Skip("root ownership required")
	}
	ctx := context.Background()
	fixture := newTestLocalBlobStore(t, "", localBlobHooks{})
	content := []byte("valid upload content")
	version, err := fixture.Put(ctx, blobPutRequest(content), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.Close(); err != nil {
		t.Fatal(err)
	}
	repository := &continuityTestRepository{localBlobTestRepository: fixture.repository}
	n := repository.namespace
	admission := ManagedLocalBootAdmission{Version: 1, OriginalBootID: n.BootID, CurrentBootID: n.BootID, MarkerSHA256: n.MarkerDigest, NamespaceID: n.NamespaceID, IncarnationID: n.IncarnationID, RequestID: n.RequestID}
	operation, deployment := "operation_1", "dp-"+strings.Repeat("a", 64)
	canonical, err := json.Marshal(admission)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(append(canonical, '\n'))
	ready := ManagedLocalBootReady{Version: 1, OperationID: operation, DeploymentID: deployment, AdmissionSHA256: fmt.Sprintf("%x", digest)}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	var directory unix.Stat_t
	if err := unix.Stat(dir, &directory); err != nil {
		t.Fatal(err)
	}
	ready.DirectoryDevice, ready.DirectoryInode = uint64(directory.Dev), directory.Ino
	admissionPath, readyPath := filepath.Join(dir, "admission.json"), filepath.Join(dir, "ready.json")
	writeReceipt := func(path string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0444); err != nil {
			t.Fatal(err)
		}
	}
	writeReceipt(admissionPath, admission)
	read := func() (ManagedLocalBootAdmission, error) {
		return readManagedLocalBootRuntimeWithMountPolicy(admissionPath, readyPath, operation, deployment, false)
	}
	if _, err := read(); !errors.Is(err, errManagedBootPending) {
		t.Fatalf("missing ready receipt: %v", err)
	}
	pendingHandoff := filepath.Join(dir, "handoff-"+operation+".json")
	if err := os.WriteFile(pendingHandoff, []byte("revoked"), 0444); err != nil {
		t.Fatal(err)
	}
	if _, err := read(); !errors.Is(err, ErrLocalIdentityChanged) || errors.Is(err, errManagedBootPending) {
		t.Fatalf("revoked predecessor waited for missing ready: %v", err)
	}
	if err := os.Remove(pendingHandoff); err != nil {
		t.Fatal(err)
	}
	publishReady := func(a ManagedLocalBootAdmission) {
		body, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		published := ready
		published.AdmissionSHA256 = fmt.Sprintf("%x", sha256.Sum256(append(body, '\n')))
		writeReceipt(readyPath, published)
	}
	old := admission
	old.OriginalBootID = "11111111-1111-4111-8111-111111111111"
	old.CurrentBootID = old.OriginalBootID
	current := old
	current.CurrentBootID = n.BootID
	writeReceipt(admissionPath, old)
	publishReady(old)
	startupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	step := 0
	err = waitManagedBootPublication(startupCtx, func() error {
		got, err := read()
		switch step {
		case 0, 1:
			if !errors.Is(err, errManagedBootPending) {
				t.Fatalf("premature startup at publication step %d: %v", step, err)
			}
			if step == 0 {
				writeReceipt(admissionPath, current)
			} else {
				publishReady(current)
			}
		case 2:
			if err != nil || got != current {
				t.Fatalf("refused published boot: %v", err)
			}
		}
		step++
		return err
	})
	if err != nil {
		t.Fatalf("startup did not resume after publication: %v", err)
	}
	writeReceipt(admissionPath, admission)
	writeReceipt(readyPath, ready)
	if got, err := read(); err != nil || got != admission {
		t.Fatalf("valid ready receipt rejected: %v", err)
	}
	if got, err := ReadManagedLocalBootReady(readyPath); err != nil || got != ready {
		t.Fatalf("host ready receipt rejected: %v", err)
	}
	if _, err := readManagedLocalBootRuntime(admissionPath, readyPath, operation, deployment); err == nil {
		t.Fatal("runtime accepted a writable receipt filesystem")
	}
	copyDir := t.TempDir()
	if err := os.Chmod(copyDir, 0755); err != nil {
		t.Fatal(err)
	}
	copyAdmission, copyReady := filepath.Join(copyDir, "admission.json"), filepath.Join(copyDir, "ready.json")
	for _, pair := range [][2]string{{admissionPath, copyAdmission}, {readyPath, copyReady}} {
		body, err := os.ReadFile(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pair[1], body, 0444); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReadManagedLocalBootReady(copyReady); err == nil {
		t.Fatal("host accepted ready copied to another directory")
	}
	if _, err := readManagedLocalBootRuntimeWithMountPolicy(copyAdmission, copyReady, operation, deployment, false); err == nil {
		t.Fatal("runtime replay accepted ready copied to another directory")
	}
	if _, err := readManagedLocalBootRuntimeWithMountPolicy(admissionPath, readyPath, "other", deployment, false); err == nil {
		t.Fatal("wrong runtime operation accepted")
	}
	if _, err := readManagedLocalBootRuntimeWithMountPolicy(admissionPath, readyPath, operation, "dp-"+strings.Repeat("b", 64), false); err == nil {
		t.Fatal("wrong runtime deployment accepted")
	}
	open := func() (*LocalBlobStore, error) {
		current, err := read()
		if err != nil {
			return nil, err
		}
		return newLocalBlobStoreWithAdmission(ctx, n.RootPath, repository, localBlobHooks{}, LocalBootContinuity{}, nil, &current)
	}
	store, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	handoff := filepath.Join(dir, "handoff-"+operation+".json")
	if err := os.Symlink("missing", handoff); err != nil {
		t.Fatal(err)
	}
	if _, err := read(); err == nil {
		t.Fatal("surviving ready accepted after handoff")
	}
	if opened, err := open(); err == nil {
		opened.Close()
		t.Fatal("new store accepted startup after handoff")
	}
	reader, err := store.Open(ctx, version, FullByteRange())
	if err != nil {
		t.Fatalf("running store rejected content after handoff: %v", err)
	}
	got, err := io.ReadAll(reader)
	if closeErr := reader.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("running store content after handoff = %q, %v", got, err)
	}
	if err := os.Remove(handoff); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(handoff, []byte("handoff\n"), 0444); err != nil {
		t.Fatal(err)
	}
	if _, err := read(); err == nil {
		t.Fatal("regular handoff accepted with surviving ready")
	}
	if err := os.Remove(handoff); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "handoff-other.json"), []byte("other handoff"), 0444); err != nil {
		t.Fatal(err)
	}
	if _, err := read(); err != nil {
		t.Fatalf("other operation's handoff blocked runtime: %v", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*ManagedLocalBootReady)
	}{
		{"version", func(r *ManagedLocalBootReady) { r.Version = 2 }},
		{"operation", func(r *ManagedLocalBootReady) { r.OperationID = "other" }},
		{"deployment", func(r *ManagedLocalBootReady) { r.DeploymentID = "dp-" + strings.Repeat("b", 64) }},
		{"admission digest", func(r *ManagedLocalBootReady) { r.AdmissionSHA256 = strings.Repeat("b", 64) }},
		{"malformed digest", func(r *ManagedLocalBootReady) { r.AdmissionSHA256 = strings.Repeat("A", 64) }},
		{"directory device", func(r *ManagedLocalBootReady) { r.DirectoryDevice++ }},
		{"directory inode", func(r *ManagedLocalBootReady) { r.DirectoryInode++ }},
		{"missing directory device", func(r *ManagedLocalBootReady) { r.DirectoryDevice = 0 }},
		{"missing directory inode", func(r *ManagedLocalBootReady) { r.DirectoryInode = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := ready
			tc.change(&bad)
			writeReceipt(readyPath, bad)
			if _, err := read(); err == nil || errors.Is(err, errManagedBootPending) {
				t.Fatalf("invalid ready receipt must fail immediately: %v", err)
			}
			if err := store.validateIdentity(ctx); err != nil {
				t.Fatalf("running store depends on changed ready receipt: %v", err)
			}
		})
	}
	writeReceipt(readyPath, ready)
	for _, tc := range []struct {
		name   string
		change func(*ManagedLocalBootAdmission)
	}{
		{"stale boot", func(a *ManagedLocalBootAdmission) {
			a.CurrentBootID = "11111111-1111-4111-8111-111111111111"
			if a.CurrentBootID == n.BootID {
				a.CurrentBootID = "33333333-3333-4333-8333-333333333333"
			}
		}},
		{"cross namespace", func(a *ManagedLocalBootAdmission) {
			a.NamespaceID = "22222222-2222-4222-8222-222222222222"
			if a.NamespaceID == n.NamespaceID {
				a.NamespaceID = "44444444-4444-4444-8444-444444444444"
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := admission
			tc.change(&bad)
			writeReceipt(admissionPath, bad)
			body, err := json.Marshal(bad)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(append(body, '\n'))
			matchingReady := ready
			matchingReady.AdmissionSHA256 = fmt.Sprintf("%x", sum)
			writeReceipt(readyPath, matchingReady)
			if tc.name == "stale boot" {
				if _, err := read(); err == nil {
					t.Fatal("stale boot accepted")
				}
			} else {
				if _, err := read(); err != nil {
					t.Fatalf("valid cross-namespace receipt rejected before namespace check: %v", err)
				}
				if opened, err := newLocalBlobStoreWithAdmission(ctx, n.RootPath, repository, localBlobHooks{}, LocalBootContinuity{}, nil, &bad); err == nil {
					opened.Close()
					t.Fatal("cross-namespace receipt accepted by store")
				}
			}
		})
	}
	writeReceipt(admissionPath, admission)
	writeReceipt(readyPath, ready)
	if err := os.Chmod(readyPath, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := read(); err == nil {
		t.Fatal("writable ready receipt accepted")
	}
	if err := os.Remove(readyPath); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(ready)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(readyPath, append([]byte(" "), append(body, '\n')...), 0444); err != nil {
		t.Fatal(err)
	}
	if _, err := read(); err == nil {
		t.Fatal("noncanonical ready receipt accepted")
	}
}
