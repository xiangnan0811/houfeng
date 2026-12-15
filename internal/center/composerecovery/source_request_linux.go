//go:build linux

package composerecovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/sourceretirement"
)

var errSourceCaptureRequest = errors.New("source capture request is invalid or not private")

var sourceCaptureIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var sourceCaptureProjectPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
var sourceCaptureHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var sourceCaptureEnrollmentPattern = regexp.MustCompile(`^[a-z0-9_-]{1,128}$`)

type sourceCaptureDomain struct {
	ID               string `json:"id"`
	SystemIdentifier string `json:"system_identifier"`
	DatabaseOID      uint32 `json:"database_oid"`
	DatabaseName     string `json:"database_name"`
	Epoch            uint64 `json:"epoch"`
}

func (d sourceCaptureDomain) domain() sourceretirement.DomainIdentity {
	return sourceretirement.DomainIdentity{ID: d.ID, SystemIdentifier: d.SystemIdentifier, DatabaseOID: d.DatabaseOID, DatabaseName: d.DatabaseName, Epoch: d.Epoch}
}

func (d sourceCaptureDomain) valid() bool {
	id, err := strconv.ParseUint(d.SystemIdentifier, 10, 64)
	return strings.HasPrefix(d.ID, "rd-") && sourceCaptureHashPattern.MatchString(strings.TrimPrefix(d.ID, "rd-")) &&
		err == nil && id != 0 && strconv.FormatUint(id, 10) == d.SystemIdentifier && d.DatabaseOID != 0 &&
		d.DatabaseName != "" && len(d.DatabaseName) <= 63 && utf8.ValidString(d.DatabaseName) && !strings.ContainsRune(d.DatabaseName, 0) && d.Epoch != 0 && d.Epoch <= math.MaxInt64
}

// sourceCaptureRequest pins operator expectations. None of its values establish
// source eligibility; the fence participant must compare them to live evidence.
type sourceCaptureRequest struct {
	Version               int                 `json:"version"`
	CaptureID             string              `json:"capture_id"`
	Purpose               string              `json:"purpose"`
	BirthExpectation      string              `json:"birth_expectation"`
	EnrollmentRequestFile string              `json:"enrollment_request_file"`
	ControlConfigPath     string              `json:"control_config_path"`
	EnrollmentRecoveryID  string              `json:"enrollment_recovery_id"`
	Project               string              `json:"project"`
	WorkingDirectory      string              `json:"working_directory"`
	DatabaseContainerID   string              `json:"database_container_id"`
	ControllerImageID     string              `json:"controller_image_id"`
	ImageID               string              `json:"image_id"`
	DatabaseImageID       string              `json:"database_image_id"`
	DeploymentID          string              `json:"deployment_id"`
	Application           sourceCaptureDomain `json:"application"`
	Witness               sourceCaptureDomain `json:"witness"`
}

func sameSourceCaptureFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Uid == b.Uid &&
		a.Gid == b.Gid && a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func sourceCapturePath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && path != "/" && !strings.ContainsRune(path, 0)
}

