//go:build linux

package installer

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReleaseSourceBootstrapRouting(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		bootstrap string
		release   string
	}{
		{"direct", nil, "https://github.com/jedisct1/minisign/releases/download/0.12/minisign-0.12-linux.tar.gz", "https://github.com/owner/repo/releases/download/v1.2.3/"},
		{"center", []string{"--release-source", "center"}, "https://center.example.com/api/agent/releases/bootstrap/minisign-0.12-linux.tar.gz", "https://center.example.com/api/agent/releases/v1.2.3/"},
		{"center-ipv6", []string{"--release-source", "center", "--server-url", "https://[::1]:8443/prefix"}, "https://[::1]:8443/prefix/api/agent/releases/bootstrap/minisign-0.12-linux.tar.gz", "https://[::1]:8443/prefix/api/agent/releases/v1.2.3/"},
		{"proxy", []string{"--release-source", "proxy", "--release-proxy", "https://mirror.example/cache/"}, "https://mirror.example/cache/https://github.com/jedisct1/minisign/releases/download/0.12/minisign-0.12-linux.tar.gz", "https://mirror.example/cache/https://github.com/owner/repo/releases/download/v1.2.3/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newInstallerRuntimeTestEnv(t)
			root := filepath.Join(env.dir, "root")
			mustWriteExecutable(t, env.script, strings.NewReplacer("/etc/houfeng-agent", filepath.Join(root, "etc/houfeng-agent"), "/run/houfeng-agent-retrofit.lock", filepath.Join(env.dir, "installer.lock"), "/var/lib/houfeng-agent-updater.lock", filepath.Join(env.dir, "updater.lock"), "for detector_dir in /usr/bin /bin;", "for detector_dir in "+env.binDir+";").Replace(Script))
			output, err := env.run(t, append([]string{"--install-missing-deps"}, tc.args...)...)
			if err == nil || !env.exists("release-attempted") {
				t.Fatalf("expected blocked release after bootstrap: %v %s", err, output)
			}
			log, err := os.ReadFile(filepath.Join(env.markers, "curl.log"))
			if err != nil {
				t.Fatal(err)
			}
			urls := strings.Fields(string(log))
			if len(urls) != 2 || urls[0] != tc.bootstrap || !strings.HasPrefix(urls[1], tc.release) {
				t.Fatalf("unexpected URLs: %q", log)
			}
			if strings.Contains(string(log), "enroll_secret") || strings.Contains(output, "enroll_secret") {
				t.Fatal("enrollment token leaked")
			}
			args, err := os.ReadFile(filepath.Join(env.markers, "curl-args.log"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.name != "direct" && (!strings.Contains(string(args), "--max-redirs 0") || !strings.Contains(string(args), "--retry 2")) {
				t.Fatalf("source redirect or retry policy missing: %s", args)
			}
		})
	}
}

func TestWgetRetriesHTTPFailureWithoutSwitchingSource(t *testing.T) {
	env := newInstallerRuntimeTestEnv(t)
	root := filepath.Join(env.dir, "root")
	mustWriteExecutable(t, env.script, strings.NewReplacer("/etc/houfeng-agent", filepath.Join(root, "etc/houfeng-agent"), "/run/houfeng-agent-retrofit.lock", filepath.Join(env.dir, "installer.lock"), "/var/lib/houfeng-agent-updater.lock", filepath.Join(env.dir, "updater.lock"), "for detector_dir in /usr/bin /bin;", "for detector_dir in "+env.binDir+";").Replace(Script))
	if err := os.Remove(filepath.Join(env.binDir, "curl")); err != nil {
		t.Fatal(err)
	}
	env.writeCommand(t, "sleep", "#!/bin/sh\nexit 0\n")
	env.writeCommand(t, "wget", `#!/bin/sh
for arg do case "$arg" in https://*) echo "$arg" >> "$FAKE_INSTALLER_MARKERS/wget.log" ;; esac; done
exit 8
`)
	out, err := env.run(t, "--install-missing-deps", "--release-source", "center")
	log, readErr := os.ReadFile(filepath.Join(env.markers, "wget.log"))
	if err == nil || readErr != nil || string(log) != strings.Repeat("https://center.example.com/api/agent/releases/bootstrap/minisign-0.12-linux.tar.gz\n", 3) {
		t.Fatalf("unexpected Wget requests %q, %v %v: %s", log, err, readErr, out)
	}
}

