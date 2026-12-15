//go:build linux

package deploy

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/sourceenrollment"
	"houfeng/internal/center/sourceretirement"
)

type sourceBackupDomain struct {
	ID               string `json:"id"`
	SystemIdentifier string `json:"system_identifier"`
	DatabaseOID      uint32 `json:"database_oid"`
	DatabaseName     string `json:"database_name"`
	Epoch            uint64 `json:"epoch"`
}

func (v sourceBackupDomain) identity() sourceretirement.DomainIdentity {
	return sourceretirement.DomainIdentity{ID: v.ID, SystemIdentifier: v.SystemIdentifier, DatabaseOID: v.DatabaseOID, DatabaseName: v.DatabaseName, Epoch: v.Epoch}
}

type sourceBackupEnrollment struct {
	ConfigPath string `json:"config_path"`
	Config     struct {
		DeploymentID string             `json:"deployment_id"`
		Witness      sourceBackupDomain `json:"witness"`
		Roles        struct {
			CenterRuntime  string `json:"center_runtime"`
			PlatformAdmin  string `json:"platform_admin"`
			DeletionWorker string `json:"deletion_worker"`
			Migrator       string `json:"migrator"`
		} `json:"roles"`
		AuthorityRole string `json:"authority_role"`
		Passwords     struct {
			Runtime        string `json:"runtime"`
			PlatformAdmin  string `json:"platform_admin"`
			DeletionWorker string `json:"deletion_worker"`
			Migrator       string `json:"migrator"`
			Authority      string `json:"authority"`
		} `json:"passwords"`
		Producer struct {
			Principal string `json:"principal"`
			Password  string `json:"password"`
		} `json:"producer"`
	} `json:"config"`
	Membership struct {
		InstanceID   string `json:"instance_id"`
		DeploymentID string `json:"deployment_id"`
		ProjectID    string `json:"project_id"`
		InstanceKind string `json:"instance_kind"`
		Capability   string `json:"capability"`
	} `json:"membership"`
	Application sourceBackupDomain `json:"application"`
	Fence       struct {
		RecoveryID          string `json:"recovery_id"`
		Project             string `json:"project"`
		WorkingDirectory    string `json:"working_directory"`
		DatabaseContainerID string `json:"database_container_id"`
		ControlConfigPath   string `json:"control_config_path"`
	} `json:"fence"`
}

func (r sourceBackupEnrollment) config() sourceenrollment.Config {
	return sourceenrollment.Config{
		DeploymentID: r.Config.DeploymentID, Witness: r.Config.Witness.identity(), AuthorityRole: r.Config.AuthorityRole,
		Roles:     platformmigrate.AppRoleSetV2{CenterRuntime: r.Config.Roles.CenterRuntime, PlatformAdmin: r.Config.Roles.PlatformAdmin, DeletionWorker: r.Config.Roles.DeletionWorker, Migrator: r.Config.Roles.Migrator},
		Passwords: platformmigrate.ComposeRolePasswords{Runtime: r.Config.Passwords.Runtime, PlatformAdmin: r.Config.Passwords.PlatformAdmin, DeletionWorker: r.Config.Passwords.DeletionWorker, Migrator: r.Config.Passwords.Migrator, Authority: r.Config.Passwords.Authority},
		Producer:  platformmigrate.SourceRoleCredential{Principal: r.Config.Producer.Principal, Password: r.Config.Producer.Password},
	}
}
func (r sourceBackupEnrollment) originalFence() ComposeOfflineFenceRequest {
	return ComposeOfflineFenceRequest{RecoveryID: r.Fence.RecoveryID, Project: r.Fence.Project, WorkingDirectory: r.Fence.WorkingDirectory, DatabaseContainerID: r.Fence.DatabaseContainerID, ControlConfigPath: r.Fence.ControlConfigPath}
}

type sourceBackupSchema map[string]sourceBackupSchema

var sourceBackupDomainSchema = sourceBackupSchema{"id": nil, "system_identifier": nil, "database_oid": nil, "database_name": nil, "epoch": nil}
var sourceBackupEnrollmentSchema = sourceBackupSchema{
	"config_path": nil,
	"config": {"deployment_id": nil, "witness": sourceBackupDomainSchema,
		"roles":          {"center_runtime": nil, "platform_admin": nil, "deletion_worker": nil, "migrator": nil},
		"authority_role": nil,
		"passwords":      {"runtime": nil, "platform_admin": nil, "deletion_worker": nil, "migrator": nil, "authority": nil},
		"producer":       {"principal": nil, "password": nil}},
	"membership":  {"instance_id": nil, "deployment_id": nil, "project_id": nil, "instance_kind": nil, "capability": nil},
	"application": sourceBackupDomainSchema,
	"fence":       {"recovery_id": nil, "project": nil, "working_directory": nil, "database_container_id": nil, "control_config_path": nil},
}

