//go:build linux

package installer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestOnlineUpgradeInstallerRejectsUnsafeOptionsBeforeChanges(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"missing key", []string{"--enable-online-upgrades-existing"}, "--upgrade-center-key is required"},
		{"retrofit enrollment", []string{"--enable-online-upgrades-existing", "--upgrade-center-key", "key", "--enrollment-token", "secret"}, "retrofit does not accept an enrollment token"},
		{"retrofit reenroll", []string{"--enable-online-upgrades-existing", "--upgrade-center-key", "key", "--reenroll"}, "retrofit cannot reenroll"},
		{"both modes", []string{"--enable-online-upgrades-existing", "--enable-online-upgrades", "--upgrade-center-key", "key"}, "online upgrade modes are mutually exclusive"},
		{"missing retrofit instance", []string{"--enable-online-upgrades-existing", "--upgrade-setup-stdin"}, "instance, session and producer are required"},
		{"instance without managed retrofit", []string{"--enable-online-upgrades-existing", "--upgrade-center-key", "key", "--upgrade-expected-instance", "mi_selected"}, "expected authority requires managed retrofit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newInstallerRuntimeTestEnv(t)
			args := append([]string{env.script, "--version", "v1.2.3"}, tt.args...)
			cmd := exec.Command("/bin/sh", args...)
			cmd.Env = []string{"PATH=" + env.binDir, "FAKE_INSTALLER_MARKERS=" + env.markers}
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), tt.want) {
				t.Fatalf("unexpected result %v: %s", err, output)
			}
			if env.exists("release-attempted") || env.exists("install-called") {
				t.Fatal("unsafe request changed the host")
			}
		})
	}
}

func TestManagedAgentCannotBeReenrolledByOrdinaryInstaller(t *testing.T) {
	env := newInstallerRuntimeTestEnv(t)
	managed := filepath.Join(env.dir, "managed-updater")
	mustMkdir(t, managed)
	script := strings.ReplaceAll(Script, "/var/lib/houfeng-agent-updater", managed)
	script = strings.ReplaceAll(script, "/run/houfeng-agent-retrofit.lock", filepath.Join(env.dir, "installer.lock"))
	mustWriteExecutable(t, env.script, script)
	output, err := env.run(t, "--reenroll")
	if err == nil || !strings.Contains(output, "managed or interrupted updater state exists") {
		t.Fatalf("managed reenrollment not refused: %v\n%s", err, output)
	}
	if env.exists("release-attempted") || env.exists("install-called") {
		t.Fatal("managed reenrollment attempted a host change")
	}
}

func TestDisableOnlineUpgradesStopsHelperAndHandlesRefusal(t *testing.T) {
	for _, scenario := range []string{"success", "pending", "retry"} {
		t.Run(scenario, func(t *testing.T) {
			env := newInstallerRuntimeTestEnv(t)
			root := filepath.Join(env.dir, "root")
			for _, dir := range []string{"usr/local/bin", "etc/houfeng-agent-updater", "var/lib/houfeng-agent-updater"} {
				mustMkdir(t, filepath.Join(root, dir))
			}
			for _, path := range []string{"etc/houfeng-agent-updater/config.json", "var/lib/houfeng-agent-updater/state.json"} {
				if err := os.WriteFile(filepath.Join(root, path), []byte("state"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			name := "houfeng-agent-updater"
			if scenario == "retry" {
				name += "-decommission"
			}
			mustWriteExecutable(t, filepath.Join(root, "usr/local/bin", name), "#!/bin/sh\necho decommission >> \"$FAKE_EVENTS\"\n[ \"$FAKE_SCENARIO\" != pending ]\n")
			env.writeCommand(t, "systemctl", "#!/bin/sh\necho \"$*\" >> \"$FAKE_EVENTS\"\nexit 0\n")
			script := strings.NewReplacer("/usr/local/bin/houfeng-agent-updater", filepath.Join(root, "usr/local/bin/houfeng-agent-updater"), "/etc/houfeng-agent-updater", filepath.Join(root, "etc/houfeng-agent-updater"), "/var/lib/houfeng-agent-updater", filepath.Join(root, "var/lib/houfeng-agent-updater")).Replace(Script)
			script = strings.ReplaceAll(script, "/run/houfeng-agent-retrofit.lock", filepath.Join(env.dir, "installer.lock"))
			mustWriteExecutable(t, env.script, script)
			events := filepath.Join(env.dir, "events")
			cmd := exec.Command("/bin/sh", env.script, "--disable-online-upgrades")
			cmd.Env = []string{"PATH=" + env.binDir, "FAKE_EVENTS=" + events, "FAKE_SCENARIO=" + scenario}
			output, err := cmd.CombinedOutput()
			if scenario == "pending" && err == nil {
				t.Fatalf("pending disable succeeded: %s", output)
			}
			if scenario != "pending" && err != nil {
				t.Fatalf("disable failed: %v %s", err, output)
			}
			log, err := os.ReadFile(events)
			if err != nil {
				t.Fatal(err)
			}
			stop, decommission := strings.Index(string(log), "stop houfeng-agent-updater.service"), strings.Index(string(log), "decommission")
			if stop < 0 || decommission < stop {
				t.Fatalf("wrong disable order: %s", log)
			}
			if (strings.Contains(string(log), "start houfeng-agent-updater.service")) != (scenario == "pending") {
				t.Fatalf("wrong restoration behavior: %s", log)
			}
		})
	}
}

func TestInstallerRefusesConcurrentInstallerAndUpdaterTransitions(t *testing.T) {
	for _, lock := range []struct{ name, want string }{{"installer.lock", "another installer operation is running"}, {"updater.lock", "updater state is busy"}} {
		t.Run(lock.name, func(t *testing.T) {
			env := newInstallerRuntimeTestEnv(t)
			file, err := os.OpenFile(filepath.Join(env.dir, lock.name), os.O_CREATE|os.O_RDWR, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				t.Fatal(err)
			}
			defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
			output, err := env.run(t, "--reenroll")
			if err == nil || !strings.Contains(output, lock.want) {
				t.Fatalf("concurrent transition was not refused: %v\n%s", err, output)
			}
			if env.exists("release-attempted") || env.exists("install-called") {
				t.Fatal("concurrent transition modified the host")
			}
		})
	}
}
