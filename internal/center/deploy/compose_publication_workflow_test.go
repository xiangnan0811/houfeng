//go:build linux

package deploy_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Run the actual workflow shell blocks against a local release and deterministic
// signature stand-in, so reconciliation never needs credentials or a network.
func publicationScript(t *testing.T, job, name string) string {
	t.Helper()
	workflow := readText(t, filepath.Join(repoRoot(t), ".github", "workflows", "publish-images.yml"))
	_, workflow, ok := strings.Cut(workflow, "\n  "+job+":\n")
	if !ok {
		t.Fatalf("%s job missing", job)
	}
	start := strings.Index(workflow, "      - name: "+name+"\n")
	if start < 0 {
		t.Fatalf("step %q missing", name)
	}
	step := workflow[start:]
	if next := strings.Index(step[1:], "\n      - name:"); next >= 0 {
		step = step[:next+1]
	}
	marker := "        run: |\n"
	start = strings.Index(step, marker)
	if start < 0 {
		t.Fatalf("step %q has no shell block", name)
	}
	var result strings.Builder
	for _, line := range strings.Split(step[start+len(marker):], "\n") {
		if strings.HasPrefix(line, "          ") {
			line = strings.TrimPrefix(line, "          ")
		}
		result.WriteString(line + "\n")
	}
	return result.String()
}

var composePayloadNames = []string{"compose.yaml", "compose.proxy-network.yaml", "compose.proxy-host.yaml", "compose.env.example"}
var composePublishedNames = append(append([]string{}, composePayloadNames...), "compose-sha256sums.txt", "compose-sha256sums.txt.minisig")

type composePublicationFixture struct {
	root, bin, release string
}

