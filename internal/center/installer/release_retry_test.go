package installer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseRetryPreservesExistingAssets(t *testing.T) {
	workflow, err := os.ReadFile("../../../.github/workflows/publish-images.yml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(workflow)
	start := strings.Index(text, "      - name: Upload agent release assets\n")
	end := strings.Index(text, "      - name: Publish summary\n")
	if start < 0 || end <= start {
		t.Fatal("release upload step missing")
	}
	step := text[start:end]
	run := strings.Index(step, "        run: |\n")
	if run < 0 {
		t.Fatal("release upload command missing")
	}
	var script strings.Builder
	for _, line := range strings.Split(step[run+len("        run: |\n"):], "\n") {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "          ") {
			t.Fatalf("unexpected upload script indentation: %q", line)
		}
		script.WriteString(strings.TrimPrefix(line, "          "))
		script.WriteByte('\n')
	}
	assets := []string{"houfeng-agent_v1.2.3_linux_amd64", "houfeng-agent_v1.2.3_linux_arm64", "houfeng-agent-updater_v1.2.3_linux_amd64", "houfeng-agent-updater_v1.2.3_linux_arm64", "agent-upgrade.json", "houfeng-agent_v1.2.3_source.tar.gz", "houfeng-agent_v1.2.3_licenses.txt", "sha256sums.txt", "sha256sums.txt.minisig"}
	for _, scenario := range []string{"complete", "partial", "different"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			for _, sub := range []string{"dist", "existing", "bin"} {
				if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, asset := range assets {
				if err := os.WriteFile(filepath.Join(dir, "dist", asset), []byte("same-"+asset), 0600); err != nil {
					t.Fatal(err)
				}
				if scenario == "partial" && asset == "agent-upgrade.json" {
					continue
				}
				content := "same-" + asset
				if scenario == "different" && asset == "agent-upgrade.json" {
					content = "different"
				}
				if err := os.WriteFile(filepath.Join(dir, "existing", asset), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			gh := `#!/bin/bash
set -eu
if [[ "$1" == api ]]; then printf '%s\n' "$FAKE_EXISTING"/* | xargs -n1 basename; exit; fi
if [[ "$1 $2" == 'release download' ]]; then
  while (($#)); do case "$1" in --pattern) name="$2"; shift 2;; --dir) dest="$2"; shift 2;; *) shift;; esac; done
  cp "$FAKE_EXISTING/$name" "$dest/$name"; exit
fi
if [[ "$1 $2" == 'release upload' ]]; then printf '%s\n' "${@:4}" > "$FAKE_UPLOAD"; exit; fi
exit 1
`
			if err := os.WriteFile(filepath.Join(dir, "bin", "gh"), []byte(gh), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "bin", "minisign"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-e", "-c", script.String())
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"), "FAKE_EXISTING="+filepath.Join(dir, "existing"), "FAKE_UPLOAD="+filepath.Join(dir, "uploaded"), "GITHUB_REPOSITORY=owner/repo", "VERSION=v1.2.3")
			output, err := cmd.CombinedOutput()
			if scenario == "different" {
				if err == nil || !strings.Contains(string(output), "Existing release asset differs") {
					t.Fatalf("different asset accepted: %v %s", err, output)
				}
			} else if err != nil {
				t.Fatalf("retry failed: %v %s", err, output)
			}
			uploaded, err := os.ReadFile(filepath.Join(dir, "uploaded"))
			if scenario == "partial" {
				if err != nil || strings.TrimSpace(string(uploaded)) != "dist/agent-upgrade.json" {
					t.Fatalf("wrong retry upload: %q %v", uploaded, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("unexpected upload: %q %v", uploaded, err)
			}
		})
	}
}

func TestAgentReleaseTagMustMatchResolvedSource(t *testing.T) {
	workflow, err := os.ReadFile("../../../.github/workflows/publish-images.yml")
	if err != nil {
		t.Fatal(err)
	}
	signingCheck := releaseWorkflowScript(t, string(workflow), "Verify agent release tag before signing", "Sign checksum manifest")
	uploadCheck := releaseWorkflowScript(t, string(workflow), "Recheck agent release tag before upload", "Upload agent release assets")
	dir := t.TempDir()
	origin := filepath.Join(dir, "origin.git")
	work := filepath.Join(dir, "work")
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	runGit(dir, "init", "--bare", "-q", origin)
	runGit(work, "init", "-q")
	runGit(work, "remote", "add", "origin", origin)
	gitIdentity := []string{"-c", "user.name=Release Test", "-c", "user.email=release-test@example.invalid"}
	runGit(work, append(gitIdentity, "commit", "--allow-empty", "-qm", "first")...)
	first := runGit(work, "rev-parse", "HEAD")
	runGit(work, append(gitIdentity, "commit", "--allow-empty", "-qm", "second")...)
	second := runGit(work, "rev-parse", "HEAD")
	runGit(work, "checkout", "--detach", "-q", first)
	runGit(work, append(gitIdentity, "tag", "-a", "v1.2.3", "-m", "release", first)...)
	runGit(work, "push", "-q", "origin", "refs/tags/v1.2.3")
	check := func(script, version, source string, wantFailure string) {
		t.Helper()
		cmd := exec.Command("bash", "-e", "-c", script)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "VERSION="+version, "SOURCE_SHA="+source)
		output, err := cmd.CombinedOutput()
		if wantFailure == "" && err != nil {
			t.Fatalf("matching release was rejected: %v\n%s", err, output)
		}
		if wantFailure != "" && (err == nil || !strings.Contains(string(output), wantFailure)) {
			t.Fatalf("expected %q, got %v\n%s", wantFailure, err, output)
		}
	}
	for _, script := range []string{signingCheck, uploadCheck} {
		check(script, "v1.2.3", first, "")
		check(script, "v1.2.3", second, "must name the same commit")
		check(script, "v9.9.9", first, "Cannot fetch required release tag")
	}
	runGit(work, "checkout", "--detach", "-q", second)
	check(signingCheck, "v1.2.3", first, "must name the same commit")
	runGit(work, "checkout", "--detach", "-q", first)
	runGit(work, append(gitIdentity, "tag", "-f", "-a", "v1.2.3", "-m", "moved", second)...)
	runGit(work, "push", "-q", "--force", "origin", "refs/tags/v1.2.3")
	check(uploadCheck, "v1.2.3", first, "must name the same commit")
}

func releaseWorkflowScript(t *testing.T, workflow, name, next string) string {
	t.Helper()
	start := strings.Index(workflow, "      - name: "+name+"\n")
	end := strings.Index(workflow, "      - name: "+next+"\n")
	if start < 0 || end <= start {
		t.Fatalf("workflow step %q missing or misplaced", name)
	}
	step := workflow[start:end]
	run := strings.Index(step, "        run: |\n")
	if run < 0 {
		t.Fatalf("workflow step %q has no script", name)
	}
	var script strings.Builder
	for _, line := range strings.Split(step[run+len("        run: |\n"):], "\n") {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "          ") {
			t.Fatalf("unexpected script indentation in %q: %q", name, line)
		}
		script.WriteString(strings.TrimPrefix(line, "          "))
		script.WriteByte('\n')
	}
	return script.String()
}
