//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/sourceretirement"
)

var errSourceRestore = errors.New("source Compose restore could not verify the exact recovery")

type sourceRestoreRequest struct {
	Version              int    `json:"version"`
	CaptureID            string `json:"capture_id"`
	EnrollmentRecoveryID string `json:"enrollment_recovery_id"`
	BirthExpectation     string `json:"birth_expectation"`
	Target               string `json:"target"`
	Project              string `json:"project"`
	ImageID              string `json:"image_id"`
	ReaderDatabaseURL    string `json:"reader_database_url"`
}

type sourceRestoreIntent struct {
	Version       int    `json:"version"`
	RecoveryID    string `json:"recovery_id"`
	RequestDigest string `json:"request_digest"`
	ArchiveDigest string `json:"archive_digest"`
}

func readSourceRestoreRequest(path string, o Options) (sourceRestoreRequest, [32]byte, Options, error) {
	var request sourceRestoreRequest
	var digest [32]byte
	if !sourceCapturePath(path) || privateRecoveryDirectory(filepath.Dir(path)) != nil {
		return request, digest, o, errSourceRestore
	}
	body, err := readPrivateRecoveryFile(path, 16<<10)
	if err != nil || json.Unmarshal(body, &request) != nil {
		return sourceRestoreRequest{}, digest, o, errSourceRestore
	}
	canonical, err := json.Marshal(request)
	if err != nil || !bytes.Equal(append(canonical, '\n'), body) || request.Version != 1 ||
		!sourceCaptureIDPattern.MatchString(request.CaptureID) || request.CaptureID == "00000000-0000-0000-0000-000000000000" ||
		!sourceCaptureEnrollmentPattern.MatchString(request.EnrollmentRecoveryID) || request.BirthExpectation != "never-installed" ||
		!sourceCapturePath(request.Target) || !sourceCaptureProjectPattern.MatchString(request.Project) || !immutableImagePattern.MatchString(request.ImageID) ||
		o.ProjectDir != request.Target || o.ProjectName != "" && o.ProjectName != request.Project || o.TargetImageID != "" && o.TargetImageID != request.ImageID {
		return sourceRestoreRequest{}, digest, o, errSourceRestore
	}
	if _, err := platformmigrate.ParseSourceAuthorityPostgresConfig(request.ReaderDatabaseURL); err != nil {
		return sourceRestoreRequest{}, digest, o, errSourceRestore
	}
	o.ProjectName, o.TargetImageID = request.Project, request.ImageID
	return request, sha256.Sum256(body), o, nil
}

func sourceRestoreLock(ctx context.Context, target string, run func() (Report, error)) (Report, error) {
	fd, err := unix.Open(target+".houfeng-source-restore.lock", unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return Report{}, errSourceRestore
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode != unix.S_IFREG|0600 || st.Uid != 0 || st.Nlink != 1 {
		return Report{}, errSourceRestore
	}
	for {
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if err != unix.EWOULDBLOCK && err != unix.EINTR {
			return Report{}, errSourceRestore
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Report{}, ctx.Err()
		case <-timer.C:
		}
	}
	return run()
}

func sourceRestoreIntentPath(requestFile string, r sourceRestoreRequest) string {
	name := sha256.Sum256([]byte(r.Target))
	return filepath.Join(filepath.Dir(requestFile), "restore-"+r.CaptureID+"-"+hex.EncodeToString(name[:16])+".json")
}

// loadOrCreateSourceRestoreIntent runs under the target controller lock. The
// original RID and input digest survive every partial database operation.
func loadOrCreateSourceRestoreIntent(path string, requestDigest [32]byte, archiveDigest string, create bool) (sourceRestoreIntent, error) {
	var intent sourceRestoreIntent
	want := hex.EncodeToString(requestDigest[:])
	body, err := readPrivateRecoveryFile(path, 4096)
	if err == nil {
		if json.Unmarshal(body, &intent) != nil {
			return sourceRestoreIntent{}, errSourceRestore
		}
		canonical, err := json.Marshal(intent)
		if err != nil || !bytes.Equal(append(canonical, '\n'), body) || intent.Version != 1 ||
			!sourceCaptureIDPattern.MatchString(intent.RecoveryID) || intent.RequestDigest != want || intent.ArchiveDigest != archiveDigest {
			return sourceRestoreIntent{}, errSourceRestore
		}
		return intent, nil
	}
	if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) || !create {
		return sourceRestoreIntent{}, errSourceRestore
	}
	rid, err := restoreNewUUID()
	if err != nil {
		return sourceRestoreIntent{}, errSourceRestore
	}
	intent = sourceRestoreIntent{Version: 1, RecoveryID: rid, RequestDigest: want, ArchiveDigest: archiveDigest}
	if err := restoreWriteJSON(filepath.Dir(path), filepath.Base(path), intent, 0600); err != nil {
		return sourceRestoreIntent{}, errSourceRestore
	}
	return intent, nil
}

