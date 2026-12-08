//go:build linux

package deploy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestComposeOfflineFenceMountSharing(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		a, b    fenceMount
		overlap bool
	}{
		{fenceMount{Type: "bind", Source: root}, fenceMount{Type: "bind", Source: child}, true},
		{fenceMount{Type: "volume", Name: "v", Source: child}, fenceMount{Type: "volume", Name: "v", Source: child}, true},
		{fenceMount{Type: "volume", Name: "v", Source: child}, fenceMount{Type: "bind", Source: root}, true},
		{fenceMount{Type: "tmpfs"}, fenceMount{Type: "bind", Source: root}, false},
	}
	for _, tc := range cases {
		got, err := fenceMountsOverlap(tc.a, tc.b)
		if err != nil || got != tc.overlap {
			t.Fatalf("mount overlap = %v, %v; want %v", got, err, tc.overlap)
		}
	}
}

func TestComposeSourceStockMountPolicy(t *testing.T) {
	work := t.TempDir()
	root := filepath.Join(work, "maintenance")
	control := filepath.Join(root, "source")
	backup := filepath.Join(root, "backup")
	for _, dir := range []string{control, backup} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(work, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	r := ComposeOfflineFenceRequest{WorkingDirectory: work, ControlConfigPath: filepath.Join(control, "source-authority.json")}
	rw, ro := true, false
	stockMount := func(writable *bool) fenceRuntimeMount {
		return fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: root}, Destination: "/var/lib/houfeng-maintenance", RW: writable}
	}
	observation := func(service string, mounts ...fenceRuntimeMount) fenceObservation {
		o := fenceObservation{anchor: fenceContainer{Service: service}, mounts: mounts}
		for _, m := range mounts {
			o.anchor.Mounts = append(o.anchor.Mounts, m.fenceMount)
		}
		return o
	}
	for _, tc := range []struct {
		name    string
		request ComposeOfflineFenceRequest
		source  bool
		project []fenceObservation
		foreign []fenceObservation
		accept  bool
	}{
		{"stock services", r, true, []fenceObservation{
			observation("houfeng-storage-init", stockMount(&rw)),
			observation("houfeng-secrets-init", stockMount(&rw)),
			observation("houfeng-db-init", stockMount(&rw)),
			observation("houfeng-record-authority", stockMount(&rw)),
			observation("houfeng-local-namespace-init", stockMount(&ro)),
			observation("backup", fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: backup}, Destination: "/backup", RW: &rw}),
		}, nil, true},
		{"ordinary remains strict", r, false, []fenceObservation{observation("houfeng-db-init", stockMount(&rw))}, nil, false},
		{"custom config remains strict", ComposeOfflineFenceRequest{WorkingDirectory: work, ControlConfigPath: filepath.Join(control, "custom.json")}, true, []fenceObservation{observation("houfeng-db-init", stockMount(&rw))}, nil, false},
		{"unexpected service", r, true, []fenceObservation{observation("other", stockMount(&rw))}, nil, false},
		{"missing mapping", r, true, []fenceObservation{observation("houfeng-db-init")}, nil, false},
		{"wrong access", r, true, []fenceObservation{observation("houfeng-db-init", stockMount(&ro))}, nil, false},
		{"namespace writable", r, true, []fenceObservation{observation("houfeng-local-namespace-init", stockMount(&rw))}, nil, false},
		{"unknown access", r, true, []fenceObservation{observation("houfeng-db-init", stockMount(nil))}, nil, false},
		{"duplicate", r, true, []fenceObservation{observation("houfeng-db-init", stockMount(&rw), stockMount(&rw))}, nil, false},
		{"wrong destination", r, true, []fenceObservation{observation("houfeng-db-init", fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: root}, Destination: "/other", RW: &rw})}, nil, false},
		{"source child", r, true, []fenceObservation{observation("houfeng-db-init", stockMount(&rw), fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: control}, Destination: "/other"})}, nil, false},
		{"source alias", r, true, []fenceObservation{observation("houfeng-db-init", fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: alias}, Destination: "/var/lib/houfeng-maintenance", RW: &rw})}, nil, false},
		{"volume shadow", r, true, []fenceObservation{observation("houfeng-db-init", stockMount(&rw), fenceRuntimeMount{fenceMount: fenceMount{Type: "volume", Name: "v", Source: backup}, Destination: "/var/lib"})}, nil, false},
		{"tmpfs shadow", r, true, []fenceObservation{{anchor: fenceContainer{Service: "houfeng-db-init"}, mounts: []fenceRuntimeMount{stockMount(&rw)}, tmpfs: map[string]string{"/var/lib/houfeng-maintenance/source": ""}}}, nil, false},
		{"tmpfs mount shadow", r, true, []fenceObservation{observation("houfeng-db-init", stockMount(&rw), fenceRuntimeMount{fenceMount: fenceMount{Type: "tmpfs"}, Destination: "/var/lib/houfeng-maintenance/source"})}, nil, false},
		{"unrelated tmpfs", r, true, []fenceObservation{{anchor: fenceContainer{Service: "houfeng-db-init"}, mounts: []fenceRuntimeMount{stockMount(&rw)}, tmpfs: map[string]string{"/var/lib/houfeng/secrets": ""}}}, nil, true},
		{"foreign root", r, true, []fenceObservation{observation("houfeng-db-init", stockMount(&rw))}, []fenceObservation{observation("foreign", fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: backup}})}, false},
		{"foreign shared volume", r, true, []fenceObservation{observation("db", fenceRuntimeMount{fenceMount: fenceMount{Type: "volume", Name: "shared", Source: backup}, Destination: "/db"})}, []fenceObservation{observation("foreign", fenceRuntimeMount{fenceMount: fenceMount{Type: "volume", Name: "shared", Source: work}})}, false},
		{"foreign maintenance without project mounts", r, true, []fenceObservation{observation("db")}, []fenceObservation{observation("foreign", fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: root}})}, false},
		{"foreign maintenance child without project mounts", r, true, []fenceObservation{observation("db")}, []fenceObservation{observation("foreign", fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: backup}})}, false},
		{"project unrelated sibling", r, true, []fenceObservation{observation("db", fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: backup}, Destination: "/backup"})}, nil, true},
		{"foreign control without project mounts", r, true, []fenceObservation{observation("db")}, []fenceObservation{observation("foreign", fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: control}})}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cfg *SourceMaintenanceConfig
			if tc.source {
				cfg = &SourceMaintenanceConfig{portableGuard: true}
			}
			err := fenceSourceMounts(tc.request, tc.project, tc.foreign, cfg)
			if (err == nil) != tc.accept {
				t.Fatalf("mount policy error = %v, accept %v", err, tc.accept)
			}
		})
	}
}

func TestComposeSourceRejectsSymlinkLayout(t *testing.T) {
	work := t.TempDir()
	actual := filepath.Join(work, "actual")
	if err := os.MkdirAll(filepath.Join(actual, "source"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(actual, filepath.Join(work, "maintenance")); err != nil {
		t.Fatal(err)
	}
	r := ComposeOfflineFenceRequest{WorkingDirectory: work, ControlConfigPath: filepath.Join(work, "maintenance", "source", "source-authority.json")}
	if err := fenceSourceMounts(r, nil, nil, &SourceMaintenanceConfig{portableGuard: true}); err == nil {
		t.Fatal("accepted symlink maintenance root")
	}
	if err := os.Remove(filepath.Join(work, "maintenance")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(work, "maintenance"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(actual, "source"), filepath.Join(work, "maintenance", "source")); err != nil {
		t.Fatal(err)
	}
	if err := fenceSourceMounts(r, nil, nil, &SourceMaintenanceConfig{portableGuard: true}); err == nil {
		t.Fatal("accepted symlink source child")
	}
}
