package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauthority"
)

var ErrComposeSecretStage = errors.New("Compose secret staging failed")

// StageComposeSecrets verifies the current source credential set before publishing
// any of the supplied secrets to the private service staging directories.
func StageComposeSecrets(ctx context.Context, config ComposeInitConfig) error {
	if config.Validate() != nil {
		return ErrComposeSecretStage
	}
	pool, err := openComposePostgres(ctx, composePostgresEndpoint{
		Host: config.DatabaseHost, Port: config.DatabasePort, Database: config.DatabaseName,
		Role: config.BootstrapRole, Password: config.Passwords.Bootstrap,
	})
	if err != nil || pool == nil {
		if pool != nil {
			pool.Close()
		}
		return ErrComposeSecretStage
	}
	defer pool.Close()
	if err := WithComposeSourceMaintenance(ctx, pool, false, func(maintenance *SourceMaintenanceConfig) error {
		state, stateErr := recordauthority.LoadComposeState(config.AuthorityStateRoot)
		if stateErr != nil && !errors.Is(stateErr, recordauthority.ErrComposeStateAbsent) {
			return ErrComposeSecretStage
		}
		passwords := platformmigrate.ComposeRolePasswords{
			Runtime: config.Passwords.Runtime, PlatformAdmin: config.Passwords.PlatformAdmin,
			DeletionWorker: config.Passwords.DeletionWorker, Migrator: config.Passwords.Migrator,
		}
		if stateErr == nil {
			passwords.Authority = state.DatabasePassword()
		}
		if err := VerifySourceMaintenanceCredentials(ctx, pool, maintenance, config.Roles, config.AuthorityRole, passwords); err != nil {
			return ErrComposeSecretStage
		}
		files := []struct {
			path     string
			password string
			mode     os.FileMode
			group    int
		}{
			{"/state/secrets/db-init/postgres_bootstrap_password", config.Passwords.Bootstrap, 0400, 10002},
			{"/state/secrets/db-init/houfeng_runtime_password", config.Passwords.Runtime, 0400, 10002},
			{"/state/secrets/db-init/houfeng_platform_admin_password", config.Passwords.PlatformAdmin, 0400, 10002},
			{"/state/secrets/db-init/houfeng_record_deletion_worker_password", config.Passwords.DeletionWorker, 0400, 10002},
			{"/state/secrets/db-init/houfeng_migrator_password", config.Passwords.Migrator, 0400, 10002},
			{"/state/secrets/processor/houfeng_runtime_password", config.Passwords.Runtime, 0040, 10001},
			{"/state/secrets/local-namespace-init/houfeng_platform_admin_password", config.Passwords.PlatformAdmin, 0440, 10001},
		}
		for _, file := range files {
			if err := publishComposeSecret(file.path, file.password, file.mode, file.group); err != nil {
				return ErrComposeSecretStage
			}
		}
		if os.Getenv("HOUFENG_RECORD_DELETION_WORKER_WIRED") == "true" {
			if err := stageComposeWorkerSecret("/state/secrets/deletion-worker", config.Passwords.DeletionWorker, os.Getenv("HOUFENG_ATTACHMENT_BLOB_BACKEND"), 10001); err != nil {
				return ErrComposeSecretStage
			}
		}
		return nil
	}); err != nil {
		return ErrComposeSecretStage
	}
	return nil
}

// The worker directory is prepared by storage-init before the stager runs.
func stageComposeWorkerSecret(dir, password, backend string, group int) error {
	switch backend {
	case "", "local":
		return publishComposeSecret(filepath.Join(dir, "houfeng_record_deletion_worker_password"), password, 0040, group)
	case "s3":
		fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		directory := os.NewFile(uintptr(fd), dir)
		defer directory.Close()
		entries, err := directory.ReadDir(-1)
		if err != nil {
			return err
		}
		var names []string
		for _, entry := range entries {
			name := entry.Name()
			if name != "houfeng_record_deletion_worker_password" && !(strings.HasPrefix(name, ".secret-") && len(name) > len(".secret-")) {
				continue
			}
			var stat unix.Stat_t
			if err := unix.Fstatat(fd, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return err
			}
			if stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Uid != uint32(os.Geteuid()) {
				return ErrComposeSecretStage
			}
			names = append(names, name)
		}
		for _, name := range names {
			if err := unix.Unlinkat(fd, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
				_ = directory.Sync()
				return err
			}
		}
		return directory.Sync()
	default:
		return ErrComposeSecretStage
	}
}

func publishComposeSecret(path, password string, mode os.FileMode, group int) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".secret-*")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	defer file.Close()
	if err := file.Chown(-1, group); err != nil {
		return err
	}
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if _, err := file.WriteString(password); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
