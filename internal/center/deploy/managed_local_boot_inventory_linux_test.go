//go:build linux

package deploy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestManagedDependencyRootRejectsReplacementAndSeparateMount(t *testing.T) {
	if _, err := ordinaryManagedRoot("/proc", "/var/lib/postgresql/data"); err == nil {
		t.Fatal("accepted a separate filesystem for the dependency root")
	}
	dir := t.TempDir()
	root, err := ordinaryManagedRoot(dir, "/var/lib/postgresql/data")
	if err != nil {
		t.Skipf("temporary directory is not on the OS root mount: %v", err)
	}
	moved := filepath.Join(filepath.Dir(dir), "retained-root")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	replacement, err := ordinaryManagedRoot(dir, root.Destination)
	if err != nil {
		t.Fatal(err)
	}
	if replacement == root {
		t.Fatal("replacement directory retained the recorded identity")
	}
}

func TestManagedRuntimeInventoryPreservesLegacyReceiptWire(t *testing.T) {
	record := ordinaryRuntimeProofRecord{Version: 1, OperationID: "op", IntentSHA256: "digest"}
	body, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		t.Fatal("invalid receipt")
	}
	if _, ok := fields["managed_inventory"]; ok {
		t.Fatal("legacy receipt unexpectedly contains managed inventory")
	}
}

func TestManagedInventoryRejectsRuntimeDrift(t *testing.T) {
	readOnly := false
	recorded := &ordinaryManagedInventory{Version: 1}
	for _, service := range ordinaryManagedServices {
		recorded.Containers = append(recorded.Containers, ordinaryManagedContainerAnchor{
			Container: fenceContainer{ID: strings.Repeat("a", 64), Service: service, Image: "sha256:" + strings.Repeat("b", 64), Networks: []fenceNetworkAnchor{{ID: strings.Repeat("c", 64), Aliases: []string{service}}}},
			Mounts:    []fenceRuntimeMount{{fenceMount: fenceMount{Type: "bind", Source: "/state"}, Destination: "/data", RW: &readOnly}}, ConfigSHA256: strings.Repeat("d", 64),
		})
	}
	tests := map[string]struct {
		change func(*ordinaryManagedInventory)
		phase  string
	}{
		"network": {func(v *ordinaryManagedInventory) {
			v.Containers[4].Container.Networks = append(v.Containers[4].Container.Networks, fenceNetworkAnchor{ID: strings.Repeat("e", 64)})
		}, "boot-inventory-network"},
		"image": {func(v *ordinaryManagedInventory) {
			v.Containers[3].Container.Image = "sha256:" + strings.Repeat("f", 64)
		}, "boot-inventory-identity"},
		"mount access":         {func(v *ordinaryManagedInventory) { value := true; v.Containers[4].Mounts[0].RW = &value }, "boot-inventory-mounts"},
		"host configuration":   {func(v *ordinaryManagedInventory) { v.Containers[5].ConfigSHA256 = strings.Repeat("e", 64) }, "boot-inventory-config"},
		"initializer identity": {func(v *ordinaryManagedInventory) { v.Containers[2].Container.ID = strings.Repeat("e", 64) }, "boot-inventory-identity"},
	}
	body, err := json.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var live ordinaryManagedInventory
			if json.Unmarshal(body, &live) != nil || !ordinaryManagedInventoryMatches(recorded, &live) {
				t.Fatal("identical inventory rejected")
			}
			test.change(&live)
			if got := ordinaryManagedInventoryMismatch(recorded, &live); got != test.phase {
				t.Fatalf("drift phase = %q, want %q", got, test.phase)
			}
		})
	}
	if phase := ordinaryManagedInventoryMismatch(recorded, &ordinaryManagedInventory{Version: 1}); phase != "boot-inventory-receipt" {
		t.Fatalf("invalid receipt phase = %q", phase)
	}
}

