//go:build linux

package composerecovery

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceRestoreGlobalsRejectsWitnessRoles(t *testing.T) {
	var dump strings.Builder
	for _, role := range []string{"postgres", "houfeng_runtime", "houfeng_platform_admin", "houfeng_record_deletion_worker", "houfeng_migrator", "houfeng_records_authority"} {
		attributes := "NOSUPERUSER NOINHERIT NOCREATEROLE NOCREATEDB LOGIN NOREPLICATION NOBYPASSRLS"
		if role == "postgres" {
			attributes = "SUPERUSER INHERIT CREATEROLE CREATEDB LOGIN REPLICATION BYPASSRLS"
		}
		fmt.Fprintf(&dump, "CREATE ROLE %s;\nALTER ROLE %s WITH %s PASSWORD 'SCRAM-SHA-256$4096:c2FsdA==$c3RvcmVk:c2VydmVy';\n", role, role, attributes)
	}
	if _, err := sourceRestoreGlobals(strings.NewReader(dump.String())); err != nil {
		t.Fatalf("valid source APP globals rejected: %v", err)
	}
	dump.WriteString("CREATE ROLE w2_source_producer;\n")
	if _, err := sourceRestoreGlobals(strings.NewReader(dump.String())); err == nil {
		t.Fatal("source APP globals accepted a witness principal")
	}
}

func TestSourceRestoreDeploymentScopeAcceptsOnlyBoundSourceExpectation(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("restored archive members must have their actual Compose ownership")
	}
	root := t.TempDir()
	for _, name := range []string{".env", "compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"attachments", "records-authority", "center-config", "local-namespace-init", "secrets"} {
		if err := os.MkdirAll(filepath.Join(root, "data", name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, group := range []struct {
		name  string
		mode  os.FileMode
		gid   int
		files []string
	}{
		{"db-init", 0400, 10002, []string{"postgres_bootstrap_password", "houfeng_runtime_password", "houfeng_platform_admin_password", "houfeng_record_deletion_worker_password", "houfeng_migrator_password"}},
		{"processor", 0040, 10001, []string{"houfeng_runtime_password"}},
		{"local-namespace-init", 0440, 10001, []string{"houfeng_platform_admin_password"}},
	} {
		directory := filepath.Join(root, "data", "secrets", group.name)
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range group.files {
			path := filepath.Join(directory, name)
			if err := os.WriteFile(path, []byte("fixture credential"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(path, 10002, group.gid); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, group.mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := restoreDeploymentScope(root, nil); err != nil {
		t.Fatalf("ordinary portable layout refused: %v", err)
	}
	expectation := sourceCaptureSnapshotExpectation{
		Version: 1, DeploymentID: "dp-" + strings.Repeat("d", 64),
		Application:          sourceCaptureDomain{ID: "rd-" + strings.Repeat("a", 64), SystemIdentifier: "15", DatabaseOID: 16001, DatabaseName: "houfeng", Epoch: 1},
		Witness:              sourceCaptureDomain{ID: "rd-" + strings.Repeat("b", 64), SystemIdentifier: "16", DatabaseOID: 16002, DatabaseName: "witness", Epoch: 1},
		EnrollmentRecoveryID: "original-enrollment", BirthExpectation: "never-installed", Purpose: "final_transfer",
	}
	if err := restoreDeploymentScope(root, &expectation); err == nil {
		t.Fatal("source layout succeeded without the captured expectation")
	}
	wire, err := json.Marshal(expectation)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, sourceCaptureExpectationFile), append(wire, '\n'), 0400); err != nil {
		t.Fatal(err)
	}
	if err := restoreDeploymentScope(root, &expectation); err != nil {
		t.Fatalf("source capture layout refused: %v", err)
	}
	if err := restoreDeploymentScope(root, nil); err == nil {
		t.Fatal("ordinary layout accepted the source-only artifact")
	}
	expectation.EnrollmentRecoveryID = "foreign-enrollment"
	if err := restoreDeploymentScope(root, &expectation); err == nil {
		t.Fatal("source restore accepted a foreign enrollment expectation")
	}
}

func TestSourceRestoreCreatesStageDirectoriesWithExactModes(t *testing.T) {
	parent := t.TempDir()
	if err := os.Chmod(parent, os.ModeSetgid|0755); err != nil {
		t.Fatal(err)
	}
	operation := filepath.Join(parent, "target.houfeng-source-restore")
	for _, dir := range []struct {
		path string
		mode os.FileMode
	}{
		{operation, 0700},
		{filepath.Join(operation, "bundle"), 0700},
		{filepath.Join(operation, "maintenance"), 0755},
	} {
		if err := sourceRestoreMkdir(dir.path, dir.mode); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(dir.path)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode(); mode != os.ModeDir|dir.mode {
			t.Fatalf("stage directory %q mode = %s, want %s", dir.path, mode, os.ModeDir|dir.mode)
		}
	}
}

func TestSourceRestoreRejectsWritableTargetAncestor(t *testing.T) {
	root := os.Getenv("HOUFENG_BIRTH_LAUNCH_FIXTURE_ROOT")
	if os.Geteuid() != 0 || root == "" {
		t.Skip("requires a root-owned, traversable launch fixture root")
	}
	parent, err := os.MkdirTemp(root, "restore-parent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(parent) })
	o := Options{ProjectDir: filepath.Join(parent, "target")}
	if err := os.Chmod(parent, os.ModeSetgid|0755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := restoreTargetPath(o, false); err != nil {
		t.Fatalf("source target rejected under a protected parent: %v", err)
	}
	if err := os.Chmod(parent, os.ModeSticky|0777); err != nil {
		t.Fatal(err)
	}
	if _, _, err := restoreTarget(o); err != nil {
		t.Fatalf("ordinary target rejected under a sticky parent: %v", err)
	}
	if _, _, err := restoreTargetPath(o, false); err == nil || !strings.Contains(err.Error(), parent) {
		t.Fatalf("source target did not report the writable ancestor %q: %v", parent, err)
	}
}