func decodeSourceCaptureRequest(body []byte) (sourceCaptureRequest, error) {
	var request sourceCaptureRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if dec.Decode(&request) != nil {
		return sourceCaptureRequest{}, errSourceCaptureRequest
	}
	canonical, err := json.Marshal(request)
	if err != nil || !bytes.Equal(append(canonical, '\n'), body) || request.Version != 1 ||
		!sourceCaptureIDPattern.MatchString(request.CaptureID) || request.CaptureID == "00000000-0000-0000-0000-000000000000" ||
		(request.Purpose != "backup" && request.Purpose != "final_transfer") || request.BirthExpectation != "never-installed" ||
		!sourceCaptureProjectPattern.MatchString(request.Project) || !sourceCaptureHashPattern.MatchString(request.DatabaseContainerID) ||
		!strings.HasPrefix(request.ImageID, "sha256:") || !sourceCaptureHashPattern.MatchString(strings.TrimPrefix(request.ImageID, "sha256:")) ||
		!strings.HasPrefix(request.DatabaseImageID, "sha256:") || !sourceCaptureHashPattern.MatchString(strings.TrimPrefix(request.DatabaseImageID, "sha256:")) ||
		!strings.HasPrefix(request.ControllerImageID, "sha256:") || !sourceCaptureHashPattern.MatchString(strings.TrimPrefix(request.ControllerImageID, "sha256:")) ||
		!strings.HasPrefix(request.DeploymentID, "dp-") || !sourceCaptureHashPattern.MatchString(strings.TrimPrefix(request.DeploymentID, "dp-")) ||
		!request.Application.valid() || !request.Witness.valid() || request.Application.ID == request.Witness.ID ||
		request.Application.SystemIdentifier == request.Witness.SystemIdentifier || !sourceCaptureEnrollmentPattern.MatchString(request.EnrollmentRecoveryID) ||
		!sourceCapturePath(request.EnrollmentRequestFile) || !sourceCapturePath(request.ControlConfigPath) || !sourceCapturePath(request.WorkingDirectory) {
		return sourceCaptureRequest{}, errSourceCaptureRequest
	}
	return request, nil
}

// Read the root-owned request through its private, pinned parent and check the
// named file and parent again after the bounded read.
func readSourceCaptureRequest(path string) (sourceCaptureRequest, [32]byte, error) {
	var zero [32]byte
	if os.Getuid() != 0 || os.Geteuid() != 0 || !sourceCapturePath(path) {
		return sourceCaptureRequest{}, zero, errSourceCaptureRequest
	}
	openParent := func() (int, error) {
		return unix.Openat2(unix.AT_FDCWD, filepath.Dir(path), &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	}
	parent, err := openParent()
	if err != nil {
		return sourceCaptureRequest{}, zero, errSourceCaptureRequest
	}
	defer unix.Close(parent)
	var parentStat unix.Stat_t
	if unix.Fstat(parent, &parentStat) != nil || parentStat.Uid != 0 || parentStat.Mode&07777 != 0700 || parentStat.Nlink == 0 {
		return sourceCaptureRequest{}, zero, errSourceCaptureRequest
	}
	fd, err := unix.Openat2(parent, filepath.Base(path), &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return sourceCaptureRequest{}, zero, errSourceCaptureRequest
	}
	file := os.NewFile(uintptr(fd), "source capture request")
	defer file.Close()
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Uid != 0 ||
		(before.Mode&07777 != 0600 && before.Mode&07777 != 0400) || before.Nlink != 1 || before.Size <= 0 || before.Size > 16384 {
		return sourceCaptureRequest{}, zero, errSourceCaptureRequest
	}
	body, err := io.ReadAll(io.LimitReader(file, 16385))
	if err != nil || int64(len(body)) != before.Size || unix.Fstat(fd, &after) != nil ||
		unix.Fstatat(parent, filepath.Base(path), &named, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		!sameSourceCaptureFile(before, after) || !sameSourceCaptureFile(before, named) {
		return sourceCaptureRequest{}, zero, errSourceCaptureRequest
	}
	current, err := openParent()
	if err != nil {
		return sourceCaptureRequest{}, zero, errSourceCaptureRequest
	}
	var currentStat unix.Stat_t
	unchanged := unix.Fstat(current, &currentStat) == nil && currentStat.Dev == parentStat.Dev && currentStat.Ino == parentStat.Ino && currentStat.Mode == parentStat.Mode && currentStat.Uid == parentStat.Uid
	unix.Close(current)
	if !unchanged {
		return sourceCaptureRequest{}, zero, errSourceCaptureRequest
	}
	request, err := decodeSourceCaptureRequest(body)
	if err != nil {
		return sourceCaptureRequest{}, zero, err
	}
	return request, sha256.Sum256(body), nil
}
