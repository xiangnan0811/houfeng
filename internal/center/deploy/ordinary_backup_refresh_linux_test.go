//go:build linux

package deploy

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestOrdinaryBackupArchive(t *testing.T) {
	archive := func(name string, kind byte, mode int64, body string, extra bool) []byte {
		var out bytes.Buffer
		w := tar.NewWriter(&out)
		h := &tar.Header{Name: name, Typeflag: kind, Mode: mode}
		if kind == tar.TypeReg {
			h.Size = int64(len(body))
		} else {
			h.Linkname = "elsewhere"
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg {
			if _, err := w.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
		if extra {
			if err := w.WriteHeader(&tar.Header{Name: "extra", Typeflag: tar.TypeReg, Mode: 0o755}); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	good := archive("houfeng-backup", tar.TypeReg, 0o755, "executable", false)
	for _, tc := range []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"exact executable", good, true},
		{"wrong path", archive("other", tar.TypeReg, 0o755, "executable", false), false},
		{"symlink", archive("houfeng-backup", tar.TypeSymlink, 0o755, "", false), false},
		{"nonexecutable", archive("houfeng-backup", tar.TypeReg, 0o644, "executable", false), false},
		{"extra file", archive("houfeng-backup", tar.TypeReg, 0o755, "executable", true), false},
		{"truncated", good[:len(good)-512], false},
		{"trailing data", append(append([]byte(nil), good...), 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := ordinaryBackupArchive(&out, bytes.NewReader(tc.data))
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
			if tc.valid && out.String() != "executable" {
				t.Fatalf("unexpected contents %q", out.String())
			}
		})
	}
}

func TestOrdinaryBackupRefreshUnconfigured(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	request := ordinaryUpgradeRequest{WorkingDirectory: project}
	if installed, err := ordinaryRefreshBackupExecutable(t.Context(), request); err != nil || installed {
		t.Fatalf("absent directory: installed=%v err=%v", installed, err)
	}
	if err := os.Mkdir(project+".backups", 0o755); err != nil {
		t.Fatal(err)
	}
	if installed, err := ordinaryRefreshBackupExecutable(t.Context(), request); err != nil || installed {
		t.Fatalf("absent controller: installed=%v err=%v", installed, err)
	}
}