func TestManagedInventoryRetainsSelectedWorker(t *testing.T) {
	intent := ordinaryUpgradeIntent{Target: ordinaryTargetIntent{WorkerSHA256: strings.Repeat("a", 64)}}
	recorded := &ordinaryManagedInventory{Version: 1}
	for i, service := range ordinarySelectedManagedServices(intent) {
		recorded.Containers = append(recorded.Containers, ordinaryManagedContainerAnchor{Container: fenceContainer{ID: fmt.Sprintf("%064x", i+1), Service: service}, ConfigSHA256: strings.Repeat("b", 64)})
	}
	live := &ordinaryManagedInventory{Version: 1, Containers: append([]ordinaryManagedContainerAnchor(nil), recorded.Containers...)}
	if !ordinaryManagedInventoryMatches(recorded, live) {
		t.Fatal("matching worker inventory rejected")
	}
	live.Containers[len(live.Containers)-1].Container.ID = strings.Repeat("c", 64)
	if ordinaryManagedInventoryMatches(recorded, live) {
		t.Fatal("worker replacement accepted")
	}
	live.Containers = live.Containers[:len(live.Containers)-1]
	if ordinaryManagedInventoryMatches(recorded, live) {
		t.Fatal("missing selected worker accepted")
	}
}

func TestManagedConfigDigestTracksSafetySettings(t *testing.T) {
	base := []byte(`{"healthcheck":{"Test":["CMD","check"]},"privileged":false,"cap_add":["NET_BIND_SERVICE"],"security_opt":["no-new-privileges"],"readonly_rootfs":true,"port_bindings":{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"8080"}]}}`)
	want, err := ordinaryManagedConfigDigest(base)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]any{
		"healthcheck":     nil,
		"privileged":      true,
		"cap_add":         []string{"SYS_ADMIN"},
		"security_opt":    []string{},
		"readonly_rootfs": false,
		"port_bindings":   map[string]any{"80/tcp": []map[string]string{{"HostIp": "0.0.0.0", "HostPort": "8080"}}},
	} {
		t.Run(name, func(t *testing.T) {
			var config map[string]any
			if err := json.Unmarshal(base, &config); err != nil {
				t.Fatal(err)
			}
			config[name] = value
			body, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := ordinaryManagedConfigDigest(body); err != nil || got == want {
				t.Fatal("safety setting drift was not detected")
			}
		})
	}
	empty, err := ordinaryManagedConfigDigest([]byte(`{"cap_add":null,"security_opt":null,"port_bindings":null}`))
	if err != nil {
		t.Fatal(err)
	}
	normalized, err := ordinaryManagedConfigDigest([]byte(`{"cap_add":[],"security_opt":[],"port_bindings":{}}`))
	if err != nil || normalized != empty {
		t.Fatal("empty Docker defaults changed the digest")
	}
	for _, invalid := range []string{`[]`, `{"privileged":"yes"}`, `{} {}`} {
		if _, err := ordinaryManagedConfigDigest([]byte(invalid)); err == nil {
			t.Fatal("invalid inspection accepted")
		}
	}
}

func TestManagedRootRejectsSeparateMountOnSameDevice(t *testing.T) {
	root := unix.Statx_t{Mask: unix.STATX_MNT_ID, Dev_major: 8, Dev_minor: 1, Mnt_id: 10}
	if !ordinaryManagedRootMountMatches(root, root) {
		t.Fatal("root mount rejected")
	}
	bind := root
	bind.Mnt_id++
	if ordinaryManagedRootMountMatches(root, bind) {
		t.Fatal("separate bind mount on the same device accepted")
	}
	other := root
	other.Dev_minor++
	if ordinaryManagedRootMountMatches(root, other) {
		t.Fatal("separate filesystem accepted")
	}
	other = root
	other.Mask = 0
	if ordinaryManagedRootMountMatches(root, other) {
		t.Fatal("missing mount identity accepted")
	}
}

