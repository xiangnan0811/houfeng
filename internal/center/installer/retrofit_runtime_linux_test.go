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
	for _, scenario := range []string{"source-center", "source-proxy", "source-proxy-separate", "source-broken", "interrupted-source-old-helper", "success", "same-version-start-delay", "same-version-start-wrong", "same-version-start-wrong-inode", "same-version-start-unstable", "same-version-start-inactive", "separate-updater", "updater-digest", "managed-match", "wrong-host", "wrong-session", "wrong-producer", "resume-match", "resume-wrong", "interrupted-source", "interrupted-source-delay", "interrupted-source-budget", "interrupted-target", "interrupted-target-delay", "interrupted-target-wrong", "interrupted-target-init-exit", "interrupted-target-init-wrong", "interrupted-target-init-wrong-dropin", "interrupted-target-init-valid", "interrupted-target-init-exit-dropin", "interrupted-helper", "interrupted-helper-legacy", "interrupted-state", "regenerated-target", "regenerated-helper", "regenerated-tampered", "regenerated-later", "regenerated-later-source", "regenerated-later-independent", "regenerated-later-real", "regenerated-later-real-bad-signature", "regenerated-later-real-bad-bytes", "regenerated-later-bad-helper", "regenerated-later-bad-source", "regenerated-later-bad-target", "regenerated-later-bad-repo", "bad-backup", "old-signature", "old-digest", "duplicate-old", "downgrade", "metadata", "candidate-check", "start-failure"} {
		t.Run(scenario, func(t *testing.T) {
			env := newInstallerRuntimeTestEnv(t)
			realSignatures := strings.HasPrefix(scenario, "regenerated-later-real")
			minisignPath := ""
			if realSignatures {
				var err error
				minisignPath, err = exec.LookPath("minisign")
				if err != nil {
					t.Skip("minisign is required for signed release fixture")
				}
			}
			root := filepath.Join(env.dir, "root")
			for _, dir := range []string{"usr/local/bin", "var/lib/houfeng-agent", "etc/houfeng-agent", "etc/systemd/system", "run/systemd/system"} {
				mustMkdir(t, filepath.Join(root, dir))
			}
			old := "#!/bin/sh\necho old-agent-must-not-run >&2\nexit 44\n"
			candidate := "#!/bin/sh\ncase \"$1\" in upgrade-local-check) echo houfeng-upgrade-local-check: ready;; upgrade-local-authority) case \"$FAKE_SCENARIO\" in wrong-host|resume-wrong) id=mi_other;; *) id=mi_selected;; esac; printf '{\"instance_id\":\"%s\",\"session_id\":\"session\",\"producer_id\":\"producer\"}\\n' \"$id\";; *) exit 44;; esac\n"
			if scenario == "separate-updater" || scenario == "source-proxy-separate" || scenario == "updater-digest" || strings.HasPrefix(scenario, "resume-") || strings.HasPrefix(scenario, "same-version-") {
				old = candidate
			}
			helper := `#!/bin/sh
case "$1" in
  release-source-capable) [ "$FAKE_SCENARIO" != interrupted-source-old-helper ] || exit 1;;
  init)
    mkdir -p "$FAKE_ROOT/etc/houfeng-agent-updater"
    touch "$FAKE_INIT"
    case "$FAKE_SCENARIO" in
      interrupted-target-init-exit|interrupted-target-init-exit-dropin) rm -f "$FAKE_AGENT_ACTIVE";;
      interrupted-target-init-wrong|interrupted-target-init-wrong-dropin) ln -sfn "$FAKE_WRONG_EXE" "$FAKE_PROCESS_EXE"; touch "$FAKE_REPLACED";;
      interrupted-target-init-valid) touch "$FAKE_REPLACED";;
    esac
    echo host-public-key;;
  setup) IFS= read -r grant; printf '%s' "$grant" > "$FAKE_SETUP";;
esac
exit 0
`
			agent := filepath.Join(root, "usr/local/bin/houfeng-agent")
			mustWriteExecutable(t, agent, old)
			if strings.HasPrefix(scenario, "resume-") {
				mustMkdir(t, filepath.Join(root, "etc/houfeng-agent-updater"))
				mustMkdir(t, filepath.Join(root, "etc/systemd/system/houfeng-agent.service.d"))
				for _, path := range []string{"etc/houfeng-agent-updater/config.json", "etc/systemd/system/houfeng-agent-updater.service", "etc/systemd/system/houfeng-agent-updater-recover.service", "etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf"} {
					if err := os.WriteFile(filepath.Join(root, path), []byte("existing"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(root, "etc/houfeng-agent-updater/config.json"), []byte(`{"center_origin":"https://center"}`), 0600); err != nil {
					t.Fatal(err)
				}
				mustWriteExecutable(t, filepath.Join(root, "usr/local/bin/houfeng-agent-updater"), helper)
			}
			if strings.HasSuffix(scenario, "-dropin") {
				dropin := filepath.Join(root, "etc/systemd/system/houfeng-agent.service.d")
				mustMkdir(t, dropin)
				if err := os.WriteFile(filepath.Join(dropin, "online-upgrade.conf"), []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for path, contents := range map[string]string{"etc/houfeng-agent/agent.env": "existing config", "etc/houfeng-agent/token": "existing token", "var/lib/houfeng-agent/sync-buffer.json": "existing queue", "etc/systemd/system/houfeng-agent.service": "existing unit"} {
				if err := os.WriteFile(filepath.Join(root, path), []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(scenario, "source-") || scenario == "interrupted-source-old-helper" {
				if err := os.WriteFile(filepath.Join(root, "etc/houfeng-agent/agent.env"), []byte("HOUFENG_AGENT_SERVER_URL=https://center.example/prefix\n"), 0600); err != nil {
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
			if scenario == "regenerated-later-independent" || realSignatures {
				updaterVersion := "v1.30.1"
				updaterAsset := "houfeng-agent-updater_" + updaterVersion + "_linux_amd64"
				mustMkdir(t, filepath.Join(releases, updaterVersion))
				helper += "# independently released helper\n"
				files[updaterVersion+"/"+updaterAsset] = helper
				files[updaterVersion+"/sha256sums.txt"] = fmt.Sprintf("%s  %s\n", digest(helper), updaterAsset)
				files[updaterVersion+"/sha256sums.txt.minisig"] = "signature"
			}
			if scenario == "separate-updater" || scenario == "source-proxy-separate" || scenario == "updater-digest" {
				updaterVersion := "v1.30.1"
				updaterAsset := "houfeng-agent-updater_" + updaterVersion + "_linux_amd64"
				mustMkdir(t, filepath.Join(releases, updaterVersion))
				files[updaterVersion+"/"+updaterAsset] = helper
				updaterDigest := digest(helper)
				if scenario == "updater-digest" {
					updaterDigest = strings.Repeat("0", 64)
				}
				files[updaterVersion+"/sha256sums.txt"] = fmt.Sprintf("%s  %s\n", updaterDigest, updaterAsset)
				files[updaterVersion+"/sha256sums.txt.minisig"] = "signature"
			}
			if strings.HasPrefix(scenario, "interrupted-") || strings.HasPrefix(scenario, "regenerated-") || scenario == "bad-backup" {
				backup := filepath.Join(root, "var/lib/houfeng-agent-retrofit")
				mustMkdir(t, backup)
				mustWriteExecutable(t, filepath.Join(backup, "previous-agent"), old)
				versions := fmt.Sprintf("%s\n%s\n%s\n%s\n", oldVersion, digest(old), newVersion, digest(candidate))
				if scenario == "interrupted-helper" || scenario == "interrupted-state" || scenario == "interrupted-source-old-helper" || strings.HasPrefix(scenario, "regenerated-") {
					versions = fmt.Sprintf("%s\n%s\n%s\n%s\nowner/repo\n%s\nmi_selected\nsession\nproducer\n", oldVersion, digest(old), newVersion, digest(candidate), digest(helper))
					if scenario == "regenerated-later-independent" || realSignatures {
						versions += "v1.30.1\n"
					}
					if scenario == "regenerated-later-bad-helper" {
						versions = strings.Replace(versions, digest(helper), strings.Repeat("0", 64), 1)
					}
					if scenario == "regenerated-later-bad-source" {
						versions = strings.Replace(versions, digest(old), strings.Repeat("0", 64), 1)
					}
					if scenario == "regenerated-later-bad-target" {
						versions = strings.Replace(versions, digest(candidate), strings.Repeat("0", 64), 1)
					}
					if scenario == "regenerated-later-bad-repo" {
						versions = strings.Replace(versions, "owner/repo", "other/repo", 1)
					}
					if scenario == "interrupted-helper" || scenario == "interrupted-state" || scenario == "regenerated-helper" || (strings.HasPrefix(scenario, "regenerated-later") && scenario != "regenerated-later-source") {
						mustWriteExecutable(t, filepath.Join(root, "usr/local/bin/houfeng-agent-updater"), helper)
					}
					if scenario != "regenerated-later-source" && scenario != "interrupted-source-old-helper" {
						mustWriteExecutable(t, agent, candidate)
					}
					if scenario == "interrupted-state" {
						mustMkdir(t, filepath.Join(root, "var/lib/houfeng-agent-updater"))
					}
					if strings.HasPrefix(scenario, "regenerated-later") && scenario != "regenerated-later-source" {
						mustMkdir(t, filepath.Join(root, "var/lib/houfeng-agent-updater"))
						if err := os.WriteFile(filepath.Join(root, "var/lib/houfeng-agent-updater/state.json"), []byte("retained"), 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
				if scenario == "interrupted-helper-legacy" {
					mustWriteExecutable(t, filepath.Join(root, "usr/local/bin/houfeng-agent-updater"), helper)
					mustWriteExecutable(t, agent, candidate)
				}
				if scenario == "regenerated-tampered" {
					versions = strings.Replace(versions, "mi_selected", "mi_other", 1)
				}
				if scenario == "bad-backup" {
					versions = "invalid\n"
				}
				if err := os.WriteFile(filepath.Join(backup, "versions"), []byte(versions), 0600); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(scenario, "interrupted-target") {
					mustWriteExecutable(t, agent, candidate)
				}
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
			publicKey := ""
			if realSignatures {
				publicPath, secretPath := filepath.Join(env.dir, "public.key"), filepath.Join(env.dir, "secret.key")
				if output, err := exec.Command(minisignPath, "-G", "-W", "-p", publicPath, "-s", secretPath).CombinedOutput(); err != nil {
					t.Fatalf("generate signing key: %v %s", err, output)
				}
				key, err := os.ReadFile(publicPath)
				if err != nil {
					t.Fatal(err)
				}
				lines := strings.Split(strings.TrimSpace(string(key)), "\n")
				if len(lines) != 2 {
					t.Fatalf("unexpected minisign public key: %q", key)
				}
				publicKey = lines[1]
				for _, version := range []string{oldVersion, newVersion, "v1.30.1"} {
					manifest := filepath.Join(releases, version, "sha256sums.txt")
					if output, err := exec.Command(minisignPath, "-S", "-s", secretPath, "-m", manifest, "-x", manifest+".minisig").CombinedOutput(); err != nil {
						t.Fatalf("sign manifest: %v %s", err, output)
					}
				}
				if scenario == "regenerated-later-real-bad-signature" {
					if err := os.WriteFile(filepath.Join(releases, "v1.30.1", "sha256sums.txt.minisig"), []byte("bad signature\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if scenario == "regenerated-later-real-bad-bytes" {
					if err := os.WriteFile(filepath.Join(releases, "v1.30.1", "houfeng-agent-updater_v1.30.1_linux_amd64"), []byte("tampered"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			parentList := "for parent in /usr /usr/local /usr/local/bin /var /var/lib /run;"
			script := strings.NewReplacer(parentList, "for parent in "+filepath.Join(root, "usr")+" "+filepath.Join(root, "usr/local")+" "+filepath.Join(root, "usr/local/bin")+" "+filepath.Join(root, "var")+" "+filepath.Join(root, "var/lib")+" "+filepath.Join(root, "run")+";", "/usr/local/bin", filepath.Join(root, "usr/local/bin"), "/etc/systemd/system", filepath.Join(root, "etc/systemd/system"), "/etc/houfeng-agent", filepath.Join(root, "etc/houfeng-agent"), "/var/lib", filepath.Join(root, "var/lib"), "/run/systemd/system", filepath.Join(root, "run/systemd/system"), "/run/houfeng-agent-retrofit.lock", filepath.Join(root, "run/houfeng-agent-retrofit.lock"), "for detector_dir in /usr/bin /bin;", "for detector_dir in "+env.binDir+";").Replace(Script)
			processExe := filepath.Join(env.dir, "process-exe")
			wrongExe := filepath.Join(env.dir, "wrong-exe")
			wrongContents := "#!/bin/sh\nexit 99\n"
			if scenario == "same-version-start-wrong-inode" {
				wrongContents = candidate
			}
			mustWriteExecutable(t, wrongExe, wrongContents)
			initialExe := agent
			if scenario == "interrupted-target-delay" || scenario == "interrupted-target-wrong" || scenario == "interrupted-source-delay" || scenario == "interrupted-source-budget" {
				initialExe = wrongExe
			}
			if err := os.Symlink(initialExe, processExe); err != nil {
				t.Fatal(err)
			}
			timingScenario := strings.HasPrefix(scenario, "same-version-start-") || strings.HasPrefix(scenario, "interrupted-target") || scenario == "interrupted-source-delay" || scenario == "interrupted-source-budget"
			script = strings.ReplaceAll(script, "/proc/${NEW_PID}/exe", processExe)
			if realSignatures {
				script = strings.ReplaceAll(script, "RWS4uZTCLx9cUtaBrFBtbPxBmqIcEPiKAcQcAD4M63rnLndpdC/KvYNz", publicKey)
			}
			mustWriteExecutable(t, env.script, script)
			for _, name := range []string{"sha256sum", "jq"} {
				if err := os.Remove(filepath.Join(env.binDir, name)); err != nil {
					t.Fatal(err)
				}
				env.symlinkHostCommand(t, name)
			}
			env.symlinkHostCommand(t, "wc")
			realStat, err := exec.LookPath("stat")
			if err != nil {
				t.Fatal(err)
			}
			env.writeCommand(t, "stat", "#!/bin/sh\ncase \"$2\" in %u) echo 0;; %a) echo 755;; %d:%i) exec \"$FAKE_REAL_STAT\" \"$@\";; esac\n")
			env.symlinkHostCommand(t, "ln")
			env.writeCommand(t, "sleep", `#!/bin/sh
[ "$*" = 1 ] || exit 1
printf 'sleep\n' >> "$FAKE_SLEEPS"
if [ "$FAKE_SCENARIO" = interrupted-source-budget ]; then
  if [ -f "$FAKE_TARGET_STARTED" ]; then printf 'waiting-target\n' >> "$FAKE_EVENTS"; else printf 'waiting-source\n' >> "$FAKE_EVENTS"; fi
fi
case "$FAKE_SCENARIO" in
  same-version-start-delay|interrupted-target-delay)
    if [ "$(wc -l < "$FAKE_SLEEPS")" -eq 2 ]; then ln -sfn "$FAKE_AGENT" "$FAKE_PROCESS_EXE"; fi;;
  interrupted-source-delay)
    if [ "$(wc -l < "$FAKE_SLEEPS")" -eq 2 ]; then ln -sfn "$FAKE_AGENT" "$FAKE_PROCESS_EXE"; fi;;
  interrupted-source-budget)
    if [ "$(wc -l < "$FAKE_SLEEPS")" -eq 20 ]; then ln -sfn "$FAKE_AGENT" "$FAKE_PROCESS_EXE"; fi;;
esac
`)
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
			if realSignatures {
				if err := os.Remove(filepath.Join(env.binDir, "minisign")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(minisignPath, filepath.Join(env.binDir, "minisign")); err != nil {
					t.Fatal(err)
				}
			}
			env.writeCommand(t, "curl", `#!/bin/sh
url=""; dest=""
while [ "$#" -gt 0 ]; do case "$1" in -o) dest="$2"; shift 2;; -*) shift;; *) url="$1"; shift;; esac; done
printf '%s\n' "$url" >> "$FAKE_ROOT/downloads"
[ "$FAKE_SCENARIO" != source-broken ] || exit 22
case "$url" in
  https://center.example/prefix/api/agent/releases/*) path="${url#*/api/agent/releases/}";;
  *) path="${url#*/releases/download/}";;
esac
cp "$FAKE_RELEASES/$path" "$dest"
`)
			env.writeCommand(t, "systemd-run", `#!/bin/sh
printf '%s\n' candidate-check >> "$FAKE_EVENTS"
case " $* " in *' --uid=houfeng-agent '* ) ;; *) exit 1;; esac
[ "$FAKE_SCENARIO" != candidate-check ] || exit 1
for arg in "$@"; do case "$arg" in */.houfeng-agent-candidate.*) candidate="$arg";; esac; mode="$arg"; done
"$candidate" "$mode"
`)
			env.writeCommand(t, "systemctl", `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_EVENTS"
case "$1" in
 show) pid=123
       [ ! -f "$FAKE_REPLACED" ] || pid=124
       case " $* " in
         *' --value '*) echo "$pid";;
         *) state=inactive
            [ -f "$FAKE_AGENT_ACTIVE" ] && state=active
            if [ "$FAKE_SCENARIO" = same-version-start-unstable ] && [ -f "$FAKE_TARGET_STARTED" ]; then pid=124; fi
            if [ "$FAKE_SCENARIO" = same-version-start-inactive ] && [ -f "$FAKE_TARGET_STARTED" ]; then state=inactive; fi
            printf 'ActiveState=%s\nMainPID=%s\n' "$state" "$pid";;
       esac;;
 is-active) case "$*" in *houfeng-agent-updater*) [ -f "$FAKE_UPDATER_ACTIVE" ];; *) [ -f "$FAKE_AGENT_ACTIVE" ] && { [ "$FAKE_SCENARIO" != same-version-start-inactive ] || [ ! -f "$FAKE_TARGET_STARTED" ]; };; esac;;
 stop) case "$2" in houfeng-agent) rm -f "$FAKE_AGENT_ACTIVE"; touch "$FAKE_CUTOVER";; *) rm -f "$FAKE_UPDATER_ACTIVE";; esac;;
 start) case "$2" in houfeng-agent)
          if [ "$FAKE_SCENARIO" = start-failure ] && [ ! -f "$FAKE_FAILED" ]; then touch "$FAKE_FAILED"; exit 1; fi
          touch "$FAKE_AGENT_ACTIVE"
          if [ "$FAKE_SCENARIO" = interrupted-target-init-exit-dropin ]; then touch "$FAKE_REPLACED"; fi
          if [ -f "$FAKE_CUTOVER" ]; then
            touch "$FAKE_TARGET_STARTED"
            case "$FAKE_SCENARIO" in same-version-start-delay|same-version-start-wrong|same-version-start-wrong-inode|interrupted-source-budget) ln -sfn "$FAKE_WRONG_EXE" "$FAKE_PROCESS_EXE";; esac
          fi;;
        *) touch "$FAKE_UPDATER_ACTIVE";; esac;;
esac
`)
			active := filepath.Join(env.dir, "agent-active")
			if scenario != "interrupted-source-delay" && scenario != "interrupted-source-budget" && scenario != "interrupted-target-delay" {
				if err := os.WriteFile(active, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			events := filepath.Join(env.dir, "events")
			args := []string{env.script, "--version", newVersion, "--upgrade-from-version", oldVersion, "--enable-online-upgrades-existing", "--upgrade-center-key", "test-key", "--release-repo", "owner/repo"}
			if scenario == "separate-updater" || scenario == "source-proxy-separate" || scenario == "updater-digest" {
				args = []string{env.script, "--version", newVersion, "--upgrade-updater-version", "v1.30.1", "--enable-online-upgrades-existing", "--upgrade-center-key", "test-key", "--release-repo", "owner/repo"}
			}
			if strings.HasPrefix(scenario, "interrupted-") || strings.HasPrefix(scenario, "regenerated-") || scenario == "bad-backup" || scenario == "managed-match" || scenario == "wrong-host" || scenario == "wrong-session" || scenario == "wrong-producer" {
				args = []string{env.script, "--version", newVersion, "--upgrade-from-version", oldVersion, "--enable-online-upgrades-existing", "--upgrade-setup-stdin", "--upgrade-expected-instance", "mi_selected", "--upgrade-expected-session", "session", "--upgrade-expected-producer", "producer", "--release-repo", "owner/repo"}
			}
			if strings.HasPrefix(scenario, "resume-") || strings.HasPrefix(scenario, "regenerated-") || strings.HasPrefix(scenario, "same-version-") {
				args = []string{env.script, "--version", newVersion, "--enable-online-upgrades-existing", "--upgrade-setup-stdin", "--upgrade-expected-instance", "mi_selected", "--upgrade-expected-session", "session", "--upgrade-expected-producer", "producer", "--release-repo", "owner/repo"}
			}
			if strings.HasPrefix(scenario, "regenerated-later") {
				if scenario == "regenerated-later-source" {
					args[2] = "v1.31.0"
					args = append(args, "--upgrade-from-version", oldVersion)
				} else {
					args = append(args, "--upgrade-updater-version", "v1.31.0")
				}
			}
			if strings.HasPrefix(scenario, "source-") || scenario == "interrupted-source-old-helper" {
				if strings.HasPrefix(scenario, "source-proxy") {
					args = append(args, "--release-source", "proxy", "--release-proxy", "https://proxy.example/cache/")
				} else {
					args = append(args, "--release-source", "center")
				}
			}
			if scenario == "wrong-session" {
				for i := range args {
					if args[i] == "session" {
						args[i] = "different-session"
					}
				}
			}
			if scenario == "wrong-producer" {
				for i := range args {
					if args[i] == "producer" {
						args[i] = "different-producer"
					}
				}
			}
			cmd := exec.Command("/bin/sh", args...)
			cmd.Stdin = strings.NewReader("secret-grant\n")
			sleeps := filepath.Join(env.dir, "sleeps")
			cmd.Env = []string{"PATH=" + env.binDir, "FAKE_ROOT=" + root, "FAKE_INSTALLER_MARKERS=" + env.markers, "FAKE_RELEASES=" + releases, "FAKE_SCENARIO=" + scenario, "FAKE_EVENTS=" + events, "FAKE_AGENT_ACTIVE=" + active, "FAKE_UPDATER_ACTIVE=" + filepath.Join(env.dir, "updater-active"), "FAKE_FAILED=" + filepath.Join(env.dir, "failed"), "FAKE_SETUP=" + filepath.Join(env.dir, "setup"), "FAKE_REAL_STAT=" + realStat, "FAKE_SLEEPS=" + sleeps, "FAKE_AGENT=" + agent, "FAKE_PROCESS_EXE=" + processExe, "FAKE_WRONG_EXE=" + wrongExe, "FAKE_TARGET_STARTED=" + filepath.Join(env.dir, "target-started"), "FAKE_CUTOVER=" + filepath.Join(env.dir, "cutover"), "FAKE_REPLACED=" + filepath.Join(env.dir, "replaced"), "FAKE_INIT=" + filepath.Join(env.dir, "init")}
			output, err := cmd.CombinedOutput()
			initFailure := scenario == "interrupted-target-init-exit" || scenario == "interrupted-target-init-wrong" || scenario == "interrupted-target-init-wrong-dropin"
			success := scenario == "success" || scenario == "same-version-start-delay" || scenario == "separate-updater" || scenario == "managed-match" || scenario == "resume-match" || (strings.HasPrefix(scenario, "interrupted-") && scenario != "interrupted-target-wrong" && scenario != "interrupted-source-budget" && !initFailure) || scenario == "regenerated-target" || scenario == "regenerated-helper" || scenario == "regenerated-later" || scenario == "regenerated-later-source" || scenario == "regenerated-later-independent" || scenario == "regenerated-later-real"
			if strings.HasPrefix(scenario, "interrupted-target-init-") {
				if _, err := os.Stat(filepath.Join(env.dir, "init")); err != nil {
					t.Fatalf("updater initialization was not reached: %v\n%s", err, output)
				}
			}
			if scenario == "source-center" || strings.HasPrefix(scenario, "source-proxy") {
				success = true
			}
			if success && err != nil {
				t.Fatalf("retrofit failed: %v\n%s", err, output)
			}
			if !success && err == nil {
				t.Fatalf("unsafe scenario succeeded: %s", output)
			}
			got, err := os.ReadFile(agent)
			if err != nil {
				t.Fatal(err)
			}
			want := old
			if success || strings.HasPrefix(scenario, "regenerated-") || scenario == "interrupted-target-wrong" || initFailure {
				want = candidate
			}
			if string(got) != want {
				t.Fatalf("installed agent not restored/published: %q\n%s", got, output)
			}
			existingEnv := "existing config"
			if strings.HasPrefix(scenario, "source-") || scenario == "interrupted-source-old-helper" {
				existingEnv = "HOUFENG_AGENT_SERVER_URL=https://center.example/prefix\n"
			}
			for path, want := range map[string]string{"etc/houfeng-agent/agent.env": existingEnv, "etc/houfeng-agent/token": "existing token", "var/lib/houfeng-agent/sync-buffer.json": "existing queue", "etc/systemd/system/houfeng-agent.service": "existing unit"} {
				got, err := os.ReadFile(filepath.Join(root, path))
				if err != nil || string(got) != want {
					t.Fatalf("%s changed: %q %v", path, got, err)
				}
			}
			log, _ := os.ReadFile(events)
			if scenario == "success" || scenario == "source-center" || strings.HasPrefix(scenario, "source-proxy") || strings.HasPrefix(scenario, "same-version-start-") || scenario == "separate-updater" || scenario == "managed-match" || strings.HasPrefix(scenario, "interrupted-source") || scenario == "regenerated-later-source" || scenario == "start-failure" {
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
			if (strings.HasPrefix(scenario, "interrupted-") && success) || scenario == "same-version-start-delay" || scenario == "managed-match" || scenario == "resume-match" || scenario == "regenerated-target" || scenario == "regenerated-helper" || scenario == "regenerated-later" || scenario == "regenerated-later-source" || scenario == "regenerated-later-independent" || scenario == "regenerated-later-real" {
				grant, err := os.ReadFile(filepath.Join(env.dir, "setup"))
				if err != nil || string(grant) != "secret-grant" || strings.Contains(string(output), "secret-grant") {
					t.Fatalf("setup grant delivery failed: %v", err)
				}
			}
			if strings.HasPrefix(scenario, "interrupted-target") {
				starts := strings.Count(string(log), "start houfeng-agent\n")
				wantStarts := 0
				if scenario == "interrupted-target-delay" || scenario == "interrupted-target-init-exit-dropin" {
					wantStarts = 1
				}
				if starts != wantStarts {
					t.Fatalf("recovered target started %d times, want %d: %s", starts, wantStarts, log)
				}
			}
			if timingScenario {
				sleepLog, _ := os.ReadFile(sleeps)
				wantSleeps := 29
				if scenario == "interrupted-target" || scenario == "interrupted-target-wrong" || strings.HasPrefix(scenario, "interrupted-target-init-") {
					wantSleeps = 0
				} else if success {
					wantSleeps = 2
				}
				if got := strings.Count(string(sleepLog), "sleep\n"); got != wantSleeps {
					t.Fatalf("startup verification slept %d times, want %d: %s", got, wantSleeps, output)
				}
				if !success {
					if _, err := os.Stat(filepath.Join(env.dir, "setup")); !os.IsNotExist(err) {
						t.Fatal("unverified process received setup grant")
					}
					if strings.HasPrefix(scenario, "same-version-") || scenario == "interrupted-source-budget" {
						wantStarts := 2
						if scenario == "interrupted-source-budget" {
							wantStarts = 3
						}
						if strings.Count(string(log), "stop houfeng-agent\n") != 2 || strings.Count(string(log), "start houfeng-agent\n") != wantStarts {
							t.Fatalf("failed startup did not stop candidate and restart rollback: %s", log)
						}
						if _, err := os.Stat(active); err != nil {
							t.Fatalf("rollback did not restart service: %v", err)
						}
					}
					if scenario == "interrupted-source-budget" && (strings.Count(string(log), "waiting-source\n") != 20 || strings.Count(string(log), "waiting-target\n") != 9) {
						t.Fatalf("wait budget was not shared between source and target: %s", log)
					}
				}
			}
			if scenario == "regenerated-target" || scenario == "regenerated-helper" {
				backup, err := os.ReadFile(filepath.Join(root, "var/lib/houfeng-agent-retrofit/previous-agent"))
				if err != nil || string(backup) != old {
					t.Fatalf("original rollback image changed: %v", err)
				}
			}
			if strings.HasPrefix(scenario, "regenerated-later") {
				backup, err := os.ReadFile(filepath.Join(root, "var/lib/houfeng-agent-retrofit/previous-agent"))
				if err != nil || string(backup) != old {
					t.Fatalf("rollback image changed: %v", err)
				}
				if scenario != "regenerated-later-source" {
					state, err := os.ReadFile(filepath.Join(root, "var/lib/houfeng-agent-updater/state.json"))
					if err != nil || string(state) != "retained" {
						t.Fatalf("updater state changed: %q %v", state, err)
					}
				}
				if !success {
					if _, err := os.Stat(filepath.Join(env.dir, "setup")); !os.IsNotExist(err) {
						t.Fatal("invalid record queued grant")
					}
				}
			}
			if scenario == "interrupted-source-old-helper" {
				if !strings.Contains(string(output), "prepare online upgrades again") {
					t.Fatalf("missing legacy helper notice: %s", output)
				}
				if _, err := os.Stat(filepath.Join(root, "etc/houfeng-agent-updater/release-source.json")); !os.IsNotExist(err) {
					t.Fatalf("old helper received source configuration: %v", err)
				}
			}
			if strings.HasPrefix(scenario, "source-") {
				downloads, _ := os.ReadFile(filepath.Join(root, "downloads"))
				prefix := "https://center.example/prefix/api/agent/releases/"
				if strings.HasPrefix(scenario, "source-proxy") {
					prefix = "https://proxy.example/cache/https://github.com/owner/repo/releases/download/"
				}
				for _, url := range strings.Fields(string(downloads)) {
					if !strings.HasPrefix(url, prefix) || strings.Contains(url, "secret") {
						t.Fatalf("unexpected download URL %q", url)
					}
				}
				if scenario == "source-proxy-separate" && (!strings.Contains(string(downloads), "/v1.30.0/") || !strings.Contains(string(downloads), "/v1.30.1/")) {
					t.Fatalf("separate release versions not downloaded: %s", downloads)
				}
				if success {
					path := filepath.Join(root, "etc/houfeng-agent-updater/release-source.json")
					data, err := os.ReadFile(path)
					want := "{\"mode\":\"center\"}\n"
					if strings.HasPrefix(scenario, "source-proxy") {
						want = "{\"mode\":\"proxy\",\"proxy\":\"https://proxy.example/cache\"}\n"
					}
					if err != nil || string(data) != want {
						t.Fatalf("source configuration: %q %v", data, err)
					}
					st, err := os.Stat(path)
					if err != nil || st.Mode().Perm() != 0600 {
						t.Fatalf("source file mode: %v %v", st, err)
					}
				}
			}
			if scenario == "resume-match" && (!strings.Contains(string(log), "daemon-reload\n") || !strings.Contains(string(log), "enable houfeng-agent-updater\n")) {
				t.Fatalf("existing helper publication not replayed: %s", log)
			}
			if scenario == "wrong-host" || scenario == "resume-wrong" || scenario == "wrong-session" || scenario == "wrong-producer" {
				if !strings.Contains(string(output), "local agent instance does not match") {
					t.Fatalf("wrong-host command not refused: %s", output)
				}
				if _, err := os.Stat(filepath.Join(env.dir, "setup")); !os.IsNotExist(err) {
					t.Fatal("wrong-host grant was queued")
				}
				if scenario == "wrong-host" {
					if _, err := os.Stat(filepath.Join(root, "var/lib/houfeng-agent-retrofit")); !os.IsNotExist(err) {
						t.Fatal("wrong-host created retrofit backup")
					}
				}
			}
		})
	}
}
