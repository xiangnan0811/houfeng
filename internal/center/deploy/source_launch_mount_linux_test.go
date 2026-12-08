//go:build linux

package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceLaunchMountObservation(t *testing.T) {
	request := ComposeOfflineFenceRequest{WorkingDirectory: "/srv/houfeng"}
	ro, rw := false, true
	mount := fenceRuntimeMount{
		fenceMount:  fenceMount{Type: "bind", Source: "/srv/houfeng/data/center-config"},
		Destination: sourceLaunchDestination, RW: &ro,
	}
	image := "sha256:" + strings.Repeat("a", 64)
	observations := func() []fenceObservation {
		return []fenceObservation{
			{anchor: fenceContainer{Service: "houfeng", ID: strings.Repeat("b", 64), Image: image}, mounts: []fenceRuntimeMount{mount}},
			{anchor: fenceContainer{Service: "houfeng-content-processor", ID: strings.Repeat("c", 64), Image: image}, mounts: []fenceRuntimeMount{mount}},
		}
	}
	cases := []struct {
		name string
		edit func([]fenceObservation) []fenceObservation
		want error
	}{
		{"stock", func(v []fenceObservation) []fenceObservation { return v }, nil},
		{"missing processor", func(v []fenceObservation) []fenceObservation { return v[:1] }, errSourceLaunchNonStock},
		{"missing pair", func(v []fenceObservation) []fenceObservation { return nil }, errSourceLaunchNonStock},
		{"pair and one-off", func(v []fenceObservation) []fenceObservation { one := v[0]; one.oneOff = true; return append(v, one) }, nil},
		{"one-off only", func(v []fenceObservation) []fenceObservation { v[0].oneOff = true; return v[:1] }, errSourceLaunchNonStock},
		{"one-off cannot replace processor", func(v []fenceObservation) []fenceObservation { v[1].oneOff = true; return v }, errSourceLaunchNonStock},
		{"duplicate service", func(v []fenceObservation) []fenceObservation { return append(v, v[0]) }, errComposeOfflineFence},
		{"same container", func(v []fenceObservation) []fenceObservation { v[1].anchor.ID = v[0].anchor.ID; return v }, errComposeOfflineFence},
		{"short container id", func(v []fenceObservation) []fenceObservation { v[0].anchor.ID = "abc"; return v }, errComposeOfflineFence},
		{"different image", func(v []fenceObservation) []fenceObservation {
			v[1].anchor.Image = "sha256:" + strings.Repeat("d", 64)
			return v
		}, errComposeOfflineFence},
		{"tag image", func(v []fenceObservation) []fenceObservation { v[0].anchor.Image = "example:latest"; return v }, errComposeOfflineFence},
		{"short image", func(v []fenceObservation) []fenceObservation { v[0].anchor.Image = "sha256:abc"; return v }, errComposeOfflineFence},
		{"wrong source", func(v []fenceObservation) []fenceObservation {
			v[0].mounts[0].Source = "/srv/houfeng/data/other"
			return v
		}, errSourceLaunchNonStock},
		{"wrong destination", func(v []fenceObservation) []fenceObservation {
			v[1].mounts[0].Destination = sourceLaunchDestination + "-other"
			return v
		}, errSourceLaunchNonStock},
		{"writable", func(v []fenceObservation) []fenceObservation { v[1].mounts[0].RW = &rw; return v }, errComposeOfflineFence},
		{"unknown access", func(v []fenceObservation) []fenceObservation { v[0].mounts[0].RW = nil; return v }, errComposeOfflineFence},
		{"volume", func(v []fenceObservation) []fenceObservation { v[0].mounts[0].Type = "volume"; return v }, errSourceLaunchNonStock},
		{"duplicate mount", func(v []fenceObservation) []fenceObservation { v[0].mounts = append(v[0].mounts, mount); return v }, errComposeOfflineFence},
		{"non-stock and writable", func(v []fenceObservation) []fenceObservation {
			v[0].mounts[0].Source = "/custom"
			v[1].mounts[0].RW = &rw
			return v
		}, errComposeOfflineFence},
		{"missing processor and writable", func(v []fenceObservation) []fenceObservation { v[0].mounts[0].RW = &rw; return v[:1] }, errComposeOfflineFence},
		{"nested mount shadow", func(v []fenceObservation) []fenceObservation {
			v[1].mounts = append(v[1].mounts, fenceRuntimeMount{Destination: sourceLaunchDestination + "/center.json"})
			return v
		}, errComposeOfflineFence},
		{"parent mount shadow", func(v []fenceObservation) []fenceObservation {
			v[0].mounts = append(v[0].mounts, fenceRuntimeMount{Destination: "/run/houfeng"})
			return v
		}, errComposeOfflineFence},
		{"tmpfs shadow", func(v []fenceObservation) []fenceObservation {
			v[1].tmpfs = map[string]string{sourceLaunchDestination + "/child": ""}
			return v
		}, errComposeOfflineFence},
		{"unrelated tmpfs", func(v []fenceObservation) []fenceObservation {
			v[1].tmpfs = map[string]string{"/var/lib/houfeng/processor-workspace": ""}
			return v
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := tc.edit(observations())
			got, err := sourceLaunchMountObservation(request, project)
			if !errors.Is(err, tc.want) {
				t.Fatalf("observation error = %v, want %v", err, tc.want)
			}
			if tc.want == errSourceLaunchNonStock {
				if _, err := observeSourceLaunchTarget(request, project); err != errSourceLaunchNonStock {
					t.Fatalf("observe error = %v, want unchanged sentinel", err)
				}
			}
			if tc.want == nil && (got.ImageID != image || got.CenterContainerID != strings.Repeat("b", 64) || got.ProcessorContainerID != strings.Repeat("c", 64) || got.Directory != mount.Source || got.Destination != sourceLaunchDestination) {
				t.Fatalf("unexpected target: %+v", got)
			}
		})
	}
}