func newComposePublicationFixture(t *testing.T) composePublicationFixture {
	t.Helper()
	f := composePublicationFixture{root: t.TempDir()}
	f.bin = filepath.Join(f.root, "bin")
	f.release = filepath.Join(f.root, "release")
	for _, dir := range []string{f.bin, f.release, filepath.Join(f.root, "docs", "deploy")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range composePayloadNames[:3] {
		f.put(t, name, "fixture "+name+"\n")
	}
	f.put(t, "docs/deploy/compose.env.example", "# HOUFENG_IMAGE=comment\nHOUFENG_IMAGE=\n")
	f.putExecutable(t, "docker", `#!/bin/bash
set -eu
if [[ "$1" == compose ]]; then
  [[ -z "${HOUFENG_IMAGE+x}" ]] || exit 31
  if [[ "$*" == *compose.proxy-network.yaml* ]]; then
    [[ "${HOUFENG_PROXY_NETWORK:-}" == network ]] || exit 32
  else
    [[ -z "${HOUFENG_PROXY_NETWORK+x}" ]] || exit 33
  fi
  grep '^HOUFENG_IMAGE=' dist/compose.env.example | cut -d= -f2-
else
  [[ "$*" == 'buildx imagetools inspect docker.io/linnea7171/houfeng:v1.2.3' ]]
fi
`)
	f.putExecutable(t, "gh", `#!/bin/bash
set -eu
case "$2" in
  view) shopt -s dotglob nullglob; for file in "$RELEASE_DIR"/*; do basename "$file"; done; true ;;
  download) cp "$RELEASE_DIR/$5" "$7/$5" ;;
  upload) shift 3; printf 'upload\n' >> "$ROOT_DIR/uploads"; for file in "$@"; do cp "$file" "$RELEASE_DIR/$(basename "$file")"; done ;;
  *) exit 2 ;;
esac
`)
	f.putExecutable(t, "minisign", `#!/bin/bash
set -eu
[[ "$1" == -Vm ]]
message="$2"
shift 2
while (($#)); do
  case "$1" in -P) shift 2 ;; -x) signature="$2"; shift 2 ;; *) exit 2 ;; esac
done
read -r expected rest < "$signature"
actual="$(sha256sum "$message")"
[[ "${actual%% *}" == "$expected" ]]
`)
	return f
}

func (f composePublicationFixture) put(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, name), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}
func (f composePublicationFixture) putExecutable(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.bin, name), []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
}
func (f composePublicationFixture) run(t *testing.T, name string, extra ...string) error {
	t.Helper()
	cmd := exec.Command("bash", "-e", "-o", "pipefail", "-c", publicationScript(t, "deployment-assets", name))
	cmd.Dir = f.root
	cmd.Env = append(os.Environ(), "PATH="+f.bin+":"+os.Getenv("PATH"), "HOME="+f.root,
		"ROOT_DIR="+f.root, "RELEASE_DIR="+f.release, "VERSION=v1.2.3", "SOURCE_SHA=abc",
		"RELEASE_IMAGE=docker.io/linnea7171/houfeng:v1.2.3", "HOUFENG_IMAGE=incorrect-process-override",
		"HOUFENG_PROXY_NETWORK=network", "HOUFENG_PUBLIC_BASE_URL=https://example.invalid",
		"HOUFENG_INITIAL_USERNAME=fixture", "POSTGRES_BOOTSTRAP_PASSWORD=fixture",
		"HOUFENG_RUNTIME_PASSWORD=fixture", "HOUFENG_MIGRATOR_PASSWORD=fixture",
		"HOUFENG_PLATFORM_ADMIN_PASSWORD=fixture", "HOUFENG_RECORD_DELETION_WORKER_PASSWORD=fixture",
		"HOUFENG_INITIAL_PASSWORD=fixture", "HOUFENG_SESSION_HMAC_KEY=fixture")
	cmd.Env = append(cmd.Env, extra...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Logf("%s: %v\n%s", name, err, output)
	}
	return err
}
func (f composePublicationFixture) prepare(t *testing.T) {
	t.Helper()
	if err := f.run(t, "Prepare and validate deployment assets"); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(f.root, "dist", "compose-sha256sums.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var expected strings.Builder
	for _, name := range composePayloadNames {
		payload, err := os.ReadFile(filepath.Join(f.root, "dist", name))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&expected, "%x  %s\n", sha256.Sum256(payload), name)
	}
	if string(manifest) != expected.String() {
		t.Fatalf("manifest mismatch:\n%s", manifest)
	}
	f.put(t, "dist/compose-sha256sums.txt.minisig", fmt.Sprintf("%x staged-metadata\n", sha256.Sum256(manifest)))
}
func (f composePublicationFixture) publishExisting(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(f.root, "dist", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.release, name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestComposePublicationWorkflowStagesAndBindsImage(t *testing.T) {
	f := newComposePublicationFixture(t)
	f.prepare(t)
	for _, duplicate := range []string{"HOUFENG_IMAGE=other\n", " export HOUFENG_IMAGE =other\n", "HOUFENG_IMAGE: other\n"} {
		f.put(t, "docs/deploy/compose.env.example", "HOUFENG_IMAGE=\n"+duplicate)
		if f.run(t, "Prepare and validate deployment assets") == nil {
			t.Fatalf("accepted duplicate %q", duplicate)
		}
	}
}

func TestPublicationTagChecksPreserveReleaseHistory(t *testing.T) {
	root := t.TempDir()
	origin := filepath.Join(root, "origin")
	checkout := filepath.Join(root, "checkout")
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=file"}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(root, "init", "-q", "-b", "main", origin)
	git(origin, "config", "user.name", "Fixture")
	git(origin, "config", "user.email", "fixture@example.invalid")
	const manifest = ".release-please-manifest.json"
	for _, version := range []string{"1.2.2", "1.2.3"} {
		if err := os.WriteFile(filepath.Join(origin, manifest), []byte(`{".":"`+version+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
		git(origin, "add", manifest)
		git(origin, "commit", "-qm", version)
	}
	source := git(origin, "rev-parse", "HEAD")
	git(origin, "tag", "v1.2.3")
	git(origin, "commit", "-q", "--allow-empty", "-m", "newer workflow")
	git(root, "clone", "-q", "--no-local", origin, checkout)
	git(checkout, "checkout", "-q", "--detach", source)
	for _, kind := range []string{"agent", "deployment"} {
		for _, step := range []string{"Verify " + kind + " release tag before signing", "Recheck " + kind + " release tag before upload"} {
			script := publicationScript(t, kind+"-assets", step)
			check := func(wantSuccess bool) {
				t.Helper()
				cmd := exec.Command("bash", "-e", "-o", "pipefail", "-c", script)
				cmd.Dir = checkout
				cmd.Env = append(env, "VERSION=v1.2.3", "SOURCE_SHA="+source)
				if out, err := cmd.CombinedOutput(); (err == nil) != wantSuccess {
					t.Fatalf("%s: want success=%v, got %v\n%s", step, wantSuccess, err, out)
				}
			}
			for range 2 {
				check(true)
				if previous := git(checkout, "show", "HEAD^1:"+manifest); previous != `{".":"1.2.2"}` {
					t.Fatalf("%s: wrong previous release %s", step, previous)
				}
			}
			// A previously verified local ref must not mask a missing or moved remote tag.
			git(origin, "tag", "-d", "v1.2.3")
			check(false)
			git(origin, "tag", "v1.2.3", "main")
			check(false)
			git(origin, "tag", "-f", "v1.2.3", source)
			git(checkout, "checkout", "-q", "--detach", "origin/main")
			check(false)
			git(checkout, "checkout", "-q", "--detach", source)
		}
	}
}

func TestComposePublicationWorkflowReconcilesAndReadsBack(t *testing.T) {
	f := newComposePublicationFixture(t)
	f.prepare(t)
	f.publishExisting(t, composePayloadNames[0], "compose-sha256sums.txt", "compose-sha256sums.txt.minisig")
	manifest, err := os.ReadFile(filepath.Join(f.root, "dist", "compose-sha256sums.txt"))
	if err != nil {
		t.Fatal(err)
	}
	// Signature metadata can differ across valid signing runs.
	if err := os.WriteFile(filepath.Join(f.release, "compose-sha256sums.txt.minisig"), []byte(fmt.Sprintf("%x prior-metadata\n", sha256.Sum256(manifest))), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.run(t, "Upload deployment release assets"); err != nil {
		t.Fatal(err)
	}
	if err := f.run(t, "Verify public deployment release assets"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(f.release, "compose-sha256sums.txt.minisig")); !strings.Contains(string(got), "prior-metadata") {
		t.Fatal("existing valid signature was replaced")
	}
	for _, name := range composePublishedNames {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(f.release, name)
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("tampered\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if f.run(t, "Verify public deployment release assets") == nil {
				t.Fatalf("accepted tampered %s", name)
			}
			if err := os.WriteFile(path, original, 0644); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := os.WriteFile(filepath.Join(f.release, ".env.example"), []byte("legacy"), 0644); err != nil {
		t.Fatal(err)
	}
	if f.run(t, "Verify public deployment release assets") == nil {
		t.Fatal("accepted forbidden legacy asset")
	}
}

func TestComposePublicationWorkflowRejectsBeforeAnyUpload(t *testing.T) {
	for _, name := range composePublishedNames {
		t.Run(name, func(t *testing.T) {
			f := newComposePublicationFixture(t)
			f.prepare(t)
			f.publishExisting(t, name)
			if err := os.WriteFile(filepath.Join(f.release, name), []byte("conflict\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if f.run(t, "Upload deployment release assets") == nil {
				t.Fatal("accepted conflicting asset")
			}
			if _, err := os.Stat(filepath.Join(f.root, "uploads")); !os.IsNotExist(err) {
				t.Fatalf("upload was attempted before conflict was rejected: %v", err)
			}
		})
	}
}

func TestComposeDownloadVerification(t *testing.T) {
	f := newComposePublicationFixture(t)
	f.prepare(t)
	f.publishExisting(t, composePublishedNames...)
	f.putExecutable(t, "curl", `#!/bin/bash
set -eu
cp -- "$RELEASE_DIR/${2##*/}" "$4"
`)
	guide := readText(t, filepath.Join(repoRoot(t), "docs", "deploy", "local-and-systemd.md"))
	section := markdownSection(t, guide, "### Verify the Compose downloads (optional)", "### Nginx Proxy Manager")
	_, block, found := strings.Cut(section, "```bash\n")
	script, _, closed := strings.Cut(block, "\n```")
	if !found || !closed {
		t.Fatal("missing verification command in the deployment guide")
	}
	verify := func(t *testing.T, release string) error {
		t.Helper()
		cmd := exec.Command("bash", "-c", script)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "PATH="+f.bin+":"+os.Getenv("PATH"), "RELEASE_DIR="+f.release)
		cmd.Stdin = strings.NewReader(release + "\n")
		output, err := cmd.CombinedOutput()
		t.Logf("verification of %s: %v\n%s", release, err, output)
		return err
	}
	t.Run("matching release", func(t *testing.T) {
		if err := verify(t, "v1.2.3"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("valid bundle for another release", func(t *testing.T) {
		if verify(t, "v1.2.4") == nil {
			t.Fatal("accepted a verified bundle for another release")
		}
	})
	t.Run("missing signature", func(t *testing.T) {
		if err := os.Remove(filepath.Join(f.release, "compose-sha256sums.txt.minisig")); err != nil {
			t.Fatal(err)
		}
		if verify(t, "v1.2.3") == nil {
			t.Fatal("accepted a bundle without a signature")
		}
	})
}
