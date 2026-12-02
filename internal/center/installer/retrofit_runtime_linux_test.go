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

func TestRetrofitLegacySignedAgent(t *testing.T) {
	for _, scenario := range []string{"success", "old-signature", "old-digest", "duplicate-old", "downgrade", "metadata", "candidate-check", "start-failure"} {
		t.Run(scenario, func(t *testing.T) {
			env := newInstallerRuntimeTestEnv(t)
			root := filepath.Join(env.dir, "root")
			for _, dir := range []string{"usr/local/bin", "var/lib/houfeng-agent", "etc/houfeng-agent", "etc/systemd/system", "run/systemd/system"} {
				mustMkdir(t, filepath.Join(root, dir))
			}
			old := "#!/bin/sh\necho old-agent-must-not-run >&2\nexit 44\n"
			candidate := "#!/bin/sh\n[ \"$1\" = upgrade-local-check ] || exit 44\necho houfeng-upgrade-local-check: ready\n"
			helper := "#!/bin/sh\n[ \"$1\" = init ] && echo host-public-key\nexit 0\n"
			agent := filepath.Join(root, "usr/local/bin/houfeng-agent")
			mustWriteExecutable(t, agent, old)
			for path, contents := range map[string]string{"etc/houfeng-agent/agent.env": "existing config", "etc/houfeng-agent/token": "existing token", "var/lib/houfeng-agent/sync-buffer.json": "existing queue", "etc/systemd/system/houfeng-agent.service": "existing unit"} {
				if err := os.WriteFile(filepath.Join(root, path), []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			newVersion, oldVersion := "v1.30.0", "v1.29.1"
			if scenario == "downgrade" {
				newVersion = "v1.29.0"
			}
			newAsset := "houfeng-agent_" + newVersion + "_linux_amd64"
			oldAsset := "houfeng-agent_" + oldVersion + "_linux_amd64"
			helperAsset := "houfeng-agent-updater_" + newVersion + "_linux_amd64"
			digest := func(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
			metadataDigest := digest(candidate)
			if scenario == "metadata" {
				metadataDigest = strings.Repeat("0", 64)
			}
			metadata := fmt.Sprintf(`{"version":%q,"revision":2,"queue_format":2,"compatibility":1,"min_updater":1,"assets":{"amd64":{"sha256":%q,"size":%d},"arm64":{"sha256":%q,"size":1}}}`, newVersion, metadataDigest, len(candidate), strings.Repeat("a", 64))
			releases := filepath.Join(env.dir, "releases")
			for _, version := range []string{newVersion, oldVersion} {
				mustMkdir(t, filepath.Join(releases, version))
			}
			files := map[string]string{
				newVersion + "/" + newAsset:            candidate,
				newVersion + "/" + helperAsset:         helper,
				newVersion + "/agent-upgrade.json":     metadata,
				newVersion + "/sha256sums.txt":         fmt.Sprintf("%s  %s\n%s  %s\n%s  houfeng-agent_%s_linux_arm64\n%s  agent-upgrade.json\n", digest(candidate), newAsset, digest(helper), helperAsset, strings.Repeat("a", 64), newVersion, digest(metadata)),
				oldVersion + "/sha256sums.txt":         fmt.Sprintf("%s  %s\n", digest(old), oldAsset),
				newVersion + "/sha256sums.txt.minisig": "signature", oldVersion + "/sha256sums.txt.minisig": "signature",
			}
			if scenario == "old-digest" {
				files[oldVersion+"/sha256sums.txt"] = fmt.Sprintf("%s  %s\n", strings.Repeat("0", 64), oldAsset)
			}
			if scenario == "duplicate-old" {
				files[oldVersion+"/sha256sums.txt"] += files[oldVersion+"/sha256sums.txt"]
			}
			for path, value := range files {
				if err := os.WriteFile(filepath.Join(releases, path), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			parentList := "for parent in /usr /usr/local /usr/local/bin /var /var/lib /run;"
			script := strings.NewReplacer(parentList, "for parent in "+filepath.Join(root, "usr")+" "+filepath.Join(root, "usr/local")+" "+filepath.Join(root, "usr/local/bin")+" "+filepath.Join(root, "var")+" "+filepath.Join(root, "var/lib")+" "+filepath.Join(root, "run")+";", "/usr/local/bin", filepath.Join(root, "usr/local/bin"), "/etc/systemd/system", filepath.Join(root, "etc/systemd/system"), "/etc/houfeng-agent", filepath.Join(root, "etc/houfeng-agent"), "/var/lib", filepath.Join(root, "var/lib"), "/run/systemd/system", filepath.Join(root, "run/systemd/system"), "/run/houfeng-agent-retrofit.lock", filepath.Join(root, "run/houfeng-agent-retrofit.lock"), "/proc/${AGENT_PID}/exe", agent, "for detector_dir in /usr/bin /bin;", "for detector_dir in "+env.binDir+";").Replace(Script)
			script = strings.ReplaceAll(script, "/proc/${NEW_PID}/exe", agent)
			mustWriteExecutable(t, env.script, script)
			for _, name := range []string{"sha256sum", "jq"} {
				if err := os.Remove(filepath.Join(env.binDir, name)); err != nil {
					t.Fatal(err)
				}
				env.symlinkHostCommand(t, name)
			}
			env.symlinkHostCommand(t, "wc")
			env.writeCommand(t, "stat", "#!/bin/sh\ncase \"$2\" in %u) echo 0;; %a) echo 755;; %d:%i) echo 1:1;; esac\n")
			env.writeCommand(t, "sync", "#!/bin/sh\nexit 0\n")
			env.writeCommand(t, "install", `#!/bin/sh
mode=755; directory=0
while [ "$#" -gt 0 ]; do case "$1" in -d) directory=1; shift;; -o|-g) shift 2;; -m) mode="$2"; shift 2;; *) break;; esac; done
if [ "$directory" = 1 ]; then mkdir -p "$@"; exit; fi
cp "$1" "$2" && chmod "$mode" "$2"
`)
			env.writeCommand(t, "minisign", `#!/bin/sh
case "$*" in *old-sha256sums* ) [ "$FAKE_SCENARIO" != old-signature ] || exit 1;; esac
exit 0
`)
			env.writeCommand(t, "curl", `#!/bin/sh
url=""; dest=""
while [ "$#" -gt 0 ]; do case "$1" in -o) dest="$2"; shift 2;; -*) shift;; *) url="$1"; shift;; esac; done
path="${url#*/releases/download/}"
cp "$FAKE_RELEASES/$path" "$dest"
`)
			env.writeCommand(t, "systemd-run", `#!/bin/sh
printf '%s\n' candidate-check >> "$FAKE_EVENTS"
case " $* " in *' --uid=houfeng-agent '* ) ;; *) exit 1;; esac
[ "$FAKE_SCENARIO" != candidate-check ] || exit 1
for arg in "$@"; do case "$arg" in */.houfeng-agent-candidate.*) candidate="$arg";; esac; done
"$candidate" upgrade-local-check
`)
			env.writeCommand(t, "systemctl", `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_EVENTS"
case "$1" in
 show) echo 123;;
 is-active) case "$*" in *houfeng-agent-updater*) [ -f "$FAKE_UPDATER_ACTIVE" ];; *) [ -f "$FAKE_AGENT_ACTIVE" ];; esac;;
 stop) case "$2" in houfeng-agent) rm -f "$FAKE_AGENT_ACTIVE";; *) rm -f "$FAKE_UPDATER_ACTIVE";; esac;;
 start) case "$2" in houfeng-agent) if [ "$FAKE_SCENARIO" = start-failure ] && [ ! -f "$FAKE_FAILED" ]; then touch "$FAKE_FAILED"; exit 1; fi; touch "$FAKE_AGENT_ACTIVE";; *) touch "$FAKE_UPDATER_ACTIVE";; esac;;
esac
`)
			active := filepath.Join(env.dir, "agent-active")
			if err := os.WriteFile(active, nil, 0600); err != nil {
				t.Fatal(err)
			}
			events := filepath.Join(env.dir, "events")
			cmd := exec.Command("/bin/sh", env.script, "--version", newVersion, "--upgrade-from-version", oldVersion, "--enable-online-upgrades-existing", "--upgrade-center-key", "test-key", "--release-repo", "owner/repo")
			cmd.Env = []string{"PATH=" + env.binDir, "FAKE_INSTALLER_MARKERS=" + env.markers, "FAKE_RELEASES=" + releases, "FAKE_SCENARIO=" + scenario, "FAKE_EVENTS=" + events, "FAKE_AGENT_ACTIVE=" + active, "FAKE_UPDATER_ACTIVE=" + filepath.Join(env.dir, "updater-active"), "FAKE_FAILED=" + filepath.Join(env.dir, "failed")}
			output, err := cmd.CombinedOutput()
			if scenario == "success" && err != nil {
				t.Fatalf("retrofit failed: %v\n%s", err, output)
			}
			if scenario != "success" && err == nil {
				t.Fatalf("unsafe scenario succeeded: %s", output)
			}
			got, err := os.ReadFile(agent)
			if err != nil {
				t.Fatal(err)
			}
			want := old
			if scenario == "success" {
				want = candidate
			}
			if string(got) != want {
				t.Fatalf("installed agent not restored/published: %q\n%s", got, output)
			}
			for path, want := range map[string]string{"etc/houfeng-agent/agent.env": "existing config", "etc/houfeng-agent/token": "existing token", "var/lib/houfeng-agent/sync-buffer.json": "existing queue", "etc/systemd/system/houfeng-agent.service": "existing unit"} {
				got, err := os.ReadFile(filepath.Join(root, path))
				if err != nil || string(got) != want {
					t.Fatalf("%s changed: %q %v", path, got, err)
				}
			}
			log, _ := os.ReadFile(events)
			if scenario == "success" || scenario == "start-failure" {
				check, stop := strings.Index(string(log), "candidate-check"), strings.Index(string(log), "stop houfeng-agent\n")
				if check < 0 || stop < check {
					t.Fatalf("candidate check did not precede stop: %s", log)
				}
				backup, err := os.ReadFile(filepath.Join(root, "var/lib/houfeng-agent-retrofit/previous-agent"))
				if err != nil || string(backup) != old {
					t.Fatalf("verified previous image missing: %v", err)
				}
			} else if strings.Contains(string(log), "stop houfeng-agent\n") {
				t.Fatalf("failed preflight stopped agent: %s", log)
			}
		})
	}
}
