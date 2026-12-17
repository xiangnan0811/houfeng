//go:build linux

package recordreadiness

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func ordinaryImageFixture(t *testing.T) ordinaryImagePaths {
	t.Helper()
	root := t.TempDir()
	paths := ordinaryImagePaths{root: root, manifest: filepath.Join(root, "ordinary-programs.sha256"), bin: root, running: filepath.Join(root, ordinaryPrograms[0]), uid: uint32(os.Geteuid()), gid: uint32(os.Getegid())}
	var manifest strings.Builder
	for _, name := range ordinaryPrograms {
		data := []byte("packaged program " + name)
		if err := os.WriteFile(filepath.Join(root, name), data, 0755); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		fmt.Fprintf(&manifest, "%x  %s\n", digest, name)
	}
	if err := os.WriteFile(paths.manifest, []byte(manifest.String()), 0444); err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestOrdinaryQualificationCanceledWhileWaiting(t *testing.T) {
	q := &OrdinaryQualification{gate: make(chan struct{}, 1)}
	q.gate <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := q.Observe(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting observation: %v", err)
	}
}

func TestOrdinaryImageRequalifiesReplacedCenter(t *testing.T) {
	paths := ordinaryImageFixture(t)
	center := filepath.Join(paths.bin, ordinaryPrograms[0])
	contents, err := os.ReadFile(center)
	if err != nil {
		t.Fatal(err)
	}
	// The open descriptor keeps the original inode alive after unlink, as
	// /proc/self/exe does for a running image whose installed name changed.
	running, err := os.OpenFile(center, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()
	paths.running = fmt.Sprintf("/proc/self/fd/%d", running.Fd())
	before, err := measureOrdinaryImageAt(paths)
	if err != nil {
		t.Fatalf("initial measurement: %v", err)
	}
	if err := os.Remove(center); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(center, contents, 0755); err != nil {
		t.Fatal(err)
	}
	if before.unchanged() {
		t.Fatal("replacement did not invalidate cached metadata")
	}
	var installed, executing unix.Stat_t
	if unix.Stat(center, &installed) != nil || unix.Stat(paths.running, &executing) != nil || (installed.Dev == executing.Dev && installed.Ino == executing.Ino) {
		t.Fatal("fixture did not retain a separate running inode")
	}
	after, err := measureOrdinaryImageAt(paths)
	if err != nil || !after.unchanged() || string(after.manifest) != string(before.manifest) {
		t.Fatalf("same-build replacement did not requalify: %v", err)
	}
	if err := os.WriteFile(center, []byte("different installed executable"), 0755); err != nil {
		t.Fatal(err)
	}
	if after.unchanged() {
		t.Fatal("changed installed executable retained cached identity")
	}
	if _, err := measureOrdinaryImageAt(paths); err == nil {
		t.Fatal("different installed executable accepted")
	}
	if err := os.WriteFile(center, contents, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := measureOrdinaryImageAt(paths); err != nil {
		t.Fatalf("restored installed executable did not requalify: %v", err)
	}
	if _, err := running.WriteAt([]byte("different running executable"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := measureOrdinaryImageAt(paths); err == nil {
		t.Fatal("different running executable accepted")
	}
}

func TestOrdinaryImageRejectsFilesystemChanges(t *testing.T) {
	for _, mutation := range []struct {
		name  string
		apply func(*testing.T, ordinaryImagePaths)
	}{
		{"manifest replaced", func(t *testing.T, paths ordinaryImagePaths) {
			data, err := os.ReadFile(paths.manifest)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(paths.manifest, paths.manifest+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(paths.manifest, data, 0444); err != nil {
				t.Fatal(err)
			}
		}},
		{"executable replaced", func(t *testing.T, paths ordinaryImagePaths) {
			path := filepath.Join(paths.bin, ordinaryPrograms[2])
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0755); err != nil {
				t.Fatal(err)
			}
		}},
		{"executable modified and restored", func(t *testing.T, paths ordinaryImagePaths) {
			path := filepath.Join(paths.bin, ordinaryPrograms[3])
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("changed"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0755); err != nil {
				t.Fatal(err)
			}
		}},
		{"manifest permissions", func(t *testing.T, paths ordinaryImagePaths) {
			if err := os.Chmod(paths.manifest, 0644); err != nil {
				t.Fatal(err)
			}
		}},
		{"executable symlink", func(t *testing.T, paths ordinaryImagePaths) {
			path := filepath.Join(paths.bin, ordinaryPrograms[4])
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path+".old", path); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			paths := ordinaryImageFixture(t)
			image, err := measureOrdinaryImageAt(paths)
			if err != nil || !image.unchanged() {
				t.Fatalf("initial measurement: %v", err)
			}
			mutation.apply(t, paths)
			if image.unchanged() {
				t.Fatal("changed package retained pinned identity")
			}
		})
	}
}

func TestOrdinaryImageRejectsBadManifestAndProgram(t *testing.T) {
	for _, mutation := range []struct {
		name  string
		apply func(*testing.T, ordinaryImagePaths)
	}{
		{"duplicate entry", func(t *testing.T, paths ordinaryImagePaths) {
			data, err := os.ReadFile(paths.manifest)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(paths.manifest, 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(paths.manifest, append(data, data...), 0444); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(paths.manifest, 0444); err != nil {
				t.Fatal(err)
			}
		}},
		{"digest mismatch", func(t *testing.T, paths ordinaryImagePaths) {
			if err := os.WriteFile(filepath.Join(paths.bin, ordinaryPrograms[5]), []byte("wrong program"), 0755); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing executable", func(t *testing.T, paths ordinaryImagePaths) {
			if err := os.Remove(filepath.Join(paths.bin, ordinaryPrograms[1])); err != nil {
				t.Fatal(err)
			}
		}},
		{"writable directory", func(t *testing.T, paths ordinaryImagePaths) {
			if err := os.Chmod(paths.root, 0777); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			paths := ordinaryImageFixture(t)
			mutation.apply(t, paths)
			if _, err := measureOrdinaryImageAt(paths); err == nil {
				t.Fatal("invalid package accepted")
			}
		})
	}
}
