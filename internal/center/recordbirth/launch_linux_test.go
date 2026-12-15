//go:build linux

package recordbirth

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLoadRuntimeLaunchBindingRejectsUnprotectedInput(t *testing.T) {
	_, canonical := launchOrdinaryVector()
	dir := t.TempDir()
	file := filepath.Join(dir, "binding.json")
	if err := os.WriteFile(file, []byte(canonical), 0o440); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	hardOriginal := filepath.Join(dir, "hard-original.json")
	if err := os.WriteFile(hardOriginal, []byte(canonical), 0o440); err != nil {
		t.Fatal(err)
	}
	hardLink := filepath.Join(dir, "hard-link.json")
	if err := os.Link(hardOriginal, hardLink); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := unix.Mkfifo(fifo, 0o440); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		path string
		kind string
	}{
		{"empty path", "", "center"},
		{"relative path", "binding.json", "center"},
		{"root directory", "/", "center"},
		{"unclean path", dir + "/sub/../binding.json", "center"},
		{"missing file", filepath.Join(dir, "missing"), "center"},
		{"unprotected directory", file, "center"},
		{"symbolic link", link, "center"},
		{"multiple hard links", hardLink, "center"},
		{"fifo", fifo, "center"},
		{"proc magic link", "/proc/self/exe", "center"},
		{"wrong process kind", file, "worker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, loader := range []struct {
				name string
				read func(string, string) (LaunchBinding, [32]byte, error)
			}{
				{"runtime", LoadRuntimeLaunchBinding},
				{"published", ReadPublishedLaunchBinding},
			} {
				t.Run(loader.name, func(t *testing.T) {
					binding, digest, err := loader.read(tc.path, tc.kind)
					if err == nil {
						t.Fatalf("accepted unsafe launch binding %+v with digest %x", binding, digest)
					}
					if binding != (LaunchBinding{}) || digest != ([32]byte{}) {
						t.Fatalf("returned launch authority on failure: %+v %x", binding, digest)
					}
				})
			}
		})
	}
}

func TestDigestExecutableRejectsFIFOWithoutWaitingForWriter(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "image-fifo")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := DigestExecutable(fifo); !errors.Is(err, ErrInvalid) {
		t.Fatalf("digesting a FIFO = %v", err)
	}
}

func TestReadArchivedLaunchBindingRejectsInvalidOperationPaths(t *testing.T) {
	for _, path := range []string{"", "/", "relative", "/a/../b", "/a//b", "/a/", "/a\x00b"} {
		if value, digest, err := ReadArchivedLaunchBinding(path, "center"); !errors.Is(err, ErrInvalid) || value != (LaunchBinding{}) || digest != ([32]byte{}) {
			t.Errorf("path %q returned %+v, %x, %v", path, value, digest, err)
		}
	}
	if _, _, err := ReadArchivedLaunchBinding("/valid", "worker"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid process kind: %v", err)
	}
}

