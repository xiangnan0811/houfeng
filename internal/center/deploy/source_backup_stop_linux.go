//go:build linux

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"houfeng/internal/center/sourceretirement"
)

// sourceBackupStockDatabase checks the original stock recipe and physical mounts.
// Callers must have verified the original recipe and container anchors first.
func sourceBackupStockDatabase(ctx context.Context, r ComposeOfflineFenceRequest, original fenceContainer) (fenceObservation, string, error) {
	db, err := fenceInspect(ctx, r.DatabaseContainerID)
	if err != nil || original.ID != r.DatabaseContainerID || original.Service != "db" || !fenceSameAnchors(original, db.anchor) || db.anchor.Restart.Name != "no" || (db.state != "running" && db.state != "exited") || !strings.HasPrefix(original.Image, "sha256:") || !fenceID.MatchString(strings.TrimPrefix(original.Image, "sha256:")) {
		return fenceObservation{}, "", errComposeOfflineFence
	}
	data := filepath.Join(r.WorkingDirectory, "data", "postgres")
	if resolved, err := filepath.EvalSymlinks(data); err != nil || resolved != data {
		return fenceObservation{}, "", errComposeOfflineFence
	}
	if sourceBackupValidateStockMounts(db, data) != nil {
		return fenceObservation{}, "", errComposeOfflineFence
	}
	// Project only fixed markers: Docker must never return environment values.
	body, err := fenceDocker(ctx, "inspect", "--format", sourceBackupRecipeTemplate, r.DatabaseContainerID)
	if err != nil || !sourceBackupValidRecipeMarkers(string(body)) {
		return fenceObservation{}, "", errComposeOfflineFence
	}
	if len(db.mounts) == 1 && db.state == "running" {
		// The trusted postgres image supplies stat. Root retains the container's
		// existing scoped capabilities, including access to mode-0400 secrets.
		metadata, err := fenceDocker(ctx, "exec", "--user", "0:0", "--env", "LC_ALL=C", r.DatabaseContainerID, "/usr/bin/stat", "--format=%F", "--", "/run", "/run/secrets", "/run/secrets/postgres_bootstrap_password")
		if err != nil || !sourceBackupValidSecretMetadata(metadata) {
			return fenceObservation{}, "", errComposeOfflineFence
		}
	}
	return db, data, nil
}

const sourceBackupRecipeTemplate = `
{{- if eq (json .Config.Entrypoint) "[\"docker-entrypoint.sh\"]" }}E{{ else }}X{{ end -}}
{{- if eq (json .Config.Cmd) "[\"postgres\"]" }}C{{ else }}X{{ end -}}
{{- if eq .Config.Image "postgres:16.12" }}I{{ else }}X{{ end -}}
{{- range .Config.Env -}}
	{{- $key := index (split . "=") 0 -}}
	{{- if eq $key "PGDATA" -}}
		{{- if eq . "PGDATA=/var/lib/postgresql/data" }}P{{ else }}X{{ end -}}
	{{- else if eq $key "POSTGRES_PASSWORD_FILE" -}}
		{{- if eq . "POSTGRES_PASSWORD_FILE=/run/secrets/postgres_bootstrap_password" }}F{{ else }}X{{ end -}}
	{{- else if eq $key "POSTGRES_USER" -}}
		{{- if eq . "POSTGRES_USER=postgres" }}U{{ else }}X{{ end -}}
	{{- else if eq $key "POSTGRES_DB" -}}
		{{- if eq . "POSTGRES_DB=houfeng" }}D{{ else }}X{{ end -}}
	{{- else if or (eq $key "PG_MAJOR") (eq $key "PG_VERSION") (eq $key "PG_SHA256") -}}
	{{- else if or (eq (index (split $key "POSTGRES_") 0) "") (eq (index (split $key "PG") 0) "") -}}
		X
	{{- end -}}
{{- end -}}`

func sourceBackupValidSecretMetadata(metadata []byte) bool {
	return strings.TrimSpace(string(metadata)) == "directory\ndirectory\nregular file"
}

func sourceBackupValidRecipeMarkers(markers string) bool {
	markers = strings.TrimSpace(markers)
	for _, marker := range "ECIPFUD" {
		if strings.Count(markers, string(marker)) != 1 {
			return false
		}
	}
	return len(markers) == len("ECIPFUD")
}

func sourceBackupValidateStockMounts(db fenceObservation, data string) error {
	if len(db.tmpfs) != 0 {
		return errComposeOfflineFence
	}
	found, secret := false, false
	for _, mount := range db.mounts {
		switch mount.Destination {
		case "/var/lib/postgresql/data":
			if found || mount.Type != "bind" || mount.Source != data || mount.RW == nil || !*mount.RW {
				return errComposeOfflineFence
			}
			found = true
		case "/run/secrets/postgres_bootstrap_password":
			if secret || mount.Type != "bind" || mount.RW == nil || *mount.RW || !filepath.IsAbs(mount.Source) || filepath.Clean(mount.Source) != mount.Source {
				return errComposeOfflineFence
			}
			resolved, err := filepath.EvalSymlinks(mount.Source)
			info, statErr := os.Lstat(mount.Source)
			if err != nil || resolved != mount.Source || statErr != nil || !info.Mode().IsRegular() {
				return errComposeOfflineFence
			}
			secret = true
		default:
			return errComposeOfflineFence
		}
	}
	if !found {
		return errComposeOfflineFence
	}
	return nil
}