func sourceRestoreOpenW2(ctx context.Context, dataSource string) (*pgxpool.Pool, error) {
	config, err := platformmigrate.ParseSourceAuthorityPostgresConfig(dataSource)
	if err != nil {
		return nil, errSourceRestore
	}
	platformmigrate.PinSourceRecoverySession(config)
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errSourceRestore
	}
	return pool, nil
}

func sourceRestoreDomain(d recordbackup.ComposeSourceDomain) sourceretirement.DomainIdentity {
	return sourceretirement.DomainIdentity{ID: d.ID, SystemIdentifier: d.SystemIdentifier, DatabaseOID: d.DatabaseOID, DatabaseName: d.DatabaseName, Epoch: uint64(d.Epoch)}
}

func sourceRestoreCaptureDomain(d recordbackup.ComposeSourceDomain) sourceCaptureDomain {
	return sourceCaptureDomain{ID: d.ID, SystemIdentifier: d.SystemIdentifier, DatabaseOID: d.DatabaseOID, DatabaseName: d.DatabaseName, Epoch: uint64(d.Epoch)}
}

func sourceRestoreValidateArchive(ctx context.Context, o Options, r sourceRestoreRequest) (recordbackup.ComposeSourceBundleSummary, sourceretirement.RecoveryCapture, error) {
	var capture sourceretirement.RecoveryCapture
	summary, err := recordbackup.OpenComposeSourceBundle(ctx, o.Archive, "", o.IdentityPath)
	if err != nil || summary.Source.CaptureID != r.CaptureID || summary.Source.Purpose != "final_transfer" || summary.Source.PredecessorGeneration != 1 {
		return recordbackup.ComposeSourceBundleSummary{}, capture, errSourceRestore
	}
	witness := sourceRestoreDomain(summary.Source.Witness)
	pool, err := sourceRestoreOpenW2(ctx, r.ReaderDatabaseURL)
	if err != nil {
		return recordbackup.ComposeSourceBundleSummary{}, capture, err
	}
	defer pool.Close()
	var reader bool
	if err := pool.QueryRow(ctx, `select session_user=current_user and exists
		(select 1 from public.source_authority_principals where principal=session_user and purpose='reader' and recovery_id is null)`).Scan(&reader); err != nil || !reader {
		return recordbackup.ComposeSourceBundleSummary{}, capture, errSourceRestore
	}
	authority, err := sourceretirement.NewAuthority(pool, witness)
	if err != nil {
		return recordbackup.ComposeSourceBundleSummary{}, capture, errSourceRestore
	}
	capture, err = authority.ReadRecoveryCapture(ctx, r.CaptureID)
	if err != nil || !sourceRestoreArchiveMatches(summary, capture) {
		return recordbackup.ComposeSourceBundleSummary{}, sourceretirement.RecoveryCapture{}, errSourceRestore
	}
	return summary, capture, nil
}

func sourceRestoreArchiveMatches(summary recordbackup.ComposeSourceBundleSummary, capture sourceretirement.RecoveryCapture) bool {
	source := summary.Source
	return capture.CaptureID == source.CaptureID && capture.Purpose == source.Purpose && capture.Generation == uint64(source.PredecessorGeneration) &&
		capture.DeploymentID == summary.Bundle.Identity.DeploymentID && capture.Application == sourceRestoreDomain(source.Application) && capture.Witness == sourceRestoreDomain(source.Witness) &&
		summary.Bundle.ManifestSHA256 == hex.EncodeToString(capture.ManifestDigest[:]) && summary.CiphertextSHA256 == hex.EncodeToString(capture.CiphertextDigest[:]) &&
		source.StoppedWriterProofSHA256 == hex.EncodeToString(capture.StoppedWriterDigest[:]) && source.RecoveryInventorySHA256 == hex.EncodeToString(capture.InventoryDigest[:])
}

func sourceRestoreEnvURL(name string) string {
	return strings.TrimSpace(os.Getenv(name))
}
