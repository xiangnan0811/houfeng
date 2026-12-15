//go:build linux

package deploy

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"
)

func TestSourceBackupControlRequiresExactCleanShutdown(t *testing.T) {
	good := "Database system identifier: 123456\nDatabase cluster state: shut down\n"
	if err := sourceBackupValidateControl([]byte(good), "123456"); err != nil {
		t.Fatalf("clean control proof rejected: %v", err)
	}
	for _, input := range []string{
		"Database system identifier: 123456\nDatabase cluster state: in production\n",
		"Database system identifier: 654321\nDatabase cluster state: shut down\n",
		"Database system identifier: 123456\n",
		good + "Database cluster state: in production\n",
		"Database system identifier: \n" + good,
	} {
		if err := sourceBackupValidateControl([]byte(input), "123456"); err == nil {
			t.Fatalf("accepted invalid control proof %q", input)
		}
	}
}

func TestSourceBackupStockRecipeProjection(t *testing.T) {
	tmpl := template.Must(template.New("inspect").Funcs(template.FuncMap{
		"json":  func(v any) string { b, _ := json.Marshal(v); return string(b) },
		"split": strings.Split,
	}).Parse(sourceBackupRecipeTemplate))
	type config struct {
		Entrypoint, Cmd, Env []string
		Image                string
	}
	stock := config{
		Entrypoint: []string{"docker-entrypoint.sh"}, Cmd: []string{"postgres"}, Image: "postgres:16.12",
		Env: []string{"PGDATA=/var/lib/postgresql/data", "POSTGRES_PASSWORD_FILE=/run/secrets/postgres_bootstrap_password", "POSTGRES_USER=postgres", "POSTGRES_DB=houfeng", "PG_MAJOR=16", "UNRELATED=private-secret-value"},
	}
	tests := []struct {
		name  string
		edit  func(*config)
		valid bool
	}{
		{"stock", func(*config) {}, true},
		{"wrong entrypoint", func(c *config) { c.Entrypoint = []string{"other"} }, false},
		{"command override", func(c *config) { c.Cmd = []string{"postgres", "-c", "listen_addresses=*"} }, false},
		{"wrong image", func(c *config) { c.Image = "postgres:latest" }, false},
		{"missing password file", func(c *config) { c.Env = append(c.Env[:1], c.Env[2:]...) }, false},
		{"wrong password file", func(c *config) { c.Env[1] = "POSTGRES_PASSWORD_FILE=/other" }, false},
		{"duplicate password file", func(c *config) { c.Env = append(c.Env, c.Env[1]) }, false},
		{"password override", func(c *config) { c.Env = append(c.Env, "POSTGRES_PASSWORD=private-secret-value") }, false},
		{"postgres override", func(c *config) { c.Env = append(c.Env, "POSTGRES_INITDB_ARGS=override") }, false},
		{"pg override", func(c *config) { c.Env = append(c.Env, "PGOPTIONS=override") }, false},
		{"wrong pgdata", func(c *config) { c.Env[0] = "PGDATA=/other" }, false},
		{"duplicate pgdata", func(c *config) { c.Env = append(c.Env, c.Env[0]) }, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := stock
			c.Env = append([]string(nil), stock.Env...)
			tc.edit(&c)
			var output bytes.Buffer
			if err := tmpl.Execute(&output, struct{ Config config }{c}); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(output.String(), "private-secret-value") {
				t.Fatal("projection exposed an environment value")
			}
			if got := sourceBackupValidRecipeMarkers(output.String()); got != tc.valid {
				t.Fatalf("valid = %v, want %v (markers %q)", got, tc.valid, output.String())
			}
		})
	}
}