func sourceBackupPostgresControl(ctx context.Context, image, data string, application sourceretirement.DomainIdentity) error {
	mount := "type=bind,src=" + data + ",dst=/var/lib/postgresql/data,readonly"
	args := []string{"run", "--rm", "--pull=never", "--network=none", "--read-only", "--user=999:999", "-e", "LC_ALL=C", "--mount", mount}
	settingArgs := append(append([]string(nil), args...), "--entrypoint", "postgres", image, "-D", "/var/lib/postgresql/data", "-C", "listen_addresses")
	setting, err := fenceDocker(ctx, settingArgs...)
	if err != nil || strings.TrimSpace(string(setting)) != "" {
		return errComposeOfflineFence
	}
	control, err := sourceBackupReadPostgresControl(ctx, image, data)
	if err != nil {
		return errComposeOfflineFence
	}
	return sourceBackupValidateControl(control, application.SystemIdentifier)
}

// sourceBackupVerifyPostgresIdentity permits crash recovery; the final stop
// separately requires the clean-shutdown state and socket-only setting.
func sourceBackupVerifyPostgresIdentity(ctx context.Context, image, data, expectedSystemID string) error {
	control, err := sourceBackupReadPostgresControl(ctx, image, data)
	if err != nil {
		return errComposeOfflineFence
	}
	return sourceBackupParseControl(control, expectedSystemID, false)
}

func sourceBackupReadPostgresControl(ctx context.Context, image, data string) ([]byte, error) {
	mount := "type=bind,src=" + data + ",dst=/var/lib/postgresql/data,readonly"
	return fenceDocker(ctx, "run", "--rm", "--pull=never", "--network=none", "--read-only", "--user=999:999", "-e", "LC_ALL=C", "--mount", mount, "--entrypoint", "pg_controldata", image, "/var/lib/postgresql/data")
}

func sourceBackupValidateControl(control []byte, expectedSystemID string) error {
	return sourceBackupParseControl(control, expectedSystemID, true)
}

func sourceBackupParseControl(control []byte, expectedSystemID string, requireClean bool) error {
	var systemID, state string
	var sawSystem, sawState bool
	for _, line := range strings.Split(string(control), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "Database system identifier":
			if sawSystem {
				return errComposeOfflineFence
			}
			sawSystem = true
			systemID = strings.TrimSpace(value)
		case "Database cluster state":
			if sawState {
				return errComposeOfflineFence
			}
			sawState = true
			state = strings.TrimSpace(value)
		}
	}
	if !sawSystem || !sawState || expectedSystemID == "" || systemID != expectedSystemID || state == "" || (requireClean && state != "shut down") {
		return errComposeOfflineFence
	}
	return nil
}

// sourceBackupStopDatabase requires a previously persisted operation intent and
// joined capture clients. The durable PGDATA setting is read independently via
// the original pinned image after a clean stop, including on exact replay.
func sourceBackupStopDatabase(ctx context.Context, r SourceBackupRequest, original fenceContainer, inventoryDigest [32]byte) ([32]byte, error) {
	var zero [32]byte
	db, data, err := sourceBackupStockDatabase(ctx, r.Fence, original)
	if err != nil || inventoryDigest == zero {
		return zero, errComposeOfflineFence
	}
	if db.state == "running" {
		result, err := fenceDocker(ctx, "exec", "--user", "postgres", r.Fence.DatabaseContainerID, "psql", "-X", "-qAt", "-w", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", "select system_identifier::text from pg_catalog.pg_control_system()")
		if err != nil || strings.TrimSpace(string(result)) != r.Application.SystemIdentifier {
			return zero, errComposeOfflineFence
		}
		if _, err = fenceDocker(ctx, "exec", "--user", "postgres", r.Fence.DatabaseContainerID, "psql", "-X", "-qAt", "-w", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", `alter system set listen_addresses = ''`); err != nil {
			return zero, errComposeOfflineFence
		}
		if _, err = fenceDocker(ctx, "stop", "--time", "60", r.Fence.DatabaseContainerID); err != nil {
			return zero, errComposeOfflineFence
		}
	}
	db, _, err = sourceBackupStockDatabase(ctx, r.Fence, original)
	if err != nil || db.state != "exited" || sourceBackupPostgresControl(ctx, original.Image, data, r.Application) != nil {
		return zero, errComposeOfflineFence
	}
	// The proof deliberately contains no process time or newly generated values,
	// so a later exact replay derives the same digest from physical facts.
	proof := struct {
		Version         int
		Request         SourceBackupRequest
		DatabaseImage   string
		InventoryDigest [32]byte
		PGDATA          string
		ListenAddresses string
		ControlState    string
	}{1, r, original.Image, inventoryDigest, data, "", "shut down"}
	body, err := json.Marshal(proof)
	if err != nil {
		return zero, errComposeOfflineFence
	}
	return sha256.Sum256(body), nil
}
