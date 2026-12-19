//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/recoveryfs"
	"houfeng/internal/center/sourceretirement"
)

func maintenanceTestConfig(t *testing.T) (string, SourceMaintenanceConfig) {
	t.Helper()
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	guard := filepath.Join(parent, "guard")
	identity, err := ProvisionMaintenanceGuard(guard)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(parent, "source-authority.json"), SourceMaintenanceConfig{
		GuardDirectory: guard, GuardIdentity: identity,
		Witness:           sourceretirement.DomainIdentity{ID: "rd-" + strings.Repeat("a", 64), SystemIdentifier: "123", DatabaseOID: 42, DatabaseName: "witness", Epoch: 1},
		ReaderDatabaseURL: "postgres://reader:secret@example.invalid:5432/witness?sslmode=require",
	}
}

func TestSourceMaintenanceConfigPublication(t *testing.T) {
	path, config := maintenanceTestConfig(t)
	if _, err := LoadSourceMaintenanceConfig(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if err := publishSourceMaintenanceConfig(path, config); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"birth_installed": "false", "birth_lineage_id": `""`, "birth_protocol_version": "0", "birth_reader_database_url": `""`,
	} {
		if string(fields[name]) != want {
			t.Fatalf("initial publication omitted or changed %s", name)
		}
	}
	got, err := LoadSourceMaintenanceConfig(path)
	if err != nil || got != config {
		t.Fatalf("load: %v", err)
	}
	if err := publishSourceMaintenanceConfig(path, config); err != nil {
		t.Fatalf("exact replay: %v", err)
	}
	other := config
	other.ReaderDatabaseURL += "changed"
	if err := publishSourceMaintenanceConfig(path, other); err == nil {
		t.Fatal("conflicting publication accepted")
	}
	got, err = LoadSourceMaintenanceConfig(path)
	if err != nil || got != config {
		t.Fatalf("publication replaced config: %v", err)
	}
}

func TestSourceMaintenanceExplicitReplayCompletesLinkedPublication(t *testing.T) {
	path, config := maintenanceTestConfig(t)
	if err := publishSourceMaintenanceConfig(path, config); err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join(filepath.Dir(path), ".source-authority-"+strings.Repeat("a", 32))
	if err := os.Link(path, temporary); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSourceMaintenanceConfig(path); err == nil {
		t.Fatal("runtime accepted unfinished publication")
	}
	if err := finishSourceConfigPublication(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(temporary); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary remains: %v", err)
	}
	got, err := LoadSourceMaintenanceConfig(path)
	if err != nil || got != config {
		t.Fatalf("replay changed config: %v", err)
	}
}