// Run as root with HOUFENG_BIRTH_LAUNCH_FIXTURE_ROOT set to an isolated,
// protected, root-traversable directory whose ancestors satisfy public policy.
func TestReadArchivedLaunchBindingProtectedRoot(t *testing.T) {
	root := os.Getenv("HOUFENG_BIRTH_LAUNCH_FIXTURE_ROOT")
	if root == "" {
		t.Skip("requires isolated protected fixture root")
	}
	if os.Geteuid() != 0 || !filepath.IsAbs(root) || filepath.Clean(root) != root {
		t.Fatal("fixture requires root and an absolute clean fixture root")
	}

	center, centerJSON := launchOrdinaryVector()
	processor, processorJSON := launchInstalledVector()
	type fixture struct {
		parent, operation, bundle, deployment, config, center, processor string
	}
	newFixture := func(t *testing.T) fixture {
		t.Helper()
		parent, err := os.MkdirTemp(root, "archived-launch-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(parent) })
		if err := os.Chmod(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		f := fixture{parent: parent, operation: filepath.Join(parent, "operation")}
		f.bundle = filepath.Join(f.operation, "bundle")
		f.deployment = filepath.Join(f.bundle, "deployment")
		f.config = filepath.Join(f.deployment, "data", "center-config")
		for _, d := range []struct {
			path string
			mode os.FileMode
		}{{f.operation, 0o700}, {f.bundle, 0o700}, {f.deployment, 0o755}, {filepath.Dir(f.config), 0o755}, {f.config, 0o755}} {
			if err := os.Mkdir(d.path, d.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(d.path, d.mode); err != nil {
				t.Fatal(err)
			}
		}
		f.center = filepath.Join(f.config, "birth-launch.json")
		f.processor = filepath.Join(f.config, "birth-launch-processor.json")
		for _, file := range []struct{ path, raw string }{{f.center, centerJSON}, {f.processor, processorJSON}} {
			if err := os.WriteFile(file.path, []byte(file.raw), 0o440); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(file.path, launchPublisherUID, launchRuntimeGID); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(file.path, 0o440); err != nil {
				t.Fatal(err)
			}
		}
		return f
	}
	t.Run("both exact bindings", func(t *testing.T) {
		f := newFixture(t)
		for _, tc := range []struct {
			kind, path, raw string
			want            LaunchBinding
		}{{"center", f.center, centerJSON, center}, {"content-processor", f.processor, processorJSON, processor}} {
			got, digest, err := ReadArchivedLaunchBinding(f.operation, tc.kind)
			if err != nil || got != tc.want || digest != sha256.Sum256([]byte(tc.raw)) {
				t.Fatalf("archived %s = %+v, %x, %v", tc.kind, got, digest, err)
			}
			if _, _, err := ReadPublishedLaunchBinding(tc.path, tc.kind); !errors.Is(err, ErrInvalid) {
				t.Fatalf("public reader accepted archived %s: %v", tc.kind, err)
			}
		}
	})
	for _, tc := range []struct {
		name   string
		change func(*testing.T, fixture)
	}{
		{"operation mode", func(t *testing.T, f fixture) {
			if err := os.Chmod(f.operation, 0o750); err != nil {
				t.Fatal(err)
			}
		}},
		{"bundle mode", func(t *testing.T, f fixture) {
			if err := os.Chmod(f.bundle, 0o750); err != nil {
				t.Fatal(err)
			}
		}},
		{"operation owner", func(t *testing.T, f fixture) {
			if err := os.Chown(f.operation, launchPublisherUID, 0); err != nil {
				t.Fatal(err)
			}
		}},
		{"bundle owner", func(t *testing.T, f fixture) {
			if err := os.Chown(f.bundle, launchPublisherUID, 0); err != nil {
				t.Fatal(err)
			}
		}},
		{"private ancestor", func(t *testing.T, f fixture) {
			if err := os.Chmod(f.parent, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"private deployment", func(t *testing.T, f fixture) {
			if err := os.Chmod(f.deployment, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"writable directory", func(t *testing.T, f fixture) {
			if err := os.Chmod(f.config, 0o775); err != nil {
				t.Fatal(err)
			}
		}},
		{"operation symlink", func(t *testing.T, f fixture) {
			if err := os.Rename(f.operation, f.operation+"-real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(f.operation+"-real", f.operation); err != nil {
				t.Fatal(err)
			}
		}},
		{"bundle symlink", func(t *testing.T, f fixture) {
			if err := os.Rename(f.bundle, f.bundle+"-real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(f.bundle+"-real", f.bundle); err != nil {
				t.Fatal(err)
			}
		}},
		{"deployment symlink", func(t *testing.T, f fixture) {
			if err := os.Rename(f.deployment, f.deployment+"-real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(f.deployment+"-real", f.deployment); err != nil {
				t.Fatal(err)
			}
		}},
		{"file symlink", func(t *testing.T, f fixture) {
			if err := os.Rename(f.center, f.center+"-real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(f.center+"-real", f.center); err != nil {
				t.Fatal(err)
			}
		}},
		{"file hard link", func(t *testing.T, f fixture) {
			if err := os.Link(f.center, f.center+"-link"); err != nil {
				t.Fatal(err)
			}
		}},
		{"file mode", func(t *testing.T, f fixture) {
			if err := os.Chmod(f.center, 0o640); err != nil {
				t.Fatal(err)
			}
		}},
		{"file owner", func(t *testing.T, f fixture) {
			if err := os.Chown(f.center, 0, launchRuntimeGID); err != nil {
				t.Fatal(err)
			}
		}},
		{"file group", func(t *testing.T, f fixture) {
			if err := os.Chown(f.center, launchPublisherUID, 0); err != nil {
				t.Fatal(err)
			}
		}},
		{"wrong kind at exact filename", func(t *testing.T, f fixture) {
			if err := os.Remove(f.center); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(f.processor, f.center); err != nil {
				t.Fatal(err)
			}
		}},
		{"noncanonical content", func(t *testing.T, f fixture) {
			if err := os.Chmod(f.center, 0o640); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.center, []byte(centerJSON+"\n"), 0o640); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(f.center, 0o440); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing exact filename", func(t *testing.T, f fixture) {
			if err := os.Rename(f.center, f.center+"-other"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tc.change(t, f)
			value, digest, err := ReadArchivedLaunchBinding(f.operation, "center")
			if !errors.Is(err, ErrInvalid) || value != (LaunchBinding{}) || digest != ([32]byte{}) {
				t.Fatalf("unsafe archive returned %+v, %x, %v", value, digest, err)
			}
		})
	}
}