// Walk the input as tokens so duplicate keys cannot be silently collapsed by
// encoding/json. Exact names and required fields match the enrollment command.
func sourceBackupCheckObject(dec *json.Decoder, schema sourceBackupSchema) error {
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return errComposeOfflineFence
	}
	seen := make(map[string]bool, len(schema))
	for dec.More() {
		token, err = dec.Token()
		name, ok := token.(string)
		if err != nil || !ok || seen[name] {
			return errComposeOfflineFence
		}
		child, ok := schema[name]
		if !ok {
			return errComposeOfflineFence
		}
		seen[name] = true
		if child != nil {
			if sourceBackupCheckObject(dec, child) != nil {
				return errComposeOfflineFence
			}
		} else {
			value, err := dec.Token()
			if err != nil || value == nil {
				return errComposeOfflineFence
			}
			if _, isDelimiter := value.(json.Delim); isDelimiter {
				return errComposeOfflineFence
			}
		}
	}
	end, err := dec.Token()
	if err != nil || end != json.Delim('}') || len(seen) != len(schema) {
		return errComposeOfflineFence
	}
	return nil
}

func sourceBackupDecodeEnrollment(body []byte) (sourceBackupEnrollment, error) {
	var request sourceBackupEnrollment
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if sourceBackupCheckObject(decoder, sourceBackupEnrollmentSchema) != nil {
		return request, errComposeOfflineFence
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return request, errComposeOfflineFence
	}
	decoder = json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil {
		return sourceBackupEnrollment{}, errComposeOfflineFence
	}
	return request, nil
}

func sourceBackupReadEnrollment(path string) (sourceBackupEnrollment, [32]byte, error) {
	var empty sourceBackupEnrollment
	const limit = 1 << 20
	before, err := os.Lstat(path)
	if err != nil || !sourceBackupPrivateInput(before) || before.Size() <= 0 || before.Size() > limit {
		return empty, [32]byte{}, errComposeOfflineFence
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return empty, [32]byte{}, errComposeOfflineFence
	}
	file := os.NewFile(uintptr(fd), "source enrollment")
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sourceBackupPrivateInput(opened) || !sourceBackupSameInput(before, opened) {
		return empty, [32]byte{}, errComposeOfflineFence
	}
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	defer clear(body)
	after, statErr := file.Stat()
	named, namedErr := os.Lstat(path)
	if err != nil || statErr != nil || namedErr != nil || !sourceBackupPrivateInput(after) || !sourceBackupPrivateInput(named) || !sourceBackupSameInput(opened, after) || !sourceBackupSameInput(opened, named) || int64(len(body)) != opened.Size() {
		return empty, [32]byte{}, errComposeOfflineFence
	}
	request, err := sourceBackupDecodeEnrollment(body)
	if err != nil {
		return empty, [32]byte{}, err
	}
	return request, sha256.Sum256(body), nil
}

func sourceBackupPrivateInput(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0 && (info.Mode().Perm() == 0o600 || info.Mode().Perm() == 0o400) && stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1
}

func sourceBackupSameInput(a, b os.FileInfo) bool {
	x, xok := a.Sys().(*syscall.Stat_t)
	y, yok := b.Sys().(*syscall.Stat_t)
	return xok && yok && x.Dev == y.Dev && x.Ino == y.Ino && x.Mode == y.Mode && x.Uid == y.Uid && x.Gid == y.Gid && x.Nlink == y.Nlink && x.Size == y.Size && x.Mtim == y.Mtim && x.Ctim == y.Ctim
}

func sourceBackupEnrollmentMatches(r SourceBackupRequest, enrollment sourceBackupEnrollment) bool {
	original := enrollment.originalFence()
	config := enrollment.config()
	return fenceRequestValid(r.Fence) && fenceRequestValid(original) && r.EnrollmentRecoveryID == original.RecoveryID && r.Fence.Project == original.Project &&
		r.Fence.WorkingDirectory == original.WorkingDirectory && r.Fence.ControlConfigPath == original.ControlConfigPath &&
		enrollment.ConfigPath == original.ControlConfigPath && enrollment.Application.identity() == r.Application &&
		r.Application.Epoch == 1 && r.Application.DatabaseName == "houfeng" && r.Application.SystemIdentifier != config.Witness.SystemIdentifier &&
		enrollment.Config.DeploymentID == r.DeploymentID && enrollment.Membership.DeploymentID == r.DeploymentID &&
		enrollment.Membership.InstanceID == "compose-center" && enrollment.Membership.ProjectID == "default" &&
		enrollment.Membership.InstanceKind == "api" && enrollment.Membership.Capability == "records.runtime" &&
		config.Roles.CenterRuntime == "houfeng_runtime" && config.Roles.PlatformAdmin == "houfeng_platform_admin" &&
		config.Roles.DeletionWorker == "houfeng_record_deletion_worker" && config.Roles.Migrator == "houfeng_migrator" &&
		config.AuthorityRole == "houfeng_records_authority" && strings.HasPrefix(r.ImageID, "sha256:") && fenceID.MatchString(strings.TrimPrefix(r.ImageID, "sha256:")) &&
		(r.Purpose == "backup" || r.Purpose == "final_transfer")
}
