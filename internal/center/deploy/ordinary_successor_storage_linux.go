//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
)

const ordinaryS3SecretMount = "/run/houfeng/optional-secrets/s3"

type ordinaryAttachmentStorage struct {
	backend, mountSource         string
	endpoint, bucket, secure     string
	accessKeyFile, secretKeyFile string
}

func ordinaryAttachmentStorageFromRecipe(recipe ordinaryNamespaceRecipe) (ordinaryAttachmentStorage, error) {
	value := func(name string) string {
		if entry := recipe.Environment[name]; entry != nil {
			return *entry
		}
		return ""
	}
	storage := ordinaryAttachmentStorage{backend: value("HOUFENG_ATTACHMENT_BLOB_BACKEND")}
	var target string
	var readOnly bool
	switch storage.backend {
	case "local":
		target = value("HOUFENG_ATTACHMENT_BLOB_ROOT")
		if target != composeNamespaceRoot {
			return ordinaryAttachmentStorage{}, errOrdinaryUpgrade
		}
	case "s3":
		target, readOnly = ordinaryS3SecretMount, true
		storage.endpoint = value("HOUFENG_ATTACHMENT_S3_ENDPOINT")
		storage.bucket = value("HOUFENG_ATTACHMENT_S3_BUCKET")
		storage.secure = value("HOUFENG_ATTACHMENT_S3_SECURE")
		storage.accessKeyFile = value("HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE")
		storage.secretKeyFile = value("HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE")
		if storage.endpoint == "" || storage.bucket == "" || storage.accessKeyFile == "" || storage.secretKeyFile == "" {
			return ordinaryAttachmentStorage{}, errOrdinaryUpgrade
		}
	default:
		return ordinaryAttachmentStorage{}, errOrdinaryUpgrade
	}
	for _, volume := range recipe.Volumes {
		if volume.Target != target {
			continue
		}
		if storage.mountSource != "" || volume.Type != "bind" || volume.ReadOnly != readOnly || !filepath.IsAbs(volume.Source) || filepath.Clean(volume.Source) != volume.Source || volume.Source == "/" {
			return ordinaryAttachmentStorage{}, errOrdinaryUpgrade
		}
		storage.mountSource = volume.Source
	}
	if storage.mountSource == "" {
		return ordinaryAttachmentStorage{}, errOrdinaryUpgrade
	}
	return storage, nil
}

// Read only the selected storage configuration. Never request the full
// environment or read the credential files through Docker.
func ordinaryReadAttachmentRecipe(ctx context.Context, containerID string) (ordinaryNamespaceRecipe, error) {
	const env = `{{range .Config.Env}}{{$key := index (split . "=") 0}}{{if or (eq $key "HOUFENG_ATTACHMENT_BLOB_BACKEND" "HOUFENG_ATTACHMENT_BLOB_ROOT" "HOUFENG_RECORD_DELETION_WORKER_WIRED") (eq $key "HOUFENG_ATTACHMENT_S3_ENDPOINT" "HOUFENG_ATTACHMENT_S3_BUCKET" "HOUFENG_ATTACHMENT_S3_SECURE") (eq $key "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE" "HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE")}}{{json .}}{{println}}{{end}}{{end}}`
	const mounts = `{{range .Mounts}}{{if eq .Destination "/var/lib/houfeng/attachments" "/run/houfeng/optional-secrets/s3"}}{{json .}}{{println}}{{end}}{{end}}`
	if !fenceID.MatchString(containerID) {
		return ordinaryNamespaceRecipe{}, errOrdinaryUpgrade
	}
	body, err := fenceDocker(ctx, "inspect", "--format", env+mounts, containerID)
	if err != nil {
		return ordinaryNamespaceRecipe{}, err
	}
	recipe := ordinaryNamespaceRecipe{Environment: map[string]*string{}}
	for _, line := range bytes.Split(bytes.TrimSpace(body), []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		if line[0] == '"' {
			var setting string
			if json.Unmarshal(line, &setting) != nil {
				return ordinaryNamespaceRecipe{}, errOrdinaryUpgrade
			}
			key, value, ok := strings.Cut(setting, "=")
			if !ok || recipe.Environment[key] != nil {
				return ordinaryNamespaceRecipe{}, errOrdinaryUpgrade
			}
			recipe.Environment[key] = &value
		} else {
			var mount struct {
				Type, Source, Destination string
				RW                        bool
			}
			if json.Unmarshal(line, &mount) != nil {
				return ordinaryNamespaceRecipe{}, errOrdinaryUpgrade
			}
			recipe.Volumes = append(recipe.Volumes, ordinaryRecipeVolume{Type: mount.Type, Source: mount.Source, Target: mount.Destination, ReadOnly: !mount.RW})
		}
	}
	return recipe, nil
}

