//go:build linux

package composerecovery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRestoreAdmissionOverflowCleansExactParticipant(t *testing.T) {
	dir := t.TempDir()
	runFile := filepath.Join(dir, "run")
	cleanupFile := filepath.Join(dir, "cleanup")
	script := fmt.Sprintf(`#!/bin/sh
shift 2
case "$1" in
run) printf '%%s\n' "$4" > %q; printf 'oversized output' ;;
rm) printf '%%s\n' "$@" > %q ;;
esac
`, runFile, cleanupFile)
	docker := filepath.Join(dir, "docker")
	if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := restoreAdmissionParticipant(context.Background(), docker, "image", 4, "_ordinary-target-contract"); err == nil {
		t.Fatal("oversized response accepted")
	}
	name, err := os.ReadFile(runFile)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := os.ReadFile(cleanupFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(name), "houfeng-restore-admission-") || string(cleanup) != "rm\n--force\n"+string(name) {
		t.Fatalf("wrong cleanup for %q: %q", name, cleanup)
	}
}

// Fake Docker is a real subprocess: the selected participant blocks until the
// admission context is cancelled, while a second invocation records cleanup.
func TestRestoreAdmissionCancellationCleansExactParticipant(t *testing.T) {
	for _, phase := range []string{"probe", "contract"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			ready := filepath.Join(dir, "ready")
			blocked := filepath.Join(dir, "blocked")
			runs := filepath.Join(dir, "runs")
			cleanup := filepath.Join(dir, "cleanup")
			for _, fifo := range []string{ready, blocked} {
				if err := unix.Mkfifo(fifo, 0600); err != nil {
					t.Fatal(err)
				}
			}
			script := fmt.Sprintf(`#!/bin/sh
shift 2
case "$1" in
image) printf 'null\n' ;;
run)
  printf '%%s\n' "$4" >> %q
  case "$*" in
  *_ordinary-recover-restored-evidence*)
    if [ %q = contract ]; then
      printf '2026/12/12 02:59:32 ERROR record platform admin command failed error="only migrate --scope app is supported"\n' >&2
      exit 1
    fi ;;
  esac
  printf ready > %q
  exec /bin/cat %q ;;
rm) printf '%%s\n' "$@" > %q ;;
esac
`, runs, phase, ready, blocked, cleanup)
			docker := filepath.Join(dir, "docker")
			if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, _, err := restoreEvidenceAdmissionDocker(ctx, "sha256:"+strings.Repeat("a", 64), docker)
				done <- err
			}()
			signaled := make(chan error, 1)
			go func() {
				f, err := os.Open(ready)
				if err == nil {
					_, err = io.ReadAll(f)
					f.Close()
				}
				signaled <- err
			}()
			select {
			case err := <-signaled:
				if err != nil {
					t.Fatal(err)
				}
			case err := <-done:
				t.Fatalf("admission ended before participant blocked: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("participant did not start")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation not propagated: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("cancelled admission did not finish")
			}
			runBody, err := os.ReadFile(runs)
			if err != nil {
				t.Fatal(err)
			}
			names := strings.Fields(string(runBody))
			wantCount := 1
			if phase == "contract" {
				wantCount = 2
			}
			if len(names) != wantCount || !strings.HasPrefix(names[len(names)-1], "houfeng-restore-admission-") {
				t.Fatalf("unexpected participant names %q", runBody)
			}
			if len(names) == 2 && names[0] == names[1] {
				t.Fatal("participants reused a container name")
			}
			cleanupBody, err := os.ReadFile(cleanup)
			if err != nil {
				t.Fatal(err)
			}
			if want := "rm\n--force\n" + names[len(names)-1] + "\n"; string(cleanupBody) != want {
				t.Fatalf("cleanup arguments %q, want %q", cleanupBody, want)
			}
		})
	}
}