func TestReleaseSourcesRejectRedirects(t *testing.T) {
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl unavailable")
	}
	for _, mode := range []string{"center", "proxy"} {
		t.Run(mode, func(t *testing.T) {
			var first, redirected atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirect-target" {
					redirected.Add(1)
					w.WriteHeader(http.StatusOK)
					return
				}
				first.Add(1)
				http.Redirect(w, r, "/redirect-target", http.StatusFound)
			}))
			defer server.Close()
			env := newInstallerRuntimeTestEnv(t)
			root := filepath.Join(env.dir, "root")
			mustWriteExecutable(t, env.script, strings.NewReplacer("/etc/houfeng-agent", filepath.Join(root, "etc/houfeng-agent"), "/run/houfeng-agent-retrofit.lock", filepath.Join(env.dir, "installer.lock"), "/var/lib/houfeng-agent-updater.lock", filepath.Join(env.dir, "updater.lock"), "for detector_dir in /usr/bin /bin;", "for detector_dir in "+env.binDir+";").Replace(Script))
			if err := os.Remove(filepath.Join(env.binDir, "curl")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(curl, filepath.Join(env.binDir, "curl")); err != nil {
				t.Fatal(err)
			}
			ca := filepath.Join(env.dir, "ca.pem")
			if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{env.script, "--server-url", server.URL, "--enrollment-token-stdin", "--version", "v1.2.3", "--release-repo", "owner/repo", "--install-missing-deps", "--release-source", mode}
			if mode == "proxy" {
				args = append(args, "--release-proxy", server.URL)
			}
			cmd := exec.Command("/bin/sh", args...)
			cmd.Env = []string{"PATH=" + env.binDir, "CURL_CA_BUNDLE=" + ca, "FAKE_INSTALLER_BIN_DIR=" + env.binDir, "FAKE_INSTALLER_MARKERS=" + env.markers}
			cmd.Stdin = strings.NewReader("enroll_secret\n")
			output, err := cmd.CombinedOutput()
			if err == nil || first.Load() != 1 || redirected.Load() != 0 {
				t.Fatalf("redirect behavior first=%d redirected=%d err=%v: %s", first.Load(), redirected.Load(), err, output)
			}
		})
	}
}

func TestInvalidReleaseProxyStopsBeforeDownload(t *testing.T) {
	for _, proxy := range []string{"http://proxy.example", "https://user:pass@proxy.example", "https://proxy.example/?token=secret", "https://proxy.example/#fragment", "https://proxy.example/a//b", "https://proxy.example/../x", "https://proxy.example/%61", "https://proxy.example/GitHub.CoM/x", "https://proxy.example:65536", "https://256.1.1.1", "https://proxy.example/https://github.com/x", "https://-bad.example", "https://" + strings.Repeat("a", 1025)} {
		t.Run(proxy, func(t *testing.T) {
			env := newInstallerRuntimeTestEnv(t)
			root := filepath.Join(env.dir, "root")
			mustWriteExecutable(t, env.script, strings.NewReplacer("/etc/houfeng-agent", filepath.Join(root, "etc/houfeng-agent"), "/run/houfeng-agent-retrofit.lock", filepath.Join(env.dir, "installer.lock"), "/var/lib/houfeng-agent-updater.lock", filepath.Join(env.dir, "updater.lock"), "for detector_dir in /usr/bin /bin;", "for detector_dir in "+env.binDir+";").Replace(Script))
			output, err := env.run(t, "--install-missing-deps", "--release-source", "proxy", "--release-proxy", proxy)
			if err == nil || !strings.Contains(output, "invalid HTTPS release proxy") {
				t.Fatalf("invalid proxy accepted: %v %s", err, output)
			}
			if env.exists("curl.log") {
				t.Fatal("invalid source reached downloader")
			}
			if strings.Contains(output, "enroll_secret") || strings.Contains(output, "user:pass") {
				t.Fatal("credential leaked")
			}
		})
	}
}
