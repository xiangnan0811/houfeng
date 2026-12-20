//go:build linux

package installer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFreshManagedRetryPreservesHelper(t *testing.T) {
	env := newInstallerRuntimeTestEnv(t)
	root := filepath.Join(env.dir, "root")
	for _, dir := range []string{"usr/local/bin", "var/lib", "etc/systemd/system", "run/systemd/system"} {
		mustMkdir(t, filepath.Join(root, dir))
	}
	agent := "#!/bin/sh\nexit 0\n"
	helper := `#!/bin/sh
case "$1" in
 check-center-url) exit 0;;
 installed-version) [ ! -f "$FAKE_ROOT/pending" ] || exit 1; echo v1.30.0;;
 check-setup) [ ! -f "$FAKE_ROOT/pending" ] && [ -f "$FAKE_ROOT/etc/houfeng-agent-updater/config.json" ] || exit 1
   while [ "$#" -gt 0 ]; do case "$1" in --version) [ "$2" = v1.30.0 ] || exit 1; shift 2;; --asset-sha256) expected="$2"; shift 2;; *) shift;; esac; done
   [ "$expected" = "$(sha256sum "$FAKE_ROOT/usr/local/bin/houfeng-agent" | awk '{print $1}')" ];;
 init) mkdir -p "$FAKE_ROOT/etc/houfeng-agent-updater" "$FAKE_ROOT/var/lib/houfeng-agent-updater"
   if [ -f "$FAKE_ROOT/fail-init" ]; then echo partial-state > "$FAKE_ROOT/var/lib/houfeng-agent-updater/state.json"; rm "$FAKE_ROOT/fail-init"; exit 1; fi
   [ -f "$FAKE_ROOT/etc/houfeng-agent-updater/config.json" ] || echo '{"center_origin":"https://center.example/prefix","host_private_key":"original-key"}' > "$FAKE_ROOT/etc/houfeng-agent-updater/config.json"
   [ -f "$FAKE_ROOT/var/lib/houfeng-agent-updater/state.json" ] || echo state > "$FAKE_ROOT/var/lib/houfeng-agent-updater/state.json";;
 setup) IFS= read -r grant; printf '%s' "$grant" > "$FAKE_ROOT/grant";;
esac
`
	digest := func(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
	version := "v1.30.0"
	asset := "houfeng-agent_" + version + "_linux_amd64"
	updater := "houfeng-agent-updater_" + version + "_linux_amd64"
	metadata := fmt.Sprintf(`{"version":%q,"revision":2,"queue_format":2,"compatibility":1,"min_updater":1,"assets":{"amd64":{"sha256":%q,"size":%d},"arm64":{"sha256":%q,"size":1}}}`, version, digest(agent), len(agent), strings.Repeat("a", 64))
	releases := filepath.Join(env.dir, "releases")
	mustMkdir(t, releases)
	for name, content := range map[string]string{asset: agent, updater: helper, "agent-upgrade.json": metadata, "sha256sums.txt": fmt.Sprintf("%s  %s\n%s  %s\n%s  houfeng-agent_%s_linux_arm64\n%s  agent-upgrade.json\n", digest(agent), asset, digest(helper), updater, strings.Repeat("a", 64), version, digest(metadata)), "sha256sums.txt.minisig": "signature"} {
		if err := os.WriteFile(filepath.Join(releases, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	newVersion := "v1.30.1"
	newAgent := "#!/bin/sh\necho newer-agent\n"
	newAsset := "houfeng-agent_" + newVersion + "_linux_amd64"
	newUpdater := "houfeng-agent-updater_" + newVersion + "_linux_amd64"
	newHelper := helper + "# newer helper bytes\n"
	newMetadata := fmt.Sprintf(`{"version":%q,"revision":2,"queue_format":2,"compatibility":1,"min_updater":1,"assets":{"amd64":{"sha256":%q,"size":%d},"arm64":{"sha256":%q,"size":1}}}`, newVersion, digest(newAgent), len(newAgent), strings.Repeat("a", 64))
	mustMkdir(t, filepath.Join(releases, newVersion))
	for name, content := range map[string]string{newAsset: newAgent, newUpdater: newHelper, "agent-upgrade.json": newMetadata, "sha256sums.txt": fmt.Sprintf("%s  %s\n%s  %s\n%s  houfeng-agent_%s_linux_arm64\n%s  agent-upgrade.json\n", digest(newAgent), newAsset, digest(newHelper), newUpdater, strings.Repeat("a", 64), newVersion, digest(newMetadata)), "sha256sums.txt.minisig": "signature"} {
		if err := os.WriteFile(filepath.Join(releases, newVersion, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	script := strings.NewReplacer("/usr/local/bin", filepath.Join(root, "usr/local/bin"), "/etc/systemd/system", filepath.Join(root, "etc/systemd/system"), "/etc/houfeng-agent", filepath.Join(root, "etc/houfeng-agent"), "/var/lib", filepath.Join(root, "var/lib"), "/run/systemd/system", filepath.Join(root, "run/systemd/system"), "/run/houfeng-agent-retrofit.lock", filepath.Join(root, "run/installer.lock"), "for detector_dir in /usr/bin /bin;", "for detector_dir in "+env.binDir+";").Replace(Script)
	mustWriteExecutable(t, env.script, script)
	for _, name := range []string{"sha256sum", "jq"} {
		if err := os.Remove(filepath.Join(env.binDir, name)); err != nil {
			t.Fatal(err)
		}
		env.symlinkHostCommand(t, name)
	}
	env.symlinkHostCommand(t, "wc")
	env.writeCommand(t, "stat", "#!/bin/sh\ncase \"$2\" in %u) echo 0;; %a) echo 700;; esac\n")
	env.writeCommand(t, "sync", "#!/bin/sh\nexit 0\n")
	env.writeCommand(t, "minisign", "#!/bin/sh\ncase \"$*\" in *installed-sha256sums*) [ ! -f \"$FAKE_ROOT/bad-installed-signature\" ] || exit 1;; esac\nexit 0\n")
	env.writeCommand(t, "install", `#!/bin/sh
mode=755; directory=0
while [ "$#" -gt 0 ]; do case "$1" in -d) directory=1; shift;; -o|-g) shift 2;; -m) mode="$2"; shift 2;; *) break;; esac; done
if [ "$directory" = 1 ]; then mkdir -p "$@"; exit; fi
cp "$1" "$2" && chmod "$mode" "$2"
`)
	env.writeCommand(t, "curl", `#!/bin/sh
while [ "$#" -gt 0 ]; do case "$1" in -o) dest="$2"; shift 2;; -*) shift;; *) url="$1"; shift;; esac; done
printf '%s\n' "$url" >> "$FAKE_ROOT/downloads"
[ ! -f "$FAKE_ROOT/broken-transport" ] || exit 22
case "$url" in */v1.30.1/*) cp "$FAKE_RELEASES/v1.30.1/${url##*/}" "$dest";; *) cp "$FAKE_RELEASES/${url##*/}" "$dest";; esac
`)
	env.writeCommand(t, "systemctl", `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_ROOT/events"
case "$1" in
 is-active) case "$*" in *updater*) [ -f "$FAKE_ROOT/updater-active" ];; *) [ -f "$FAKE_ROOT/agent-active" ];; esac;;
 stop) case "$2" in *updater*) rm -f "$FAKE_ROOT/updater-active";; *) rm -f "$FAKE_ROOT/agent-active";; esac;;
 start|restart) case "$2" in *updater*) touch "$FAKE_ROOT/updater-active";; *) touch "$FAKE_ROOT/agent-active";; esac;;
esac
`)
	if err := os.WriteFile(filepath.Join(root, "fail-init"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	runVersion := func(token, requestedVersion string, extra ...string) (string, error) {
		args := []string{env.script, "--server-url", "https://center.example/prefix", "--enrollment-token-stdin", "--version", requestedVersion, "--release-repo", "owner/repo", "--upgrade-setup-stdin", "--reenroll"}
		cmd := exec.Command("/bin/sh", append(args, extra...)...)
		cmd.Env = []string{"PATH=" + env.binDir, "FAKE_ROOT=" + root, "FAKE_RELEASES=" + releases, "FAKE_INSTALLER_MARKERS=" + env.markers}
		cmd.Stdin = strings.NewReader("grant\n" + token + "\n")
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
	run := func(token string) (string, error) { return runVersion(token, version) }
	if output, err := runVersion("expired", version, "--release-source", "center"); err == nil {
		t.Fatalf("expected interrupted helper init: %s", output)
	}
	if _, err := os.Stat(filepath.Join(root, "agent-active")); err != nil {
		t.Fatal("agent did not remain active after helper failure")
	}
	recordPath := filepath.Join(root, "var/lib/houfeng-agent-retrofit/versions")
	record, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(record), digest(agent), strings.Repeat("0", 64), 1),
		strings.Replace(string(record), digest(helper), strings.Repeat("0", 64), 1),
		strings.Replace(string(record), "owner/repo", "other/repo", 1),
		strings.Replace(string(record), "https://center.example/prefix", "https://other.example", 1),
		strings.Replace(string(record), version, "v1.30.9", 1),
	} {
		if err := os.WriteFile(recordPath, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := runVersion("must-not-install", newVersion); err == nil {
			t.Fatalf("invalid preconfig record accepted: %s", output)
		}
		if token, err := os.ReadFile(filepath.Join(root, "etc/houfeng-agent/token")); err != nil || string(token) != "expired" {
			t.Fatalf("invalid record changed token: %q %v", token, err)
		}
		if _, err := os.Stat(filepath.Join(root, "grant")); !os.IsNotExist(err) {
			t.Fatal("invalid record queued grant")
		}
	}
	if err := os.WriteFile(recordPath, record, 0600); err != nil {
		t.Fatal(err)
	}
	agentPath := filepath.Join(root, "usr/local/bin/houfeng-agent")
	for _, installed := range []string{"#!/bin/sh\necho stock-v1.30.0\n", ""} {
		if err := os.Remove(agentPath); err != nil {
			t.Fatal(err)
		}
		if installed != "" {
			mustWriteExecutable(t, agentPath, installed)
		}
		if output, err := runVersion("must-not-install", newVersion); err == nil {
			t.Fatalf("recorded retry accepted a missing or different agent: %s", output)
		}
		if token, err := os.ReadFile(filepath.Join(root, "etc/houfeng-agent/token")); err != nil || string(token) != "expired" {
			t.Fatalf("invalid installed agent changed token: %q %v", token, err)
		}
		mustWriteExecutable(t, agentPath, agent)
	}
	if output, err := runVersion("fresh-token", newVersion, "--release-source", "center"); err != nil {
		t.Fatalf("cross-release preconfig retry failed: %v\n%s", err, output)
	}
	if installed, err := os.ReadFile(filepath.Join(root, "usr/local/bin/houfeng-agent-updater")); err != nil || string(installed) != helper {
		t.Fatalf("preconfig retry changed recorded helper: %q %v", installed, err)
	}
	if state, err := os.ReadFile(filepath.Join(root, "var/lib/houfeng-agent-updater/state.json")); err != nil || string(state) != "partial-state\n" {
		t.Fatalf("preconfig retry changed partial state: %q %v", state, err)
	}
	if output, err := run("another-token"); err != nil {
		t.Fatalf("same helper retry failed: %v\n%s", err, output)
	}
	key, err := os.ReadFile(filepath.Join(root, "etc/houfeng-agent-updater/config.json"))
	if err != nil || string(key) != "{\"center_origin\":\"https://center.example/prefix\",\"host_private_key\":\"original-key\"}\n" {
		t.Fatalf("helper identity changed: %q %v", key, err)
	}
	statePath := filepath.Join(root, "var/lib/houfeng-agent-updater/state.json")
	if err := os.WriteFile(statePath, []byte("retained-attempt-history"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bad-installed-signature"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := runVersion("must-not-install", newVersion); err == nil {
		t.Fatalf("unverified installed release accepted: %s", output)
	}
	if err := os.Remove(filepath.Join(root, "bad-installed-signature")); err != nil {
		t.Fatal(err)
	}
	if output, err := runVersion("new-release-token", newVersion); err != nil {
		t.Fatalf("changed release reenrollment failed: %v\n%s", err, output)
	}
	installedAgent, err := os.ReadFile(filepath.Join(root, "usr/local/bin/houfeng-agent"))
	if err != nil || string(installedAgent) != agent {
		t.Fatalf("changed release replaced installed Agent: %q %v", installedAgent, err)
	}
	key, err = os.ReadFile(filepath.Join(root, "etc/houfeng-agent-updater/config.json"))
	if err != nil || string(key) != "{\"center_origin\":\"https://center.example/prefix\",\"host_private_key\":\"original-key\"}\n" {
		t.Fatalf("changed release replaced helper identity: %q %v", key, err)
	}
	newToken, err := os.ReadFile(filepath.Join(root, "etc/houfeng-agent/token"))
	if err != nil || string(newToken) != "new-release-token" {
		t.Fatalf("changed release did not enroll: %q %v", newToken, err)
	}
	history, err := os.ReadFile(statePath)
	if err != nil || string(history) != "retained-attempt-history" {
		t.Fatalf("changed release replaced attempt history: %q %v", history, err)
	}
	pinned := `{"center_key":"legacy-pin","host_private_key":"original-key"}`
	configPath := filepath.Join(root, "etc/houfeng-agent-updater/config.json")
	if err := os.WriteFile(configPath, []byte(pinned), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("old-attempt-history"), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := run("legacy-token"); err != nil {
		t.Fatalf("pinned helper retry failed: %v\n%s", err, output)
	}
	key, err = os.ReadFile(configPath)
	if err != nil || string(key) != pinned {
		t.Fatalf("pinned helper identity changed: %q %v", key, err)
	}
	history, err = os.ReadFile(statePath)
	if err != nil || string(history) != "old-attempt-history" {
		t.Fatalf("attempt history changed: %q %v", history, err)
	}
	// Existing managed identities and attempt history survive a source change.
	sourcePath := filepath.Join(root, "etc/houfeng-agent-updater/release-source.json")
	if output, err := runVersion("source-token", version, "--release-source", "center"); err != nil {
		t.Fatalf("center migration failed: %v\n%s", err, output)
	}
	if data, err := os.ReadFile(sourcePath); err != nil || string(data) != "{\"mode\":\"center\"}\n" {
		t.Fatalf("center source: %q %v", data, err)
	}
	if data, err := os.ReadFile(statePath); err != nil || string(data) != "old-attempt-history" {
		t.Fatalf("migration changed history: %q %v", data, err)
	}
	if err := os.WriteFile(filepath.Join(root, "broken-transport"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := run("must-not-write"); err == nil {
		t.Fatalf("broken source accepted: %s", output)
	}
	if data, err := os.ReadFile(filepath.Join(root, "etc/houfeng-agent/token")); err != nil || string(data) != "source-token" {
		t.Fatalf("failed download changed credentials: %q %v", data, err)
	}
	if err := os.Remove(filepath.Join(root, "broken-transport")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := run("must-not-write"); err == nil {
		t.Fatalf("invalid source accepted: %s", output)
	}
	if output, err := runVersion("legacy-token", version, "--release-source", "direct"); err != nil {
		t.Fatalf("explicit direct reset failed: %v\n%s", err, output)
	}
	if data, err := os.ReadFile(sourcePath); err != nil || string(data) != "{\"mode\":\"direct\"}\n" {
		t.Fatalf("direct source: %q %v", data, err)
	}
	if downloads, err := os.ReadFile(filepath.Join(root, "downloads")); err != nil || !strings.Contains(string(downloads), "https://center.example/prefix/api/agent/releases/v1.30.0/") || strings.Contains(string(downloads), "source-token") || strings.Contains(string(downloads), "grant") {
		t.Fatalf("unexpected source requests: %q %v", downloads, err)
	}
	if err := os.WriteFile(filepath.Join(root, "pending"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := runVersion("must-not-write", version, "--release-source", "proxy", "--release-proxy", "https://proxy.example/cache"); err == nil {
		t.Fatalf("pending attempt accepted: %s", output)
	}
	if data, err := os.ReadFile(sourcePath); err != nil || string(data) != "{\"mode\":\"direct\"}\n" {
		t.Fatalf("pending attempt changed source: %q %v", data, err)
	}
	token, err := os.ReadFile(filepath.Join(root, "etc/houfeng-agent/token"))
	if err != nil || string(token) != "legacy-token" {
		t.Fatalf("pending attempt changed token: %q %v", token, err)
	}
}

func TestFreshPublicationInterruptedBeforeRecord(t *testing.T) {
	minisign, err := exec.LookPath("minisign")
	if err != nil {
		t.Skip("minisign is required for signed release fixture")
	}
	for _, mode := range []string{"install", "reenroll"} {
		for _, cut := range []string{"before", "after", "before-term", "after-term"} {
			for _, retryVersion := range []string{"v1.30.1", "v1.30.2"} {
				t.Run(mode+"/"+cut+"/retry-"+retryVersion, func(t *testing.T) {
					env := newInstallerRuntimeTestEnv(t)
					root := filepath.Join(env.dir, "root")
					for _, dir := range []string{"usr/local/bin", "var/lib", "etc/houfeng-agent", "etc/systemd/system", "run/systemd/system"} {
						mustMkdir(t, filepath.Join(root, dir))
					}
					stock := "#!/bin/sh\necho stock-v1.30.0\n"
					agentPath := filepath.Join(root, "usr/local/bin/houfeng-agent")
					mustWriteExecutable(t, agentPath, stock)
					tokenPath := filepath.Join(root, "etc/houfeng-agent/token")
					if err := os.WriteFile(tokenPath, []byte("old-session"), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(root, "agent-active"), nil, 0600); err != nil {
						t.Fatal(err)
					}
					helper := `#!/bin/sh
case "$1" in
 check-center-url) exit 0;;
 init) [ -f "$FAKE_ROOT/var/lib/houfeng-agent-retrofit/versions" ] || exit 1
   mkdir -p "$FAKE_ROOT/etc/houfeng-agent-updater" "$FAKE_ROOT/var/lib/houfeng-agent-updater"
   echo '{}' > "$FAKE_ROOT/etc/houfeng-agent-updater/config.json"
   echo history > "$FAKE_ROOT/var/lib/houfeng-agent-updater/state.json";;
 setup) IFS= read -r grant; printf '%s' "$grant" > "$FAKE_ROOT/grant";;
esac
`
					digest := func(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
					releases := filepath.Join(env.dir, "releases")
					publicPath, secretPath := filepath.Join(env.dir, "public.key"), filepath.Join(env.dir, "secret.key")
					if out, err := exec.Command(minisign, "-G", "-W", "-p", publicPath, "-s", secretPath).CombinedOutput(); err != nil {
						t.Fatalf("generate signing key: %v %s", err, out)
					}
					public, err := os.ReadFile(publicPath)
					if err != nil {
						t.Fatal(err)
					}
					lines := strings.Split(strings.TrimSpace(string(public)), "\n")
					if len(lines) != 2 {
						t.Fatalf("unexpected public key: %q", public)
					}
					for _, version := range []string{"v1.30.1", "v1.30.2"} {
						dir := filepath.Join(releases, version)
						mustMkdir(t, dir)
						agent := "#!/bin/sh\necho " + version + "\n"
						asset := "houfeng-agent_" + version + "_linux_amd64"
						updater := "houfeng-agent-updater_" + version + "_linux_amd64"
						metadata := fmt.Sprintf(`{"version":%q,"revision":2,"queue_format":2,"compatibility":1,"min_updater":1,"assets":{"amd64":{"sha256":%q,"size":%d},"arm64":{"sha256":%q,"size":1}}}`, version, digest(agent), len(agent), strings.Repeat("a", 64))
						manifest := fmt.Sprintf("%s  %s\n%s  %s\n%s  houfeng-agent_%s_linux_arm64\n%s  agent-upgrade.json\n", digest(agent), asset, digest(helper), updater, strings.Repeat("a", 64), version, digest(metadata))
						for name, data := range map[string]string{asset: agent, updater: helper, "agent-upgrade.json": metadata, "sha256sums.txt": manifest} {
							if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
								t.Fatal(err)
							}
						}
						path := filepath.Join(dir, "sha256sums.txt")
						if out, err := exec.Command(minisign, "-S", "-s", secretPath, "-m", path, "-x", path+".minisig").CombinedOutput(); err != nil {
							t.Fatalf("sign manifest: %v %s", err, out)
						}
					}
					script := strings.NewReplacer("/usr/local/bin", filepath.Join(root, "usr/local/bin"), "/etc/systemd/system", filepath.Join(root, "etc/systemd/system"), "/etc/houfeng-agent", filepath.Join(root, "etc/houfeng-agent"), "/var/lib", filepath.Join(root, "var/lib"), "/run/systemd/system", filepath.Join(root, "run/systemd/system"), "/run/houfeng-agent-retrofit.lock", filepath.Join(root, "run/installer.lock"), "for detector_dir in /usr/bin /bin;", "for detector_dir in "+env.binDir+";", "RWS4uZTCLx9cUtaBrFBtbPxBmqIcEPiKAcQcAD4M63rnLndpdC/KvYNz", lines[1]).Replace(Script)
					mustWriteExecutable(t, env.script, script)
					for _, name := range []string{"sha256sum", "jq", "mv"} {
						if err := os.Remove(filepath.Join(env.binDir, name)); err != nil {
							t.Fatal(err)
						}
					}
					for _, name := range []string{"sha256sum", "jq", "wc"} {
						env.symlinkHostCommand(t, name)
					}
					if err := os.Symlink(minisign, filepath.Join(env.binDir, "minisign")); err != nil {
						t.Fatal(err)
					}
					env.writeCommand(t, "stat", "#!/bin/sh\ncase \"$2\" in %u) echo 0;; %a) echo 700;; esac\n")
					env.writeCommand(t, "sync", "#!/bin/sh\nexit 0\n")
					env.writeCommand(t, "install", `#!/bin/sh
mode=755; directory=0
while [ "$#" -gt 0 ]; do case "$1" in -d) directory=1; shift;; -o|-g) shift 2;; -m) mode="$2"; shift 2;; *) break;; esac; done
if [ "$directory" = 1 ]; then mkdir -p "$@"; exit; fi
cp "$1" "$2" && chmod "$mode" "$2"
`)
					env.writeCommand(t, "mv", `#!/bin/sh
case "$*" in *"$FAKE_ROOT/usr/local/bin/houfeng-agent")
  if [ -f "$FAKE_ROOT/interrupt" ]; then
    rm "$FAKE_ROOT/interrupt"
    case "$CUT" in
      before) exit 1;;
      before-term) kill -TERM "$PPID"; exit 1;;
    esac
    /bin/mv "$@" || exit 1
    [ "$CUT" != after-term ] || kill -TERM "$PPID"
    exit 1
  fi;;
esac
exec /bin/mv "$@"
`)
					env.writeCommand(t, "curl", `#!/bin/sh
while [ "$#" -gt 0 ]; do case "$1" in -o) dest="$2"; shift 2;; -*) shift;; *) url="$1"; shift;; esac; done
cp "$FAKE_RELEASES/${url#*/releases/download/}" "$dest"
`)
					env.writeCommand(t, "systemctl", `#!/bin/sh
case "$1" in
 is-active) case "$*" in *updater*) [ -f "$FAKE_ROOT/updater-active" ];; *) [ -f "$FAKE_ROOT/agent-active" ];; esac;;
 stop) case "$2" in *updater*) rm -f "$FAKE_ROOT/updater-active";; *) rm -f "$FAKE_ROOT/agent-active";; esac;;
 start|restart) case "$2" in *updater*) touch "$FAKE_ROOT/updater-active";; *) touch "$FAKE_ROOT/agent-active";; esac;;
esac
`)
					run := func(version string) (string, error) {
						args := []string{env.script, "--server-url", "https://center.example/prefix", "--enrollment-token-stdin", "--version", version, "--release-repo", "owner/repo", "--upgrade-setup-stdin"}
						if mode == "reenroll" {
							args = append(args, "--reenroll")
						}
						cmd := exec.Command("/bin/sh", args...)
						cmd.Env = []string{"PATH=" + env.binDir, "FAKE_ROOT=" + root, "FAKE_RELEASES=" + releases, "CUT=" + cut}
						cmd.Stdin = strings.NewReader("grant\nnew-token\n")
						out, err := cmd.CombinedOutput()
						return string(out), err
					}
					if err := os.WriteFile(filepath.Join(root, "interrupt"), nil, 0600); err != nil {
						t.Fatal(err)
					}
					if out, err := run("v1.30.1"); err == nil {
						t.Fatalf("interruption did not fail: %s", out)
					}
					want := stock
					if strings.HasPrefix(cut, "after") {
						want = "#!/bin/sh\necho v1.30.1\n"
					}
					if got, err := os.ReadFile(agentPath); err != nil || string(got) != want {
						t.Fatalf("agent at interruption: %q %v", got, err)
					}
					for _, path := range []string{"var/lib/houfeng-agent-retrofit", "usr/local/bin/houfeng-agent-updater", "etc/houfeng-agent-updater", "var/lib/houfeng-agent-updater", "etc/systemd/system/houfeng-agent-updater.service", "etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf"} {
						if _, err := os.Lstat(filepath.Join(root, path)); !os.IsNotExist(err) {
							t.Fatalf("managed artifact appeared before record: %s (%v)", path, err)
						}
					}
					if got, err := os.ReadFile(tokenPath); err != nil || string(got) != "old-session" {
						t.Fatalf("token changed on interruption: %q %v", got, err)
					}
					if _, err := os.Stat(filepath.Join(root, "agent-active")); err != nil {
						t.Fatal("stopped agent was not restarted")
					}
					if out, err := run(retryVersion); err != nil {
						t.Fatalf("retry failed: %v\n%s", err, out)
					}
					if got, err := os.ReadFile(agentPath); err != nil || string(got) != "#!/bin/sh\necho "+retryVersion+"\n" {
						t.Fatalf("retry agent: %q %v", got, err)
					}
					record, err := os.ReadFile(filepath.Join(root, "var/lib/houfeng-agent-retrofit/versions"))
					if err != nil || !strings.Contains(string(record), "\n"+retryVersion+"\n") {
						t.Fatalf("retry record: %q %v", record, err)
					}
					if got, err := os.ReadFile(tokenPath); err != nil || string(got) != "new-token" {
						t.Fatalf("retry token: %q %v", got, err)
					}
					if got, err := os.ReadFile(filepath.Join(root, "grant")); err != nil || string(got) != "grant" {
						t.Fatalf("setup grant: %q %v", got, err)
					}
				})
			}
		}
	}
}