// Historical PDF workspaces used the Center's OS temporary directory. The
// supported processors kept record data in memory, so a private container
// temporary directory is sufficient even if an empty workspace survived.
func ordinaryLegacyCenterPrivateTemp(ctx context.Context, inventory fenceJournal, center ordinaryNamespaceRecipe) error {
	if value := center.Environment["TMPDIR"]; value != nil && *value != "" {
		return errOrdinaryUpgrade
	}
	overlapsTemp := func(target string) bool {
		if !filepath.IsAbs(target) || filepath.Clean(target) != target {
			return true
		}
		return target == "/" || target == "/tmp" || strings.HasPrefix(target, "/tmp/")
	}
	for _, volume := range center.Volumes {
		if volume.Type != "tmpfs" && overlapsTemp(volume.Target) {
			return errOrdinaryUpgrade
		}
	}
	var anchor fenceContainer
	for _, container := range inventory.Containers {
		if container.Service == "houfeng" {
			if anchor.ID != "" {
				return errOrdinaryUpgrade
			}
			anchor = container
		}
	}
	observed, err := fenceInspect(ctx, anchor.ID)
	if err != nil || observed.state != "running" || !fenceSameAnchors(anchor, observed.anchor) {
		return errOrdinaryUpgrade
	}
	for _, mount := range observed.mounts {
		if mount.Type != "tmpfs" && overlapsTemp(mount.Destination) {
			return errOrdinaryUpgrade
		}
	}
	// Emit only a marker, never unrelated environment values.
	const env = `{{range .Config.Env}}{{if and (eq (index (split . "=") 0) "TMPDIR") (ne . "TMPDIR=")}}X{{end}}{{end}}`
	value, err := fenceDocker(ctx, "inspect", "--format", env, anchor.ID)
	if err != nil || strings.TrimSpace(string(value)) != "" {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryReadAttachmentStorage(ctx context.Context, containerID string) (ordinaryAttachmentStorage, error) {
	recipe, err := ordinaryReadAttachmentRecipe(ctx, containerID)
	if err != nil {
		return ordinaryAttachmentStorage{}, err
	}
	return ordinaryAttachmentStorageFromRecipe(recipe)
}

func ordinaryWorkerAttachmentStorage(recipe ordinaryNamespaceRecipe) (ordinaryAttachmentStorage, error) {
	// The worker's local namespace root is fixed by its executable and bind.
	if backend := recipe.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"]; backend != nil && *backend == "local" {
		copyEnv := make(map[string]*string, len(recipe.Environment)+1)
		for key, value := range recipe.Environment {
			copyEnv[key] = value
		}
		root := composeNamespaceRoot
		copyEnv["HOUFENG_ATTACHMENT_BLOB_ROOT"] = &root
		recipe.Environment = copyEnv
	}
	return ordinaryAttachmentStorageFromRecipe(recipe)
}

func ordinaryVerifySuccessorStorage(ctx context.Context, inventory fenceJournal, services ordinaryUpgradeServiceRecipes, current ...bool) error {
	return ordinaryVerifySuccessorStorageWithReader(ctx, inventory, services, ordinaryReadAttachmentRecipe, current...)
}

func ordinaryVerifySuccessorStorageWithReader(ctx context.Context, inventory fenceJournal, services ordinaryUpgradeServiceRecipes, readRecipe func(context.Context, string) (ordinaryNamespaceRecipe, error), current ...bool) error {
	center, err := ordinaryAttachmentStorageFromRecipe(services.Center)
	processor, processorErr := ordinaryAttachmentStorageFromRecipe(services.Processor)
	namespace, namespaceErr := ordinaryNamespaceMountsFromRecipe(services.Namespace)
	if err != nil || processorErr != nil || namespaceErr != nil || center != processor || namespace.backend != center.backend || (center.backend == "local" && namespace.blobRoot != center.mountSource) {
		return errOrdinaryUpgrade
	}
	if len(current) > 0 && current[0] {
		worker, workerErr := ordinaryWorkerAttachmentStorage(services.Worker)
		if workerErr != nil || worker != center {
			return errOrdinaryUpgrade
		}
	}
	for _, service := range []string{"houfeng", "houfeng-content-processor"} {
		var id string
		for _, container := range inventory.Containers {
			if container.Service == service {
				if id != "" {
					return errOrdinaryUpgrade
				}
				id = container.ID
			}
		}
		recipe, readErr := readRecipe(ctx, id)
		observed, err := ordinaryAttachmentStorageFromRecipe(recipe)
		if readErr != nil || err != nil || observed != center {
			return errOrdinaryUpgrade
		}
	}
	if len(current) > 0 && current[0] {
		var workerID string
		for _, container := range inventory.Containers {
			if container.Service == "houfeng-record-deletion-worker" {
				if workerID != "" {
					return errOrdinaryUpgrade
				}
				workerID = container.ID
			}
		}
		if workerID != "" {
			recipe, readErr := readRecipe(ctx, workerID)
			if readErr != nil {
				return errOrdinaryUpgrade
			}
			worker, workerErr := ordinaryWorkerAttachmentStorage(recipe)
			if workerErr != nil || worker != center {
				legacyC84 := len(current) > 1 && current[1]
				wired := recipe.Environment["HOUFENG_RECORD_DELETION_WORKER_WIRED"]
				backend := recipe.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"]
				if !legacyC84 || center.backend != "s3" || wired == nil || *wired != "true" || backend == nil || *backend != "s3" {
					return errOrdinaryUpgrade
				}
				for _, key := range []string{"HOUFENG_ATTACHMENT_S3_ENDPOINT", "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE", "HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE", "HOUFENG_ATTACHMENT_S3_BUCKET", "HOUFENG_ATTACHMENT_S3_SECURE"} {
					if recipe.Environment[key] != nil {
						return errOrdinaryUpgrade
					}
				}
				for _, mount := range recipe.Volumes {
					if mount.Target == ordinaryS3SecretMount {
						return errOrdinaryUpgrade
					}
				}
			}
		}
	}
	return nil
}
