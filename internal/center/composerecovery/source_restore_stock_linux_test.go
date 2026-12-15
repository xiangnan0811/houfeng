//go:build linux

package composerecovery

import (
	"path/filepath"
	"testing"
)

func TestSourceRestoreStockDatabaseMounts(t *testing.T) {
	stock := sourceRestoreStock{}
	stock.p.Target = "/var/lib/houfeng-restored"
	pgdata := sourceRestoreStockMount{
		Type: "bind", Source: filepath.Join(stock.p.Target, "data/postgres"),
		Destination: "/var/lib/postgresql/data", RW: true,
	}
	secret := sourceRestoreStockMount{
		Type: "bind", Source: "/var/lib/docker/compose/bootstrap-secret",
		Destination: "/run/secrets/postgres_bootstrap_password",
	}
	writableSecret := secret
	writableSecret.RW = true
	unknownSecret := secret
	unknownSecret.Destination = "/run/secrets/unexpected"
	cases := []struct {
		name   string
		mounts []sourceRestoreStockMount
		ok     bool
	}{
		{"environment-projected bootstrap secret", []sourceRestoreStockMount{pgdata}, true},
		{"read-only bootstrap secret bind", []sourceRestoreStockMount{pgdata, secret}, true},
		{"writable bootstrap secret bind", []sourceRestoreStockMount{pgdata, writableSecret}, false},
		{"duplicate bootstrap secret bind", []sourceRestoreStockMount{pgdata, secret, secret}, false},
		{"unexpected secret bind", []sourceRestoreStockMount{pgdata, unknownSecret}, false},
		{"missing original database bind", []sourceRestoreStockMount{secret}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := stock.mounts(sourceRestoreStockContainer{Mounts: tc.mounts}, "db", sourceRestoreStockLive)
			if (err == nil) != tc.ok {
				t.Fatalf("stock DB mount qualification error = %v, want acceptance %v", err, tc.ok)
			}
		})
	}
}

func TestSourceRestoreStockRestartBackoffStillAllowsOwnershipCheck(t *testing.T) {
	stock := sourceRestoreStock{}
	stock.p.Target = "/var/lib/houfeng-restored"
	container := sourceRestoreStockContainer{Mounts: []sourceRestoreStockMount{
		{Type: "bind", Source: filepath.Join(stock.p.Target, "data/attachments"), Destination: "/var/lib/houfeng/attachments", RW: true},
		{Type: "bind", Source: filepath.Join(stock.p.Target, "maintenance/backup"), Destination: "/run/houfeng-backup"},
		{Type: "bind", Source: filepath.Join(stock.p.Target, "data/center-config"), Destination: "/run/houfeng/records-authority"},
		{Type: "bind", Source: filepath.Join(stock.p.Target, "optional-secrets/s3"), Destination: "/run/houfeng/optional-secrets/s3"},
		{Type: "bind", Source: filepath.Join(stock.p.Target, "optional-secrets/comparison-keyring"), Destination: "/run/houfeng/optional-secrets/comparison-keyring"},
	}}
	container.State.Running = true
	container.State.Restarting = true
	if err := stock.mounts(container, "houfeng", sourceRestoreStockOwned); err != nil {
		t.Fatalf("restart backoff hid owned Center bind mounts: %v", err)
	}
	if err := stock.mounts(container, "houfeng", sourceRestoreStockLive); err == nil {
		t.Fatal("restart backoff passed the live Center secret check without a PID")
	}
	container.Mounts[0].Source = filepath.Join(stock.p.Target, "data/other-attachments")
	if err := stock.mounts(container, "houfeng", sourceRestoreStockOwned); err == nil {
		t.Fatal("restart backoff waived the Center attachment bind identity")
	}
}
