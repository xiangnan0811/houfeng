//go:build linux

package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOrdinaryComposeSourceAbsent(t *testing.T) {
	for _, tt := range []struct {
		name, path string
		symlink    bool
		wantAbsent bool
	}{
		{name: "missing", wantAbsent: true},
		{name: "empty private directory", path: "directory", wantAbsent: true},
		{name: "legacy config", path: "legacy"},
		{name: "private config", path: "private"},
		{name: "legacy config symlink", path: "legacy", symlink: true},
		{name: "private config symlink", path: "private", symlink: true},
		{name: "source directory symlink", path: "source-link"},
		{name: "source directory is file", path: "source-file"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			work := t.TempDir()
			maintenance := filepath.Join(work, "maintenance")
			if err := os.Mkdir(maintenance, 0o700); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(maintenance, SourceMaintenanceSubdirectory)
			if tt.path == "private" || tt.path == "directory" {
				if err := os.Mkdir(source, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			name := filepath.Base(SourceMaintenanceConfigPath)
			var path string
			switch tt.path {
			case "legacy":
				path = filepath.Join(maintenance, name)
			case "private":
				path = filepath.Join(source, name)
			case "source-link", "source-file":
				path = source
			}
			if path != "" {
				if tt.symlink || tt.path == "source-link" {
					if err := os.Symlink("missing-target", path); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(path, []byte("unchanged"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := OrdinaryComposeSourceAbsent(work); got != tt.wantAbsent {
				t.Fatalf("source absent = %v, want %v", got, tt.wantAbsent)
			}
			if !tt.wantAbsent {
				request := ordinaryUpgradeRequest{WorkingDirectory: work, OperationID: "newoperation"}
				err := ordinaryRunComposeUpgrade(context.Background(), request)
				var phase *ordinaryUpgradePhaseError
				if !errors.As(err, &phase) || phase.phase != "source-preflight" || !errors.Is(err, errOrdinaryUpgrade) {
					t.Fatalf("new ordinary operation must refuse at source preflight: %v", err)
				}
				if _, err := os.Lstat(filepath.Join(work, ordinaryControllerLockName)); !os.IsNotExist(err) {
					t.Fatalf("controller lock created before refusal: %v", err)
				}
			}
		})
	}
}
