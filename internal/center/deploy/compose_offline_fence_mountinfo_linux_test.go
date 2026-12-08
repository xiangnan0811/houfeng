//go:build linux

package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFenceMountResolverBackingAliases(t *testing.T) {
	// ID 4 is hidden by ID 5 at the same target. The escaped root and
	// target represent a maintenance directory whose name contains a space.
	info := []byte("1 0 8:1 / / rw - ext4 /dev/root rw\n" +
		"2 1 8:1 /srv/maintenance\\040dir /inspection rw - ext4 /dev/root rw\n" +
		"3 1 8:1 /srv/maintenance\\040dir/source /source-alias rw - ext4 /dev/root rw\n" +
		"4 1 8:1 /unrelated /overlay rw - ext4 /dev/root rw\n" +
		"5 1 8:1 /srv/maintenance\\040dir/source /overlay rw - ext4 /dev/root rw\n" +
		"6 1 8:2 /private /srv/maintenance\\040dir/source/nested rw - ext4 /dev/other rw\n" +
		"7 1 8:2 /private/child /nested-alias rw - ext4 /dev/other rw\n" +
		"8 1 0:5 net:[4026531833] /run/docker/netns/default rw - nsfs nsfs rw\n")
	ids := map[string]uint64{
		"/srv/maintenance dir":               1,
		"/srv/maintenance dir/source":        1,
		"/srv/maintenance dir/source/nested": 6,
		"/inspection":                        2,
		"/inspection/source":                 2,
		"/source-alias":                      3,
		"/source-alias/child":                3,
		"/overlay":                           5,
		"/nested-alias":                      7,
		"/unrelated":                         1,
		"/run/docker/netns/default":          8,
	}
	r, err := fenceParseMountResolver(info, func(path string) (uint64, error) {
		id, ok := ids[path]
		if !ok {
			return 0, errComposeOfflineFence
		}
		return id, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, a, b string
		want       bool
	}{
		{"exact maintenance alias", "/srv/maintenance dir", "/inspection", true},
		{"source alias", "/srv/maintenance dir", "/source-alias", true},
		{"source subtree alias", "/srv/maintenance dir/source", "/source-alias/child", true},
		{"alias ancestor", "/srv/maintenance dir/source", "/inspection", true},
		{"current overlaid mount", "/srv/maintenance dir/source", "/overlay", true},
		{"hidden mount ignored", "/unrelated", "/overlay", false},
		{"nested backing device", "/srv/maintenance dir/source", "/nested-alias", true},
		{"unrelated directory", "/srv/maintenance dir/source", "/unrelated", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.overlap(tc.a, tc.b)
			if err != nil || got != tc.want {
				t.Fatalf("overlap = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
	if _, err := r.overlap("/srv/maintenance dir/source", "/missing"); err == nil {
		t.Fatal("accepted an unresolved mount")
	}
	if _, err := r.overlap("/srv/maintenance dir/source", "/run/docker/netns/default"); err == nil {
		t.Fatal("accepted a selected mount with a non-path root")
	}
}

func TestComposeSourceStockInventoryPhysicalAliases(t *testing.T) {
	work := filepath.Join(t.TempDir(), "work dir")
	root := filepath.Join(work, "maintenance")
	control := filepath.Join(root, "source")
	alias := filepath.Join(work, "inspection")
	sourceAlias := filepath.Join(work, "source-alias")
	unrelated := filepath.Join(work, "unrelated")
	for _, path := range []string{control, alias, sourceAlias, unrelated} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	escape := strings.NewReplacer(`\`, `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`)
	info := fmt.Sprintf("1 0 8:1 / / rw - ext4 /dev/root rw\n2 1 8:1 %s %s rw - ext4 /dev/root rw\n3 1 8:1 %s %s rw - ext4 /dev/root rw\n", escape.Replace(root), escape.Replace(alias), escape.Replace(control), escape.Replace(sourceAlias))
	load := func() (*fenceMountResolver, error) {
		return fenceParseMountResolver([]byte(info), func(path string) (uint64, error) {
			switch {
			case fencePathWithin(alias, path):
				return 2, nil
			case fencePathWithin(sourceAlias, path):
				return 3, nil
			default:
				return 1, nil
			}
		})
	}
	r := ComposeOfflineFenceRequest{WorkingDirectory: work, ControlConfigPath: filepath.Join(control, "source-authority.json")}
	rw := true
	stock := fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: root}, Destination: "/var/lib/houfeng-maintenance", RW: &rw}
	project := []fenceObservation{{anchor: fenceContainer{Service: "houfeng-db-init", Mounts: []fenceMount{stock.fenceMount}}, mounts: []fenceRuntimeMount{stock}}}
	for _, tc := range []struct {
		name, foreign string
		accept        bool
	}{
		{"maintenance alias", alias, false},
		{"source alias", sourceAlias, false},
		{"unrelated", unrelated, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			foreign := []fenceObservation{{anchor: fenceContainer{Mounts: []fenceMount{{Type: "bind", Source: tc.foreign}}}}}
			err := fenceSourceMountsWithResolver(r, project, foreign, &SourceMaintenanceConfig{portableGuard: true}, load)
			if (err == nil) != tc.accept {
				t.Fatalf("inventory error = %v; accept %v", err, tc.accept)
			}
		})
	}
	project[0].mounts = append(project[0].mounts, fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: sourceAlias}, Destination: "/other"})
	if err := fenceSourceMountsWithResolver(r, project, nil, &SourceMaintenanceConfig{portableGuard: true}, load); err == nil {
		t.Fatal("accepted an extra project bind of the source alias")
	}
}

func TestComposeSourceCustomInventoryPhysicalAliases(t *testing.T) {
	work := t.TempDir()
	root := filepath.Join(work, "maintenance")
	control := filepath.Join(root, "source")
	alias := filepath.Join(work, "inspection")
	aliasControl := filepath.Join(alias, "source")
	unrelated := filepath.Join(work, "unrelated")
	for _, path := range []string{control, aliasControl, unrelated} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	info := fmt.Sprintf("1 0 8:1 / / rw - ext4 /dev/root rw\n2 1 8:1 %s %s rw - ext4 /dev/root rw\n", root, alias)
	load := func() (*fenceMountResolver, error) {
		return fenceParseMountResolver([]byte(info), func(path string) (uint64, error) {
			if fencePathWithin(alias, path) {
				return 2, nil
			}
			return 1, nil
		})
	}
	portable := &SourceMaintenanceConfig{portableGuard: true}
	legacy := &SourceMaintenanceConfig{}
	canonical := ComposeOfflineFenceRequest{WorkingDirectory: work, ControlConfigPath: filepath.Join(control, "source-authority.json")}
	aliased := ComposeOfflineFenceRequest{WorkingDirectory: work, ControlConfigPath: filepath.Join(aliasControl, "source-authority.json")}
	custom := ComposeOfflineFenceRequest{WorkingDirectory: work, ControlConfigPath: filepath.Join(unrelated, "custom.json")}
	rw := true
	projectMount := func(path string) []fenceObservation {
		m := fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: path}, Destination: "/var/lib/houfeng-maintenance", RW: &rw}
		return []fenceObservation{{anchor: fenceContainer{Service: "houfeng-db-init", Mounts: []fenceMount{m.fenceMount}}, mounts: []fenceRuntimeMount{m}}}
	}
	foreignMount := func(path string) []fenceObservation {
		return []fenceObservation{{anchor: fenceContainer{Mounts: []fenceMount{{Type: "bind", Source: path}}}}}
	}
	for _, tc := range []struct {
		name             string
		request          ComposeOfflineFenceRequest
		cfg              *SourceMaintenanceConfig
		project, foreign []fenceObservation
		accept           bool
	}{
		{"aliased project control", aliased, portable, projectMount(control), nil, false},
		{"aliased stock mount has no exception", aliased, portable, projectMount(root), nil, false},
		{"aliased foreign control", aliased, portable, nil, foreignMount(control), false},
		{"legacy aliased control", aliased, legacy, nil, foreignMount(control), false},
		{"legacy aliased project control", aliased, legacy, projectMount(control), nil, false},
		{"legacy canonical has no exception", canonical, legacy, projectMount(root), nil, false},
		{"legacy canonical custom inventory", canonical, legacy, projectMount(unrelated), nil, true},
		{"custom disjoint mount", custom, portable, projectMount(control), nil, true},
		{"custom disjoint foreign", custom, legacy, nil, foreignMount(control), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fenceSourceMountsWithResolver(tc.request, tc.project, tc.foreign, tc.cfg, load)
			if (err == nil) != tc.accept {
				t.Fatalf("inventory error = %v; accept %v", err, tc.accept)
			}
		})
	}
}

func TestComposeOrdinaryInventoryDoesNotLoadMountResolver(t *testing.T) {
	root := t.TempDir()
	r := ComposeOfflineFenceRequest{ControlConfigPath: filepath.Join(root, "source.json")}
	load := func() (*fenceMountResolver, error) {
		t.Fatal("ordinary inventory loaded the source mount resolver")
		return nil, nil
	}
	if err := fenceSourceMountsWithResolver(r, nil, nil, nil, load); err != nil {
		t.Fatal(err)
	}
}