func TestManagedInventorySealCodecAndIdentity(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root ownership")
	}
	intent := ordinaryUpgradeIntent{Request: ordinaryUpgradeRequest{OperationID: "op", Project: "project", WorkingDirectory: "/work", DatabaseContainerID: fmt.Sprintf("%064x", 1), TargetImageID: "sha256:" + strings.Repeat("a", 64)}, ManagedBoot: &ordinaryManagedBootBaseline{}}
	intentBody, err := json.Marshal(intent)
	if err != nil {
		t.Fatal(err)
	}
	digest := ordinaryDigestHex(intentBody)
	makeRecord := func() ordinaryManagedInventoryRecord {
		record := ordinaryManagedInventoryRecord{Version: 1, OperationID: "op", IntentSHA256: digest, Physical: intent.Physical, Inventory: ordinaryManagedInventory{Version: 1}}
		for i, service := range ordinaryManagedServices {
			image := "sha256:" + strings.Repeat("b", 64)
			if ordinaryManagedService(service) {
				image = intent.Request.TargetImageID
			}
			record.Inventory.Containers = append(record.Inventory.Containers, ordinaryManagedContainerAnchor{Container: fenceContainer{ID: fmt.Sprintf("%064x", i+1), Service: service, Project: intent.Request.Project, WorkingDirectory: intent.Request.WorkingDirectory, Image: image}, ConfigSHA256: strings.Repeat("c", 64)})
		}
		return record
	}
	tests := []struct {
		name         string
		change       func(*ordinaryManagedInventoryRecord)
		noncanonical bool
		valid        bool
	}{
		{name: "valid", valid: true},
		{name: "noncanonical", noncanonical: true},
		{name: "wrong operation", change: func(r *ordinaryManagedInventoryRecord) { r.OperationID = "other" }},
		{name: "wrong digest", change: func(r *ordinaryManagedInventoryRecord) { r.IntentSHA256 = strings.Repeat("d", 64) }},
		{name: "wrong database", change: func(r *ordinaryManagedInventoryRecord) {
			r.Inventory.Containers[0].Container.ID = strings.Repeat("e", 64)
		}},
		{name: "duplicate identity", change: func(r *ordinaryManagedInventoryRecord) {
			r.Inventory.Containers[1].Container.ID = r.Inventory.Containers[0].Container.ID
		}},
		{name: "wrong service order", change: func(r *ordinaryManagedInventoryRecord) {
			r.Inventory.Containers[1], r.Inventory.Containers[2] = r.Inventory.Containers[2], r.Inventory.Containers[1]
		}},
		{name: "wrong writer image", change: func(r *ordinaryManagedInventoryRecord) {
			r.Inventory.Containers[4].Container.Image = "sha256:" + strings.Repeat("e", 64)
		}},
		{name: "foreign project", change: func(r *ordinaryManagedInventoryRecord) { r.Inventory.Containers[3].Container.Project = "other" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fd, err := unix.Open(t.TempDir(), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(fd)
			if _, present, err := ordinaryReadManagedInventory(fd, intent, digest); err != nil || present {
				t.Fatalf("absent inventory: present=%v err=%v", present, err)
			}
			record := makeRecord()
			if tc.change != nil {
				tc.change(&record)
			}
			body, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if tc.noncanonical {
				body = append(body, '\n')
			}
			if err := ordinaryPublishOperationFile(fd, ordinaryManagedInventoryName, body); err != nil {
				t.Fatal(err)
			}
			inventory, present, err := ordinaryReadManagedInventory(fd, intent, digest)
			if !present || (err == nil) != tc.valid {
				t.Fatalf("inventory: present=%v err=%v, want valid=%v", present, err, tc.valid)
			}
			if tc.valid && ordinaryManagedInventoryIDs(inventory)["houfeng"] != record.Inventory.Containers[4].Container.ID {
				t.Fatal("selected writer identity changed")
			}
			if tc.valid {
				if err := ordinarySyncManagedInventory(fd); err != nil {
					t.Fatalf("sync readable operation directory: %v", err)
				}
				pathFD, err := unix.Openat(fd, ".", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer unix.Close(pathFD)
				if _, present, err := ordinaryReadManagedInventory(pathFD, intent, digest); err != nil || !present {
					t.Fatalf("inventory through path descriptor: present=%v err=%v", present, err)
				}
				if err := ordinarySyncManagedInventory(pathFD); err == nil {
					t.Fatal("accepted a visible inventory without syncing its operation directory")
				}
			}
		})
	}
	t.Run("unsafe file remains present", func(t *testing.T) {
		dir := t.TempDir()
		fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
		if err := os.Symlink("missing", filepath.Join(dir, ordinaryManagedInventoryName)); err != nil {
			t.Fatal(err)
		}
		if _, present, err := ordinaryReadManagedInventory(fd, intent, digest); !present || err == nil {
			t.Fatalf("unsafe inventory: present=%v err=%v", present, err)
		}
	})
}