func TestSourceMaintenanceConfigRejectsUnsafeAndMalformed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, path string, data []byte)
	}{
		{"mode", func(t *testing.T, path string, _ []byte) {
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink", func(t *testing.T, path string, data []byte) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			target := path + ".target"
			if err := os.WriteFile(target, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"duplicate", func(t *testing.T, path string, data []byte) {
			data = append([]byte(`{"guard_directory":"duplicate",`), data[1:]...)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"unknown", func(t *testing.T, path string, data []byte) {
			data = append([]byte(`{"unexpected":true,`), data[1:]...)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"case", func(t *testing.T, path string, data []byte) {
			data = []byte(strings.Replace(string(data), `"guard_directory"`, `"GUARD_DIRECTORY"`, 1))
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"trailing", func(t *testing.T, path string, data []byte) {
			data = append(data, []byte(` {}`)...)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, config := maintenanceTestConfig(t)
			data, err := json.Marshal(sourceWire(config))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			tc.mutate(t, path, data)
			if _, err := LoadSourceMaintenanceConfig(path); err == nil || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unsafe file accepted or reported absent: %v", err)
			}
		})
	}
}

func TestSourceMaintenanceConfigRequiresPrivateParentOnlyWhenPresent(t *testing.T) {
	path, config := maintenanceTestConfig(t)
	if err := os.Chmod(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSourceMaintenanceConfig(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent: %v", err)
	}
	data, err := json.Marshal(sourceWire(config))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSourceMaintenanceConfig(path); err == nil {
		t.Fatal("accepted nonprivate parent")
	}
}

func installedMaintenanceTestConfig(config SourceMaintenanceConfig) SourceMaintenanceConfig {
	config.BirthInstalled = true
	config.BirthLineageID = "bl-" + strings.Repeat("a", 64)
	config.BirthProtocolVersion = 1
	config.BirthReaderDatabaseURL = "postgres://birth_reader:birth-secret@example.invalid:5432/witness?sslmode=require"
	return config
}

func replaceMaintenanceTestConfig(t *testing.T, path string, guard, expected, next SourceMaintenanceConfig) error {
	t.Helper()
	return WithMaintenanceGuard(t.Context(), guard.GuardDirectory, guard.GuardIdentity, true, func() error {
		return publishSourceMaintenanceConfigReplacement(path, expected, next)
	})
}

func TestSourceMaintenanceConfigRequiresExplicitBirthWire(t *testing.T) {
	fields := []string{
		"guard_directory", "guard_identity", "witness", "reader_database_url",
		"birth_installed", "birth_lineage_id", "birth_protocol_version", "birth_reader_database_url",
	}
	birthFields := fields[4:]
	for _, field := range fields {
		t.Run("missing_"+field, func(t *testing.T) {
			path, config := maintenanceTestConfig(t)
			if err := publishSourceMaintenanceConfig(path, config); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var object map[string]json.RawMessage
			if err := json.Unmarshal(data, &object); err != nil {
				t.Fatal(err)
			}
			delete(object, field)
			data, err = json.Marshal(object)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadSourceMaintenanceConfig(path); !errors.Is(err, errSourceMaintenance) {
				t.Fatalf("omitted field accepted or reported absent: %v", err)
			}
		})
	}
	for _, field := range birthFields {
		for _, mutation := range []string{"duplicate", "null"} {
			t.Run(mutation+"_"+field, func(t *testing.T) {
				path, config := maintenanceTestConfig(t)
				if err := publishSourceMaintenanceConfig(path, config); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var object map[string]json.RawMessage
				if err := json.Unmarshal(data, &object); err != nil {
					t.Fatal(err)
				}
				if mutation == "duplicate" {
					prefix := []byte(`{"` + field + `":` + string(object[field]) + `,`)
					data = append(prefix, data[1:]...)
				} else {
					object[field] = json.RawMessage("null")
					data, err = json.Marshal(object)
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := LoadSourceMaintenanceConfig(path); !errors.Is(err, errSourceMaintenance) {
					t.Fatalf("invalid field accepted or reported absent: %v", err)
				}
			})
		}
	}
}

func TestSourceMaintenanceConfigBirthValidation(t *testing.T) {
	cases := []struct {
		name   string
		valid  bool
		mutate func(*SourceMaintenanceConfig)
	}{
		{"installed", true, func(*SourceMaintenanceConfig) {}},
		{"never_installed", true, func(c *SourceMaintenanceConfig) {
			c.BirthInstalled, c.BirthLineageID, c.BirthProtocolVersion, c.BirthReaderDatabaseURL = false, "", 0, ""
		}},
		{"disabled_lineage", false, func(c *SourceMaintenanceConfig) {
			c.BirthInstalled, c.BirthProtocolVersion, c.BirthReaderDatabaseURL = false, 0, ""
		}},
		{"disabled_protocol", false, func(c *SourceMaintenanceConfig) {
			c.BirthInstalled, c.BirthLineageID, c.BirthReaderDatabaseURL = false, "", ""
		}},
		{"disabled_reader", false, func(c *SourceMaintenanceConfig) {
			c.BirthInstalled, c.BirthLineageID, c.BirthProtocolVersion = false, "", 0
		}},
		{"missing_lineage", false, func(c *SourceMaintenanceConfig) { c.BirthLineageID = "" }},
		{"short_lineage", false, func(c *SourceMaintenanceConfig) { c.BirthLineageID = "bl-" + strings.Repeat("a", 63) }},
		{"uppercase_lineage", false, func(c *SourceMaintenanceConfig) { c.BirthLineageID = "bl-" + strings.Repeat("A", 64) }},
		{"invalid_lineage", false, func(c *SourceMaintenanceConfig) { c.BirthLineageID = "bl-" + strings.Repeat("g", 64) }},
		{"wrong_prefix", false, func(c *SourceMaintenanceConfig) { c.BirthLineageID = "rd-" + strings.Repeat("a", 64) }},
		{"missing_protocol", false, func(c *SourceMaintenanceConfig) { c.BirthProtocolVersion = 0 }},
		{"unknown_protocol", false, func(c *SourceMaintenanceConfig) { c.BirthProtocolVersion = 2 }},
		{"missing_reader", false, func(c *SourceMaintenanceConfig) { c.BirthReaderDatabaseURL = "" }},
		{"reader_without_port", false, func(c *SourceMaintenanceConfig) {
			c.BirthReaderDatabaseURL = "postgres://birth:secret@example.invalid/witness?sslmode=require"
		}},
		{"reader_without_tls_mode", false, func(c *SourceMaintenanceConfig) {
			c.BirthReaderDatabaseURL = "postgres://birth:secret@example.invalid:5432/witness"
		}},
		{"reader_role_override", false, func(c *SourceMaintenanceConfig) { c.BirthReaderDatabaseURL += "&user=other" }},
		{"source_reader_invalid", false, func(c *SourceMaintenanceConfig) {
			c.ReaderDatabaseURL = "postgres://reader:secret@example.invalid/witness"
		}},
		{"same_direct_role", false, func(c *SourceMaintenanceConfig) {
			c.BirthReaderDatabaseURL = "postgres://reader:other-secret@other.invalid:5433/other?sslmode=require"
		}},
		{"same_escaped_direct_role", false, func(c *SourceMaintenanceConfig) {
			c.BirthReaderDatabaseURL = "postgres://%72eader:other-secret@other.invalid:5433/other?sslmode=require"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, config := maintenanceTestConfig(t)
			config = installedMaintenanceTestConfig(config)
			tc.mutate(&config)
			if err := publishSourceMaintenanceConfig(path, config); err != nil {
				t.Fatal(err)
			}
			got, err := LoadSourceMaintenanceConfig(path)
			if tc.valid {
				if err != nil || got != config {
					t.Fatalf("valid expectation rejected: %v", err)
				}
			} else if !errors.Is(err, errSourceMaintenance) {
				t.Fatalf("invalid expectation accepted or reported absent: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Fatal("configuration error exposed a credential")
			}
		})
	}
}

func TestSourceMaintenanceConfigReplacementAndReplay(t *testing.T) {
	path, original := maintenanceTestConfig(t)
	if err := publishSourceMaintenanceConfig(path, original); err != nil {
		t.Fatal(err)
	}
	oldData, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	oldFile, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer oldFile.Close()
	oldInfo, err := oldFile.Stat()
	if err != nil {
		t.Fatal(err)
	}
	installed := installedMaintenanceTestConfig(original)
	if err := replaceMaintenanceTestConfig(t, path, original, original, installed); err != nil {
		t.Fatalf("install expectation: %v", err)
	}
	got, err := LoadSourceMaintenanceConfig(path)
	if err != nil || got != installed {
		t.Fatalf("load installed expectation: %v", err)
	}
	newInfo, err := os.Stat(path)
	if err != nil || os.SameFile(oldInfo, newInfo) {
		t.Fatalf("replacement did not publish a new inode: %v", err)
	}
	oldAfter, err := io.ReadAll(oldFile)
	if err != nil || !bytes.Equal(oldData, oldAfter) {
		t.Fatalf("replacement changed the previously opened file: %v", err)
	}
	// Simulate retrying after a rename whose result was not observed.
	if err := replaceMaintenanceTestConfig(t, path, original, original, installed); err != nil {
		t.Fatalf("replay replacement: %v", err)
	}
	if err := replaceMaintenanceTestConfig(t, path, original, installed, installed); err != nil {
		t.Fatalf("replay current expectation: %v", err)
	}
	replayedInfo, err := os.Stat(path)
	if err != nil || !os.SameFile(newInfo, replayedInfo) {
		t.Fatalf("exact replay replaced the inode: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*SourceMaintenanceConfig)
	}{
		{"clear_installed", func(c *SourceMaintenanceConfig) {
			c.BirthInstalled, c.BirthLineageID, c.BirthProtocolVersion, c.BirthReaderDatabaseURL = false, "", 0, ""
		}},
		{"change_lineage", func(c *SourceMaintenanceConfig) { c.BirthLineageID = "bl-" + strings.Repeat("b", 64) }},
		{"change_protocol", func(c *SourceMaintenanceConfig) { c.BirthProtocolVersion = 2 }},
		{"change_guard_directory", func(c *SourceMaintenanceConfig) { c.GuardDirectory += "-other" }},
		{"change_guard_identity", func(c *SourceMaintenanceConfig) { c.GuardIdentity.Nonce[0] ^= 0xff }},
		{"change_witness", func(c *SourceMaintenanceConfig) { c.Witness.Epoch++ }},
		{"reuse_source_reader_role", func(c *SourceMaintenanceConfig) {
			c.BirthReaderDatabaseURL = "postgres://reader:other-secret@other.invalid:5432/witness?sslmode=require"
		}},
		{"oversized", func(c *SourceMaintenanceConfig) {
			c.BirthReaderDatabaseURL = "postgres://birth_reader:" + strings.Repeat("s", sourceConfigLimit) + "@example.invalid:5432/witness?sslmode=require"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := installed
			tc.mutate(&next)
			if err := replaceMaintenanceTestConfig(t, path, original, installed, next); !errors.Is(err, errSourceMaintenance) {
				t.Fatalf("invalid replacement accepted: %v", err)
			}
			got, err := LoadSourceMaintenanceConfig(path)
			if err != nil || got != installed {
				t.Fatalf("invalid replacement altered protected state: %v", err)
			}
		})
	}
	staleNext := installed
	staleNext.BirthReaderDatabaseURL = "postgres://birth_reader:rotated@example.invalid:5432/witness?sslmode=require"
	if err := replaceMaintenanceTestConfig(t, path, original, original, staleNext); !errors.Is(err, errSourceMaintenance) {
		t.Fatalf("stale expected configuration accepted: %v", err)
	}
	got, err = LoadSourceMaintenanceConfig(path)
	if err != nil || got != installed {
		t.Fatalf("stale replacement altered protected state: %v", err)
	}

	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	var before, after unix.Stat_t
	if err := unix.Stat(path, &before); err != nil {
		t.Fatal(err)
	}
	rotated := installed
	rotated.ReaderDatabaseURL = "postgres://source_next:rotated@example.invalid:5432/witness?sslmode=require"
	rotated.BirthReaderDatabaseURL = "postgres://birth_next:rotated@example.invalid:5432/witness?sslmode=require"
	if err := replaceMaintenanceTestConfig(t, path, original, installed, rotated); err != nil {
		t.Fatalf("rotate direct readers: %v", err)
	}
	got, err = LoadSourceMaintenanceConfig(path)
	if err != nil || got != rotated {
		t.Fatalf("load rotated readers: %v", err)
	}
	if err := unix.Stat(path, &after); err != nil {
		t.Fatal(err)
	}
	if after.Uid != uint32(os.Geteuid()) || after.Uid != before.Uid || after.Gid != before.Gid || after.Mode&0o7777 != 0o400 {
		t.Fatal("replacement changed protected ownership or mode")
	}
	if err := replaceMaintenanceTestConfig(t, path, original, installed, rotated); err != nil {
		t.Fatalf("replay rotated readers: %v", err)
	}
}

func TestSourceMaintenanceConfigReplacementRejectsUnsafePaths(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*testing.T, string)
	}{
		{"file_mode", func(t *testing.T, path string) {
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"parent_mode", func(t *testing.T, path string) {
			if err := os.Chmod(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing_file", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
		{"file_symlink", func(t *testing.T, path string) {
			if err := os.Rename(path, path+".original"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path+".original", path); err != nil {
				t.Fatal(err)
			}
		}},
		{"hard_link", func(t *testing.T, path string) {
			if err := os.Link(path, path+".link"); err != nil {
				t.Fatal(err)
			}
		}},
		{"parent_symlink", func(t *testing.T, path string) {
			parent := filepath.Dir(path)
			moved := parent + "-moved"
			if err := os.Rename(parent, moved); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Remove(parent); err != nil {
					t.Errorf("remove parent symlink: %v", err)
				}
				if err := os.Rename(moved, parent); err != nil {
					t.Errorf("restore fixture parent: %v", err)
				}
			})
			if err := os.Symlink(moved, parent); err != nil {
				t.Fatal(err)
			}
		}},
	}
	if os.Geteuid() == 0 {
		cases = append(cases, struct {
			name   string
			mutate func(*testing.T, string)
		}{"foreign_owner", func(t *testing.T, path string) {
			if err := os.Chown(path, 65534, -1); err != nil {
				if errors.Is(err, os.ErrPermission) {
					t.Skip("fixture cannot assign a different file owner")
				}
				t.Fatal(err)
			}
		}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, config := maintenanceTestConfig(t)
			if err := publishSourceMaintenanceConfig(path, config); err != nil {
				t.Fatal(err)
			}
			originalData, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			next := installedMaintenanceTestConfig(config)
			var replayErr error
			err = WithMaintenanceGuard(t.Context(), config.GuardDirectory, config.GuardIdentity, true, func() error {
				tc.mutate(t, path)
				replayErr = publishSourceMaintenanceConfigReplacement(path, config, config)
				return publishSourceMaintenanceConfigReplacement(path, config, next)
			})
			if !errors.Is(replayErr, errSourceMaintenance) {
				t.Fatalf("unsafe exact replay accepted: %v", replayErr)
			}
			if !errors.Is(err, errSourceMaintenance) {
				t.Fatalf("unsafe replacement accepted: %v", err)
			}
			if tc.name == "foreign_owner" {
				if err := os.Chown(path, os.Geteuid(), -1); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name != "missing_file" {
				data, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(data, originalData) {
					t.Fatalf("unsafe replacement changed protected bytes: %v", err)
				}
			}
		})
	}
}

func TestSourceMaintenanceTargetGuardWire(t *testing.T) {
	path, config := maintenanceTestConfig(t)
	config.GuardIdentity.Btrfs = recoveryfs.Binding{Version: 1, FSUUID: [16]byte{1}, TreeID: 5, SubvolumeUUID: [16]byte{2}, BootID: [16]byte{3}}
	if err := publishSourceMaintenanceConfig(path, config); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadSourceMaintenanceConfig(path)
	if err != nil || loaded != config {
		t.Fatalf("target binding round trip: %v", err)
	}
	var object map[string]json.RawMessage
	var guard map[string]json.RawMessage
	var proof map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil || json.Unmarshal(object["guard_identity"], &guard) != nil || json.Unmarshal(guard["btrfs"], &proof) != nil {
		t.Fatal("invalid published target wire")
	}
	for _, tc := range []struct {
		name, field, value string
	}{
		{"missing", "tree_id", ""},
		{"zero", "version", "0"},
		{"null", "tree_id", "null"},
		{"short-uuid", "fs_uuid", "[1]"},
		{"null-uuid-byte", "boot_id", "[null,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]"},
		{"unknown", "extra", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badProof := make(map[string]json.RawMessage, len(proof))
			for k, v := range proof {
				badProof[k] = v
			}
			if tc.value == "" {
				delete(badProof, tc.field)
			} else {
				badProof[tc.field] = json.RawMessage(tc.value)
			}
			guard["btrfs"], err = json.Marshal(badProof)
			if err != nil {
				t.Fatal(err)
			}
			object["guard_identity"], err = json.Marshal(guard)
			if err != nil {
				t.Fatal(err)
			}
			bad, err := json.Marshal(object)
			if err != nil || os.WriteFile(path, bad, 0o600) != nil {
				t.Fatal("write malformed target config")
			}
			if _, err := LoadSourceMaintenanceConfig(path); !errors.Is(err, errSourceMaintenance) {
				t.Fatalf("malformed binding accepted: %v", err)
			}
		})
	}
}

func TestSourceMaintenancePortableGuardWire(t *testing.T) {
	path, config := maintenanceTestConfig(t)
	config.portableGuard = true
	if err := publishSourceMaintenanceConfig(path, config); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var wire sourceConfigWire
	if err := json.Unmarshal(data, &wire); err != nil || wire.GuardDirectory != "guard" {
		t.Fatalf("portable wire: %q, %v", wire.GuardDirectory, err)
	}
	loaded, err := LoadSourceMaintenanceConfig(path)
	if err != nil || loaded != config {
		t.Fatalf("portable load: %v", err)
	}
	if err := WithMaintenanceGuard(t.Context(), loaded.GuardDirectory, loaded.GuardIdentity, false, func() error { return nil }); err != nil {
		t.Fatalf("original guard: %v", err)
	}

	otherPath, otherConfig := maintenanceTestConfig(t)
	if err := os.WriteFile(otherPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	other, err := LoadSourceMaintenanceConfig(otherPath)
	if err != nil || other.GuardDirectory != otherConfig.GuardDirectory || other.GuardIdentity != config.GuardIdentity {
		t.Fatalf("second view did not resolve its own sibling: %v", err)
	}
	if err := WithMaintenanceGuard(t.Context(), other.GuardDirectory, other.GuardIdentity, false, func() error { return nil }); !errors.Is(err, ErrMaintenanceGuardMismatch) {
		t.Fatalf("different physical guard accepted: %v", err)
	}

	for _, relative := range []string{".", "./guard", "../guard", "other", "guard/child", ""} {
		wire.GuardDirectory = relative
		bad, err := json.Marshal(wire)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(otherPath, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSourceMaintenanceConfig(otherPath); !errors.Is(err, errSourceMaintenance) {
			t.Fatalf("relative guard %q accepted: %v", relative, err)
		}
	}
	wire.GuardDirectory = config.GuardDirectory
	legacy, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherPath, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSourceMaintenanceConfig(otherPath); !errors.Is(err, errSourceMaintenance) {
		t.Fatalf("foreign absolute guard accepted: %v", err)
	}
}

func TestSourceMaintenanceWirePreservedOnReplayAndReplacement(t *testing.T) {
	for _, portable := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "portable"}[portable], func(t *testing.T) {
			path, config := maintenanceTestConfig(t)
			config.portableGuard = portable
			if err := publishSourceMaintenanceConfig(path, config); err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := syncSourceConfigReplay(path, config); err != nil {
				t.Fatal(err)
			}
			replayed, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(original, replayed) {
				t.Fatalf("replay changed bytes: %v", err)
			}
			next := installedMaintenanceTestConfig(config)
			next.portableGuard = !portable
			if err := replaceMaintenanceTestConfig(t, path, config, config, next); err != nil {
				t.Fatal(err)
			}
			replaced, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var wire sourceConfigWire
			if err := json.Unmarshal(replaced, &wire); err != nil {
				t.Fatal(err)
			}
			want := config.GuardDirectory
			if portable {
				want = "guard"
			}
			if wire.GuardDirectory != want {
				t.Fatalf("replacement changed guard wire: got %q, want %q", wire.GuardDirectory, want)
			}
		})
	}
}

func TestSourceMaintenanceStockLayoutSelection(t *testing.T) {
	root := filepath.Join(t.TempDir(), "maintenance")
	if err := os.MkdirAll(filepath.Join(root, SourceMaintenanceSubdirectory), 0o700); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(root, "source-authority.json")
	newPath := filepath.Join(root, SourceMaintenanceSubdirectory, "source-authority.json")
	_, config := maintenanceTestConfig(t)
	config.GuardDirectory = filepath.Join(root, "guard")
	var err error
	config.GuardIdentity, err = ProvisionMaintenanceGuard(config.GuardDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishSourceMaintenanceConfig(legacyPath, config); err != nil {
		t.Fatal(err)
	}
	got, selected, err := loadSourceMaintenanceForRuntime(newPath, true)
	if err != nil || selected != legacyPath || got != config {
		t.Fatalf("legacy selection: %q, %v", selected, err)
	}
	if _, selected, err := loadSourceMaintenanceForRuntime(newPath, false); err == nil || selected != newPath {
		t.Fatalf("explicit path switched to legacy: %q, %v", selected, err)
	}
	if err := os.WriteFile(newPath, []byte("malformed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadSourceMaintenanceForRuntime(newPath, true); !errors.Is(err, errSourceMaintenance) {
		t.Fatalf("dual layout accepted: %v", err)
	}
	for _, path := range []string{legacyPath, newPath} {
		if _, err := LoadSourceMaintenanceConfig(path); !errors.Is(err, errSourceMaintenance) {
			t.Fatalf("dual layout accepted for %s: %v", path, err)
		}
	}
	if err := os.Remove(legacyPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(newPath); err != nil {
		t.Fatal(err)
	}
	config.GuardDirectory = filepath.Join(filepath.Dir(newPath), "guard")
	config.GuardIdentity, err = ProvisionMaintenanceGuard(config.GuardDirectory)
	if err != nil {
		t.Fatal(err)
	}
	config.portableGuard = true
	if err := publishSourceMaintenanceConfig(newPath, config); err != nil {
		t.Fatal(err)
	}
	got, selected, err = loadSourceMaintenanceForRuntime(newPath, true)
	if err != nil || selected != newPath || got != config {
		t.Fatalf("new layout selection: %q, %v", selected, err)
	}
	if err := WithMaintenanceGuard(t.Context(), got.GuardDirectory, got.GuardIdentity, false, func() error {
		if err := os.Symlink("missing", legacyPath); err != nil {
			return err
		}
		_, _, err := loadSourceMaintenanceForRuntime(newPath, true)
		if !errors.Is(err, errSourceMaintenance) {
			t.Fatalf("guarded recheck accepted alternate: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSourceMaintenanceProvisionRejectsAlternateBeforeSideEffects(t *testing.T) {
	for _, nestedTarget := range []bool{false, true} {
		for _, symlink := range []bool{false, true} {
			root := filepath.Join(t.TempDir(), "maintenance")
			if err := os.MkdirAll(filepath.Join(root, SourceMaintenanceSubdirectory), 0o700); err != nil {
				t.Fatal(err)
			}
			legacyPath := filepath.Join(root, "source-authority.json")
			newPath := filepath.Join(root, SourceMaintenanceSubdirectory, "source-authority.json")
			target, alternate := legacyPath, newPath
			if nestedTarget {
				target, alternate = newPath, legacyPath
			}
			if symlink {
				if err := os.Symlink("missing", alternate); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(alternate, []byte("malformed"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, config := maintenanceTestConfig(t)
			if _, err := ProvisionSourceMaintenanceConfig(target, config.Witness, config.ReaderDatabaseURL); !errors.Is(err, errSourceMaintenance) {
				t.Fatalf("alternate accepted: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(target), "guard")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("provisioning created a guard: %v", err)
			}
			if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("provisioning created a config: %v", err)
			}
		}
	}
}

func TestSourceMaintenanceProvisionRetainedFences(t *testing.T) {
	witness := sourceretirement.DomainIdentity{ID: "rd-" + strings.Repeat("a", 64), SystemIdentifier: "123", DatabaseOID: 42, DatabaseName: "witness", Epoch: 1}
	const readerURL = "postgres://reader:secret@example.invalid:5432/witness?sslmode=require"
	originalWitness := provisionSourceWitness
	t.Cleanup(func() { provisionSourceWitness = originalWitness })
	called := 0
	provisionSourceWitness = func(_ context.Context, got sourceretirement.DomainIdentity, dsn string) error {
		called++
		if got != witness || dsn != readerURL {
			t.Fatal("provisioning changed the witness input")
		}
		return nil
	}

	for _, scenario := range []string{"journal", "receipt", "journal-link", "receipt-link", "malformed-entry", "directory-symlink", "dangling-symlink", "directory-file", "unsafe-mode", "absent", "empty", "legacy-replay", "portable-replay"} {
		t.Run(scenario, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "maintenance")
			parent := filepath.Join(root, SourceMaintenanceSubdirectory)
			if err := os.MkdirAll(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(parent, "source-authority.json")
			fences := filepath.Join(parent, "fences")
			var evidencePath string
			var evidence []byte
			var originalConfig []byte
			var expected SourceMaintenanceConfig
			switch scenario {
			case "directory-symlink", "dangling-symlink":
				target := filepath.Join(root, "elsewhere")
				if scenario == "directory-symlink" {
					if err := os.Mkdir(target, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(target, fences); err != nil {
					t.Fatal(err)
				}
			case "directory-file":
				if err := os.WriteFile(fences, []byte("invalid"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "unsafe-mode":
				if err := os.Mkdir(fences, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(fences, 0o755); err != nil {
					t.Fatal(err)
				}
			case "empty":
				if err := os.Mkdir(fences, 0o700); err != nil {
					t.Fatal(err)
				}
			case "absent":
			default:
				if strings.HasSuffix(scenario, "-replay") {
					identity, err := ProvisionMaintenanceGuard(filepath.Join(parent, "guard"))
					if err != nil {
						t.Fatal(err)
					}
					expected = SourceMaintenanceConfig{GuardDirectory: filepath.Join(parent, "guard"), GuardIdentity: identity, Witness: witness, ReaderDatabaseURL: readerURL, portableGuard: scenario == "portable-replay"}
					if err := publishSourceMaintenanceConfig(path, expected); err != nil {
						t.Fatal(err)
					}
					originalConfig, err = os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
				}
				dir, err := fenceJournalDir(path)
				if err != nil {
					t.Fatal(err)
				}
				if scenario == "malformed-entry" {
					evidencePath = filepath.Join(fences, "unexpected")
					err = os.WriteFile(evidencePath, []byte("malformed"), 0o600)
				} else if strings.HasPrefix(scenario, "receipt") {
					evidencePath = filepath.Join(fences, "rid.network.json")
					err = fencePublish(dir, "rid.network.json", fenceNetworkReceipt{Version: 1, RecoveryID: "rid", NetworkID: strings.Repeat("b", 64)})
				} else {
					evidencePath = filepath.Join(fences, "rid.json")
					request := ComposeOfflineFenceRequest{RecoveryID: "rid", Project: "project", WorkingDirectory: root, DatabaseContainerID: strings.Repeat("a", 64), ControlConfigPath: path}
					err = fencePublish(dir, "rid.json", fenceJournal{Version: 1, Request: request, Containers: []fenceContainer{{ID: request.DatabaseContainerID, Service: "db"}}})
				}
				unix.Close(dir)
				if err != nil {
					t.Fatal(err)
				}
				if strings.HasSuffix(scenario, "-link") {
					if err := os.Link(evidencePath, filepath.Join(fences, ".tmp-"+strings.Repeat("a", 32))); err != nil {
						t.Fatal(err)
					}
				}
				evidence, err = os.ReadFile(evidencePath)
				if err != nil {
					t.Fatal(err)
				}
			}

			before := called
			got, err := ProvisionSourceMaintenanceConfig(path, witness, readerURL)
			if called != before+1 {
				t.Fatal("public provisioning did not use the fake witness")
			}
			allowed := scenario == "absent" || scenario == "empty" || strings.HasSuffix(scenario, "-replay")
			if allowed {
				if err != nil {
					t.Fatalf("provisioning rejected %s: %v", scenario, err)
				}
				if strings.HasSuffix(scenario, "-replay") {
					if got != expected {
						t.Fatal("replay changed the guard identity")
					}
					data, err := os.ReadFile(path)
					if err != nil || !bytes.Equal(data, originalConfig) {
						t.Fatalf("replay changed config wire: %v", err)
					}
				} else if _, err := os.Stat(filepath.Join(parent, "guard", maintenanceGuardFilename)); err != nil {
					t.Fatalf("fresh provisioning did not create guard: %v", err)
				}
				if loaded, err := LoadSourceMaintenanceConfig(path); err != nil || loaded != got {
					t.Fatalf("provisioned config did not load: %v", err)
				}
			} else {
				if !errors.Is(err, errSourceMaintenance) {
					t.Fatalf("retained or unsafe fences accepted: %v", err)
				}
				for _, name := range []string{path, filepath.Join(parent, "guard")} {
					if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("rejected provisioning changed %s: %v", name, err)
					}
				}
			}
			if evidencePath != "" {
				data, err := os.ReadFile(evidencePath)
				if err != nil || !bytes.Equal(data, evidence) {
					t.Fatalf("fence evidence changed: %v", err)
				}
				if strings.HasSuffix(scenario, "-link") {
					info, err := os.Lstat(filepath.Join(fences, ".tmp-"+strings.Repeat("a", 32)))
					if err != nil || !info.Mode().IsRegular() {
						t.Fatalf("pending fence link changed: %v", err)
					}
				}
			}
		})
	}
}

func TestSourceMaintenanceProvisionRetainedFencesInExplicitLayouts(t *testing.T) {
	witness := sourceretirement.DomainIdentity{ID: "rd-" + strings.Repeat("a", 64), SystemIdentifier: "123", DatabaseOID: 42, DatabaseName: "witness", Epoch: 1}
	const readerURL = "postgres://reader:secret@example.invalid:5432/witness?sslmode=require"
	originalWitness := provisionSourceWitness
	t.Cleanup(func() { provisionSourceWitness = originalWitness })
	provisionSourceWitness = func(_ context.Context, got sourceretirement.DomainIdentity, dsn string) error {
		if got != witness || dsn != readerURL {
			t.Fatal("provisioning changed the witness input")
		}
		return nil
	}

	for _, layout := range []string{"custom", "relocated"} {
		for _, scenario := range []string{"retained", "absent", "empty", "absolute-replay"} {
			t.Run(layout+"/"+scenario, func(t *testing.T) {
				root := t.TempDir()
				parent := filepath.Join(root, "custom-control")
				name := "control.json"
				if layout == "relocated" {
					parent = filepath.Join(root, "relocated-mount", SourceMaintenanceSubdirectory)
					name = "source-authority.json"
				}
				if err := os.MkdirAll(parent, 0o700); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(parent, name)
				guard := filepath.Join(parent, "guard")
				fences := filepath.Join(parent, "fences")
				var expected SourceMaintenanceConfig
				var configBytes, guardBytes, fenceBytes []byte
				if scenario == "absolute-replay" {
					identity, err := ProvisionMaintenanceGuard(guard)
					if err != nil {
						t.Fatal(err)
					}
					expected = SourceMaintenanceConfig{GuardDirectory: guard, GuardIdentity: identity, Witness: witness, ReaderDatabaseURL: readerURL}
					if err := publishSourceMaintenanceConfig(path, expected); err != nil {
						t.Fatal(err)
					}
					configBytes, err = os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					guardBytes, err = os.ReadFile(filepath.Join(guard, maintenanceGuardFilename))
					if err != nil {
						t.Fatal(err)
					}
				}
				if scenario == "empty" {
					if err := os.Mkdir(fences, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if scenario == "retained" || scenario == "absolute-replay" {
					dir, err := fenceJournalDir(path)
					if err != nil {
						t.Fatal(err)
					}
					request := ComposeOfflineFenceRequest{RecoveryID: "rid", Project: "project", WorkingDirectory: root, DatabaseContainerID: strings.Repeat("a", 64), ControlConfigPath: path}
					err = fencePublish(dir, "rid.json", fenceJournal{Version: 1, Request: request, Containers: []fenceContainer{{ID: request.DatabaseContainerID, Service: "db"}}})
					unix.Close(dir)
					if err != nil {
						t.Fatal(err)
					}
					fenceBytes, err = os.ReadFile(filepath.Join(fences, "rid.json"))
					if err != nil {
						t.Fatal(err)
					}
				}

				got, err := ProvisionSourceMaintenanceConfig(path, witness, readerURL)
				if scenario == "retained" {
					if !errors.Is(err, errSourceMaintenance) {
						t.Fatalf("retained fence accepted: %v", err)
					}
					for _, missing := range []string{path, guard} {
						if _, err := os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("rejected provisioning changed %s: %v", missing, err)
						}
					}
				} else {
					if err != nil {
						t.Fatalf("provisioning rejected %s: %v", scenario, err)
					}
					if scenario == "absolute-replay" && got != expected {
						t.Fatal("replay changed the guard identity or wire format")
					}
					if loaded, err := LoadSourceMaintenanceConfig(path); err != nil || loaded != got {
						t.Fatalf("provisioned config did not load: %v", err)
					}
				}
				for _, check := range []struct {
					path string
					want []byte
				}{
					{path, configBytes},
					{filepath.Join(guard, maintenanceGuardFilename), guardBytes},
					{filepath.Join(fences, "rid.json"), fenceBytes},
				} {
					if check.want == nil {
						continue
					}
					data, err := os.ReadFile(check.path)
					if err != nil || !bytes.Equal(data, check.want) {
						t.Fatalf("provisioning changed %s: %v", check.path, err)
					}
				}
			})
		}
	}
}
