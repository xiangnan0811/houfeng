//go:build linux

package deploy

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/sourceretirement"
)

func sourceActivationReaderFixture(t *testing.T) (SourceActivationEvidence, string) {
	t.Helper()
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		t.Skip("requires root for protected source runtime files")
	}
	work, err := os.MkdirTemp("/run", "houfeng-source-reader-")
	if err != nil {
		t.Skipf("protected fixture root unavailable: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	if err := os.Chmod(work, 0o755); err != nil {
		t.Fatal(err)
	}
	maintenance := filepath.Join(work, "maintenance")
	if err := os.Mkdir(maintenance, 0o755); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(maintenance, "backup")
	if err := backupfence.Prepare(backup); err != nil {
		t.Fatal(err)
	}
	var e SourceActivationEvidence
	e.Request.WorkingDirectory = work
	e.ReaderURL = "postgres://source_reader:secret@witness.example:5432/witness?sslmode=require"
	e.WitnessIdentity = sourceretirement.DomainIdentity{ID: "rd-" + strings.Repeat("a", 64), SystemIdentifier: "123", DatabaseOID: 42, DatabaseName: "witness", Epoch: 1}
	return e, backup
}

func TestSourceActivationReaderPublicationAndReplay(t *testing.T) {
	e, backup := sourceActivationReaderFixture(t)
	anchor := filepath.Join(backup, "effects")
	before, err := os.Stat(anchor)
	if err != nil {
		t.Fatal(err)
	}
	anchorBody, err := os.ReadFile(anchor)
	if err != nil {
		t.Fatal(err)
	}
	if sourceActivationVerifyReader(e) == nil {
		t.Fatal("verification accepted missing runtime inputs")
	}
	if _, err := os.Lstat(filepath.Join(backup, sourceActivationReaderDirectory)); !os.IsNotExist(err) {
		t.Fatalf("verification changed filesystem: %v", err)
	}
	if err := sourceActivationStageReader(e); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(backup, sourceActivationReaderDirectory)
	identity, err := json.Marshal(e.WitnessIdentity)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{sourceActivationReaderURLFile: []byte(e.ReaderURL), sourceActivationReaderIdentityFile: identity} {
		path := filepath.Join(dir, name)
		body, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(body, want) {
			t.Fatalf("incorrect %s contents: %v", name, err)
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		sys := st.Sys().(*syscall.Stat_t)
		if !st.Mode().IsRegular() || st.Mode().Perm() != 0o440 || sys.Uid != 0 || sys.Gid != 10001 || sys.Nlink != 1 {
			t.Fatalf("unsafe %s metadata: %v", name, st)
		}
	}
	urlInfo, err := os.Stat(filepath.Join(dir, sourceActivationReaderURLFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := sourceActivationStageReader(e); err != nil {
		t.Fatalf("exact replay: %v", err)
	}
	if err := sourceActivationVerifyReader(e); err != nil {
		t.Fatalf("verify: %v", err)
	}
	replayed, err := os.Stat(filepath.Join(dir, sourceActivationReaderURLFile))
	if err != nil || !os.SameFile(urlInfo, replayed) {
		t.Fatalf("replay replaced reader file: %v", err)
	}
	// Model process loss after the first no-replace rename.
	if err := os.Remove(filepath.Join(dir, sourceActivationReaderIdentityFile)); err != nil {
		t.Fatal(err)
	}
	if sourceActivationVerifyReader(e) == nil {
		t.Fatal("verification accepted partial publication")
	}
	if err := sourceActivationStageReader(e); err != nil {
		t.Fatalf("partial replay: %v", err)
	}
	if err := sourceActivationVerifyReader(e); err != nil {
		t.Fatalf("verify after partial replay: %v", err)
	}
	after, err := os.Stat(anchor)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("backup anchor replaced: %v", err)
	}
	gotAnchor, err := os.ReadFile(anchor)
	if err != nil || !bytes.Equal(anchorBody, gotAnchor) {
		t.Fatalf("backup anchor changed: %v", err)
	}

	probe := func(uid, gid uint32, script string) error {
		cmd := exec.Command("/bin/sh", "-ec", script, "probe", dir)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: gid, Groups: []uint32{}}}
		return cmd.Run()
	}
	if err := probe(10001, 10001, `test -r "$1/reader.url" && test -r "$1/witness-identity.json" && test ! -w "$1/reader.url" && test ! -w "$1"`); err != nil {
		t.Fatalf("runtime cannot read protected inputs or can write them: %v", err)
	}
	if err := probe(10003, 10003, `test ! -r "$1/reader.url" && test ! -r "$1/witness-identity.json"`); err != nil {
		t.Fatalf("unrelated identity can read runtime inputs: %v", err)
	}
}

func TestSourceActivationReaderRejectsDrift(t *testing.T) {
	for _, tc := range []struct {
		name  string
		alter func(*testing.T, SourceActivationEvidence, string)
	}{
		{"different credential", func(t *testing.T, e SourceActivationEvidence, dir string) {
			path := filepath.Join(dir, sourceActivationReaderURLFile)
			if err := os.Chmod(path, 0o640); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(e.ReaderURL+"changed"), 0o640); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o440); err != nil {
				t.Fatal(err)
			}
		}},
		{"writable file", func(t *testing.T, _ SourceActivationEvidence, dir string) {
			if err := os.Chmod(filepath.Join(dir, sourceActivationReaderURLFile), 0o640); err != nil {
				t.Fatal(err)
			}
		}},
		{"hard link", func(t *testing.T, _ SourceActivationEvidence, dir string) {
			if err := os.Link(filepath.Join(dir, sourceActivationReaderURLFile), filepath.Join(dir, "foreign-link")); err != nil {
				t.Fatal(err)
			}
		}},
		{"symbolic link", func(t *testing.T, _ SourceActivationEvidence, dir string) {
			path := filepath.Join(dir, sourceActivationReaderURLFile)
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path+".old", path); err != nil {
				t.Fatal(err)
			}
		}},
		{"writable directory", func(t *testing.T, _ SourceActivationEvidence, dir string) {
			if err := os.Chmod(dir, 0o770); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, backup := sourceActivationReaderFixture(t)
			if err := sourceActivationStageReader(e); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(backup, sourceActivationReaderDirectory)
			// Drift in the first file must not cause the missing second one to be published.
			if err := os.Remove(filepath.Join(dir, sourceActivationReaderIdentityFile)); err != nil {
				t.Fatal(err)
			}
			tc.alter(t, e, dir)
			if sourceActivationStageReader(e) == nil || sourceActivationVerifyReader(e) == nil {
				t.Fatal("accepted drift")
			}
			if _, err := os.Lstat(filepath.Join(dir, sourceActivationReaderIdentityFile)); !os.IsNotExist(err) {
				t.Fatalf("drift caused another publication: %v", err)
			}
		})
	}
}
