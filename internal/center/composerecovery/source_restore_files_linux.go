//go:build linux

package composerecovery

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/deploy"
	"houfeng/internal/center/recordauthority"
)

// sourceRestoreStageFiles runs only after the coordinator has read back the
// exact closed C85 stage and selected the persistent recovery credentials.
// The input is a private bind mount, never a command argument or a log entry.
func sourceRestoreStageFiles(ctx context.Context, p sourceRestorePrepared, readerURL string, previousCenter, previousProcessor, center, processor []byte, binding recordauthority.ComposeRecoveryCredentialBinding, authorityPassword string) error {
	if ctx == nil || !p.validIdentity() || p.checkBtrfsRoots(p.deployment()) != nil || p.RecoveryID == "" || p.TargetImage == "" || p.Summary.Source.PredecessorGeneration < 1 || binding.RecoveryID != p.RecoveryID || binding.Generation != uint64(p.Summary.Source.PredecessorGeneration+1) || binding.Application.ID != p.Application.ID || binding.Application.SystemIdentifier != p.Application.SystemIdentifier || binding.Application.DatabaseOID != p.Application.DatabaseOID || binding.Application.DatabaseName != p.Application.DatabaseName || binding.Application.Epoch != uint64(p.Application.Epoch) || binding.Witness.ID != p.Summary.Source.Witness.ID || binding.Witness.SystemIdentifier != p.Summary.Source.Witness.SystemIdentifier || binding.Witness.DatabaseOID != p.Summary.Source.Witness.DatabaseOID || binding.Witness.DatabaseName != p.Summary.Source.Witness.DatabaseName || binding.Witness.Epoch != uint64(p.Summary.Source.Witness.Epoch) || binding.ApplicationManifest == [32]byte{} || binding.CredentialManifest == [32]byte{} || readerURL == "" || authorityPassword == "" || privateRecoveryDirectory(p.directory()) != nil {
		return errSourceRestore
	}
	input := deploy.SourceRecoveryFilesInput{Version: 1, ReaderURL: readerURL, PreviousCenter: previousCenter, PreviousProcessor: previousProcessor, Center: center, Processor: processor, Binding: binding, AuthorityPassword: authorityPassword}
	body, err := json.Marshal(input)
	if err != nil || len(body) == 0 || len(body) > 128<<10 {
		return errSourceRestore
	}
	defer clear(body)
	file, err := os.CreateTemp(p.directory(), ".source-files-input-")
	if err != nil {
		return errSourceRestore
	}
	name := file.Name()
	defer os.Remove(name)
	if file.Chown(10002, 10002) != nil || file.Chmod(0400) != nil {
		file.Close()
		return errSourceRestore
	}
	_, err = file.Write(body)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errSourceRestore
	}

	maintenance := filepath.Join(p.deployment(), "maintenance")
	data := filepath.Join(p.deployment(), "data")
	admin := "/usr/local/bin/houfeng-record-platform-admin"
	if p.Version == 2 {
		if err := backupfence.PrepareRecovery(filepath.Join(maintenance, "backup"), p.Btrfs.Binding, p.Btrfs.Device); err != nil {
			return errSourceRestore
		}
	}
	if _, err = docker(ctx, "run", "--rm", "--pull=never", "--network=none", "--user=0:0", "--read-only", "--cap-drop=ALL", "--cap-add=CHOWN", "--cap-add=DAC_OVERRIDE", "--cap-add=FOWNER", "--security-opt=no-new-privileges", "--mount", restoreDockerMount(maintenance, "/var/lib/houfeng-maintenance", false), "--entrypoint", admin, p.TargetImage, "deploy-prepare-storage", "--scope", "compose"); err != nil {
		return errSourceRestore
	}
	inputMount := restoreDockerMount(name, "/run/houfeng/source-restore-files/input.json", true)
	// Host networking gives the participant the same W2 endpoint selected by
	// the protected request; the isolated APP database is not attached to it.
	args := []string{"run", "--rm", "--pull=never", "--network=host", "--user=10002:10002", "--group-add=10001", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--mount", inputMount, "--mount", restoreDockerMount(maintenance, "/var/lib/houfeng-maintenance", false), "--mount", restoreDockerMount(filepath.Join(data, "center-config"), "/var/lib/houfeng/center-config", false), "--mount", restoreDockerMount(filepath.Join(data, "records-authority", "public"), "/var/lib/houfeng/records-authority/public", true), "--mount", restoreDockerMount(filepath.Join(data, "records-authority", "private"), "/var/lib/houfeng/records-authority/private", false)}
	// Stock authority services can read the existing data mount. Supply only
	// named TLS files from that mount to this otherwise narrowly scoped worker.
	parsed, parseErr := url.Parse(readerURL)
	if parseErr != nil {
		return errSourceRestore
	}
	query, parseErr := url.ParseQuery(parsed.RawQuery)
	if parseErr != nil {
		return errSourceRestore
	}
	seen := make(map[string]bool)
	for _, key := range []string{"sslrootcert", "sslcert", "sslkey"} {
		path := query.Get(key)
		const root = "/var/lib/houfeng/"
		if !strings.HasPrefix(path, root) || filepath.Clean(path) != path || seen[path] {
			continue
		}
		seen[path] = true
		if strings.HasPrefix(path, root+"center-config/") || strings.HasPrefix(path, root+"records-authority/public/") || strings.HasPrefix(path, root+"records-authority/private/") {
			continue
		}
		source := filepath.Join(data, strings.TrimPrefix(path, root))
		resolved, resolveErr := filepath.EvalSymlinks(source)
		if resolveErr == nil {
			resolvedData, dataErr := filepath.EvalSymlinks(data)
			info, statErr := os.Stat(resolved)
			if dataErr != nil || !strings.HasPrefix(resolved, resolvedData+string(os.PathSeparator)) || statErr != nil || !info.Mode().IsRegular() {
				return errSourceRestore
			}
			args = append(args, "--mount", restoreDockerMount(resolved, path, true))
		}
	}
	args = append(args, "--entrypoint", admin, p.TargetImage, "source-restore-files")
	if _, err = docker(ctx, args...); err != nil {
		return errSourceRestore
	}
	if _, err = docker(ctx, "run", "--rm", "--pull=never", "--network=none", "--user=0:0", "--read-only", "--cap-drop=ALL", "--cap-add=CHOWN", "--cap-add=DAC_OVERRIDE", "--cap-add=FOWNER", "--security-opt=no-new-privileges", "--mount", inputMount, "--mount", restoreDockerMount(maintenance, "/work/maintenance", false), "--entrypoint", admin, p.TargetImage, "source-restore-files"); err != nil {
		return errSourceRestore
	}
	return nil
}