func TestSourceLaunchDirectoryRevalidation(t *testing.T) {
	// /tmp is normally writable by other users and deliberately fails the
	// production protected-ancestor check. /run is root-owned and protected.
	if os.Geteuid() != 0 {
		t.Skip("requires root to create an isolated protected directory under /run")
	}
	work, err := os.MkdirTemp("/run", "houfeng-source-launch-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	if err := os.Chmod(work, 0o755); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(work, "data", "center-config")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	device, inode, err := sourceLaunchDirectoryIdentity(directory)
	if err != nil {
		t.Fatalf("observe protected directory: %v", err)
	}
	target := sourceLaunchTarget{Directory: directory, Device: device, Inode: inode}
	if err := target.revalidateDirectory(); err != nil {
		t.Fatalf("revalidate original: %v", err)
	}
	if err := os.Rename(directory, directory+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := target.revalidateDirectory(); err == nil {
		t.Fatal("accepted replacement directory")
	}
}

func TestObserveSourceLaunchTargetRejectsUnsafeHostDirectory(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to create an isolated protected directory under /run")
	}
	work, err := os.MkdirTemp("/run", "houfeng-source-launch-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	if err := os.Chmod(work, 0o755); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(work, "data", "center-config")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	ro := false
	mount := fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: directory}, Destination: sourceLaunchDestination, RW: &ro}
	image := "sha256:" + strings.Repeat("a", 64)
	project := []fenceObservation{
		{anchor: fenceContainer{Service: "houfeng", ID: strings.Repeat("b", 64), Image: image}, mounts: []fenceRuntimeMount{mount}},
		{anchor: fenceContainer{Service: "houfeng-content-processor", ID: strings.Repeat("c", 64), Image: image}, mounts: []fenceRuntimeMount{mount}},
	}
	request := ComposeOfflineFenceRequest{WorkingDirectory: work}
	if _, err := observeSourceLaunchTarget(request, project); err != nil {
		t.Fatalf("observe protected directory: %v", err)
	}
	if err := os.Chmod(directory, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := observeSourceLaunchTarget(request, project); !errors.Is(err, errComposeOfflineFence) || errors.Is(err, errSourceLaunchNonStock) {
		t.Fatalf("unsafe directory error = %v, want strict fence error", err)
	}
	if err := os.Remove(directory); err != nil {
		t.Fatal(err)
	}
	if _, err := observeSourceLaunchTarget(request, project); !errors.Is(err, errComposeOfflineFence) || errors.Is(err, errSourceLaunchNonStock) {
		t.Fatalf("missing directory error = %v, want strict fence error", err)
	}
}