func TestSourceBackupStockMountLayouts(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "postgres")
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, nil, 0400); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	rw, ro := true, false
	dataMount := fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: data}, Destination: "/var/lib/postgresql/data", RW: &rw}
	secretMount := fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: secret}, Destination: "/run/secrets/postgres_bootstrap_password", RW: &ro}
	tests := []struct {
		name   string
		mounts []fenceRuntimeMount
		tmpfs  map[string]string
		valid  bool
	}{
		{"environment backed", []fenceRuntimeMount{dataMount}, nil, true},
		{"bind backed", []fenceRuntimeMount{dataMount, secretMount}, nil, true},
		{"missing data", []fenceRuntimeMount{secretMount}, nil, false},
		{"duplicate data", []fenceRuntimeMount{dataMount, dataMount}, nil, false},
		{"duplicate secret", []fenceRuntimeMount{dataMount, secretMount, secretMount}, nil, false},
		{"wrong data", []fenceRuntimeMount{{fenceMount: fenceMount{Type: "bind", Source: dir}, Destination: dataMount.Destination, RW: &rw}}, nil, false},
		{"read only data", []fenceRuntimeMount{{fenceMount: dataMount.fenceMount, Destination: dataMount.Destination, RW: &ro}}, nil, false},
		{"writable secret", []fenceRuntimeMount{dataMount, {fenceMount: secretMount.fenceMount, Destination: secretMount.Destination, RW: &rw}}, nil, false},
		{"secret symlink", []fenceRuntimeMount{dataMount, {fenceMount: fenceMount{Type: "bind", Source: link}, Destination: secretMount.Destination, RW: &ro}}, nil, false},
		{"missing secret", []fenceRuntimeMount{dataMount, {fenceMount: fenceMount{Type: "bind", Source: filepath.Join(dir, "missing")}, Destination: secretMount.Destination, RW: &ro}}, nil, false},
		{"directory secret", []fenceRuntimeMount{dataMount, {fenceMount: fenceMount{Type: "bind", Source: dir}, Destination: secretMount.Destination, RW: &ro}}, nil, false},
		{"extra mount", []fenceRuntimeMount{dataMount, {fenceMount: fenceMount{Type: "bind", Source: dir}, Destination: "/extra", RW: &ro}}, nil, false},
		{"tmpfs", []fenceRuntimeMount{dataMount}, map[string]string{"/tmp": "rw"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceBackupValidateStockMounts(fenceObservation{mounts: tc.mounts, tmpfs: tc.tmpfs}, data) == nil; got != tc.valid {
				t.Fatalf("valid = %v, want %v", got, tc.valid)
			}
		})
	}
}

func TestSourceBackupSecretMetadata(t *testing.T) {
	for _, tc := range []struct {
		metadata string
		valid    bool
	}{
		{"directory\ndirectory\nregular file\n", true},
		{"directory\ndirectory\nsymbolic link\n", false},
		{"directory\nsymbolic link\nregular file\n", false},
		{"directory\ndirectory\ndirectory\n", false},
		{"directory\ndirectory\n", false},
	} {
		if got := sourceBackupValidSecretMetadata([]byte(tc.metadata)); got != tc.valid {
			t.Fatalf("metadata %q: valid = %v, want %v", tc.metadata, got, tc.valid)
		}
	}
}

func TestSourceBackupControlIdentityAllowsCrashRecovery(t *testing.T) {
	for _, tc := range []struct {
		control, expected string
		valid             bool
	}{
		{"Database system identifier: 123456\nDatabase cluster state: in production\n", "123456", true},
		{"Database system identifier: 123456\nDatabase cluster state: in archive recovery\n", "123456", true},
		{"Database system identifier: 123456\nDatabase cluster state: shut down\n", "654321", false},
		{"Database system identifier: 123456\nDatabase cluster state: \n", "123456", false},
		{"Database system identifier: 123456\nDatabase system identifier: 123456\nDatabase cluster state: in production\n", "123456", false},
	} {
		if got := sourceBackupParseControl([]byte(tc.control), tc.expected, false) == nil; got != tc.valid {
			t.Fatalf("control %q: valid = %v, want %v", tc.control, got, tc.valid)
		}
	}
}
