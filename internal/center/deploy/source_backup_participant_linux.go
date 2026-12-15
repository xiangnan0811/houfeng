//go:build linux

package deploy

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/sourceenrollment"
	"houfeng/internal/center/sourceretirement"
)

const (
	sourceBackupAPPURL         = "HOUFENG_SOURCE_APP_BOOTSTRAP_DATABASE_URL"
	sourceBackupW2URL          = "HOUFENG_SOURCE_WITNESS_BOOTSTRAP_DATABASE_URL"
	sourceBackupProvisionerURL = "HOUFENG_SOURCE_WITNESS_PROVISIONER_DATABASE_URL"
)

type sourceBackupMessage struct {
	Action              string                            `json:"action"`
	Request             SourceBackupRequest               `json:"request"`
	RequestSHA256       string                            `json:"request_sha256"`
	Address             string                            `json:"address"`
	StoppedWriterDigest [32]byte                          `json:"stopped_writer_digest"`
	Opened              bool                              `json:"opened,omitempty"`
	Capture             *sourceretirement.RecoveryCapture `json:"capture,omitempty"`
}

type sourceBackupEvent struct {
	Evidence    *SourceActivationEvidence         `json:"evidence,omitempty"`
	Capture     *sourceretirement.RecoveryCapture `json:"capture,omitempty"`
	Ready       bool                              `json:"ready,omitempty"`
	Blocked     bool                              `json:"blocked,omitempty"`
	Opened      *bool                             `json:"opened,omitempty"`
	Observation *SourceActivationObservation      `json:"observation,omitempty"`
}

func sourceBackupPipe(f *os.File, access int) bool {
	if f == nil {
		return false
	}
	fd := f.Fd()
	flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
	var stat unix.Stat_t
	link, linkErr := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(fd), 10))
	return err == nil && linkErr == nil && strings.HasPrefix(link, "pipe:[") && strings.HasSuffix(link, "]") && flags&unix.O_ACCMODE == access && unix.Fstat(int(fd), &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFIFO
}

func sourceBackupTrustedParent(in io.Reader, out io.Writer) bool {
	input, okIn := in.(*os.File)
	output, okOut := out.(*os.File)
	if !okIn || !okOut || os.Getuid() != 10002 || os.Geteuid() != 10002 || !sourceBackupPipe(input, unix.O_RDONLY) || !sourceBackupPipe(output, unix.O_WRONLY) || unix.Access("/var/run/docker.sock", unix.W_OK) == nil {
		return false
	}
	parent := os.Getppid()
	status, err := os.ReadFile("/proc/" + strconv.Itoa(parent) + "/status")
	if parent <= 1 || err != nil || !strings.Contains(string(status), "\nUid:\t0\t0\t0\t0\n") || os.Getppid() != parent {
		return false
	}
	for _, item := range os.Environ() {
		name, _, ok := strings.Cut(item, "=")
		if !ok || (name != sourceBackupAPPURL && name != sourceBackupW2URL && name != sourceBackupProvisionerURL) {
			return false
		}
	}
	return true
}

func sourceBackupPool(ctx context.Context, url, address string) (*pgxpool.Pool, error) {
	config, err := platformmigrate.ParseSourceAuthorityPostgresConfig(strings.TrimSpace(url))
	if err != nil {
		return nil, errComposeOfflineFence
	}
	if address != "" {
		if net.ParseIP(address) == nil || config.ConnConfig.User != "postgres" || config.ConnConfig.Database != "houfeng" {
			return nil, errComposeOfflineFence
		}
		config.ConnConfig.Host, config.ConnConfig.Port = address, 5432
		for _, fallback := range config.ConnConfig.Fallbacks {
			fallback.Host, fallback.Port = address, 5432
		}
	}
	config.MaxConns, config.MinConns = 1, 0
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errComposeOfflineFence
	}
	return pool, nil
}

func sourceBackupEnrollmentActivation(ctx context.Context, authority *sourceretirement.Authority, evidence SourceActivationEvidence) error {
	entry, err := authority.ReadApplicationEnrollment(ctx, evidence.DeploymentID)
	if err != nil || entry.Generation != 1 || entry.Application != evidence.AppIdentity || entry.ActivationDigest == nil {
		return errComposeOfflineFence
	}
	dir, err := sourceLaunchOpenExistingJournal(evidence.Request.ControlConfigPath)
	if err != nil {
		return errComposeOfflineFence
	}
	defer unix.Close(dir)
	preparation, _, ok, err := sourceLaunchReadPreparation(dir, evidence.Request.RecoveryID)
	if err != nil || !ok || preparation.EnrollmentSHA256 != hex.EncodeToString(entry.ActivationDigest[:]) {
		return errComposeOfflineFence
	}
	return nil
}

// A stored capture is authoritative even after the final cut changes W2's
// handoff state. Only a missing row permits a new registration attempt.
func sourceBackupReadOrRegisterCapture(capture sourceretirement.RecoveryCapture, read func(context.Context, string) (sourceretirement.RecoveryCapture, error), register func() (sourceretirement.RecoveryCapture, error), ctx context.Context) (sourceretirement.RecoveryCapture, error) {
	stored, err := read(ctx, capture.CaptureID)
	if err == nil {
		if stored.CaptureID != capture.CaptureID || stored.Generation != capture.Generation || stored.DeploymentID != capture.DeploymentID || stored.Application != capture.Application || stored.Witness != capture.Witness || stored.Purpose != capture.Purpose || stored.ManifestDigest != capture.ManifestDigest || stored.CiphertextDigest != capture.CiphertextDigest || stored.StoppedWriterDigest != capture.StoppedWriterDigest || stored.InventoryDigest != capture.InventoryDigest {
			return sourceretirement.RecoveryCapture{}, errComposeOfflineFence
		}
		return stored, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return sourceretirement.RecoveryCapture{}, errComposeOfflineFence
	}
	stored, err = register()
	if err != nil {
		return sourceretirement.RecoveryCapture{}, errComposeOfflineFence
	}
	readback, err := read(ctx, capture.CaptureID)
	if err != nil || readback != stored {
		return sourceretirement.RecoveryCapture{}, errComposeOfflineFence
	}
	return stored, nil
}

// RunSourceBackupFenceParticipant is the private UID-10002 pipe endpoint. It
// holds the existing source guard while the root controller owns Docker effects.
// It accepts no Docker descriptor and never publishes credentials in output.
func RunSourceBackupFenceParticipant(ctx context.Context, in io.Reader, out io.Writer) error {
	if ctx == nil || !sourceBackupTrustedParent(in, out) {
		return errComposeOfflineFence
	}
	decoder := json.NewDecoder(io.LimitReader(in, 4*fenceOutputLimit))
	decoder.DisallowUnknownFields()
	encoder := json.NewEncoder(out)
	var first sourceBackupMessage
	if decoder.Decode(&first) != nil || (first.Action != "inspect" && first.Action != "renewal" && first.Action != "receipt" && first.Action != "fence" && first.Action != "stopped-replay") || first.Capture != nil || first.StoppedWriterDigest != ([32]byte{}) || first.RequestSHA256 != "" {
		return errComposeOfflineFence
	}
	enrollment, requestDigest, err := sourceBackupReadEnrollment(first.Request.EnrollmentRequestPath)
	if err != nil || !sourceBackupEnrollmentMatches(first.Request, enrollment) {
		return errComposeOfflineFence
	}
	cfg, err := LoadSourceMaintenanceConfig(first.Request.Fence.ControlConfigPath)
	if err != nil || !cfg.portableGuard || cfg.BirthInstalled || cfg.Witness != enrollment.Config.Witness.identity() || !fenceStockSourcePath(first.Request.Fence) {
		return errComposeOfflineFence
	}
	return WithMaintenanceGuard(ctx, cfg.GuardDirectory, cfg.GuardIdentity, first.Action != "inspect" && first.Action != "renewal", func() error {
		current, err := LoadSourceMaintenanceConfig(first.Request.Fence.ControlConfigPath)
		if err != nil || current != cfg {
			return errComposeOfflineFence
		}
		evidence, err := readSourceActivationEvidenceLocked(enrollment.originalFence(), cfg, first.Request.Application, first.Request.DeploymentID, first.Request.ImageID, nil)
		if err != nil {
			return errComposeOfflineFence
		}
		evidence.RequestSHA256 = hex.EncodeToString(requestDigest[:])
		publicEvidence := evidence
		publicEvidence.ReaderURL = ""
		if encoder.Encode(sourceBackupEvent{Evidence: &publicEvidence}) != nil {
			return errComposeOfflineFence
		}
		var next sourceBackupMessage
		if decoder.Decode(&next) != nil || next.Request != first.Request || next.RequestSHA256 != evidence.RequestSHA256 || next.Capture != nil || next.StoppedWriterDigest != ([32]byte{}) || (next.Action != "observe" && next.Action != "preflight" && next.Action != "replay-preflight" && next.Action != "closed-preflight" && next.Action != "stopped-replay" && next.Action != "refusal-witness") {
			return errComposeOfflineFence
		}
		var readerPool *pgxpool.Pool
		var observation sourceretirement.Observation
		if first.Request.Purpose == "final_transfer" {
			readerPool, observation, err = sourceBackupPinnedWitness(ctx, cfg.Witness, cfg.ReaderDatabaseURL)
		} else {
			readerPool, observation, err = sourceWitness(ctx, cfg.Witness, cfg.ReaderDatabaseURL)
		}
		if err != nil {
			return errComposeOfflineFence
		}
		defer readerPool.Close()
		reader, err := sourceretirement.NewAuthority(readerPool, cfg.Witness)
		if err != nil {
			return errComposeOfflineFence
		}
		var inventory sourceretirement.RecoveryInventory
		var opened *bool
		var activationObservation *SourceActivationObservation
		for {
			blocked := false
			opened = nil
			activationObservation = nil
			if next.Action == "refusal-witness" {
				if first.Action != "fence" || next.Address != "" || !observation.HandoffCompleted || observation.Mode != "active" || observation.Generation != 1 || sourceBackupEnrollmentActivation(ctx, reader, evidence) != nil {
					return errComposeOfflineFence
				}
				inventory, err = reader.Inventory(ctx)
				if err != nil || inventory.State.Domain != cfg.Witness || inventory.State.Mode != "active" || inventory.State.Generation != 1 || !inventory.State.HandoffCompleted {
					return errComposeOfflineFence
				}
				if encoder.Encode(sourceBackupEvent{Ready: true}) != nil {
					return errComposeOfflineFence
				}
				next = sourceBackupMessage{}
				if decoder.Decode(&next) != nil || next.Request != first.Request || next.RequestSHA256 != evidence.RequestSHA256 || next.Action != "replay-preflight" || next.Capture != nil || next.StoppedWriterDigest != ([32]byte{}) {
					return errComposeOfflineFence
				}
				continue
			}
			if next.Action == "observe" || next.Action == "preflight" || next.Action == "replay-preflight" || next.Action == "closed-preflight" {
				if first.Action == "stopped-replay" || !observation.HandoffCompleted || observation.Mode != "active" || observation.Generation != 1 || sourceBackupEnrollmentActivation(ctx, reader, evidence) != nil {
					return errComposeOfflineFence
				}
				app, err := sourceBackupPool(ctx, os.Getenv(sourceBackupAPPURL), next.Address)
				if err != nil {
					return errComposeOfflineFence
				}
				activationInput := SourceActivationInput{}
				observed, activeErr := ObserveSourceActivation(ctx, activationInput, evidence, app)
				if activeErr == nil {
					activationObservation = &observed
					opened = &observed.Opened
					if next.Action == "closed-preflight" {
						app.Close()
						return errComposeOfflineFence
					}
					witnessBootstrap, err := sourceBackupPool(ctx, os.Getenv(sourceBackupW2URL), "")
					if err != nil {
						app.Close()
						return errComposeOfflineFence
					}
					digest, verifyErr := sourceenrollment.VerifyCompletedComposeForDualAdmission(ctx, app, witnessBootstrap, readerPool, enrollment.config(), first.Request.Application)
					witnessBootstrap.Close()
					if verifyErr != nil {
						app.Close()
						return errComposeOfflineFence
					}
					dir, err := sourceLaunchOpenExistingJournal(evidence.Request.ControlConfigPath)
					if err != nil {
						app.Close()
						return errComposeOfflineFence
					}
					prep, _, ok, prepErr := sourceLaunchReadPreparation(dir, evidence.Request.RecoveryID)
					unix.Close(dir)
					if prepErr != nil || !ok || prep.EnrollmentSHA256 != hex.EncodeToString(digest[:]) {
						app.Close()
						return errComposeOfflineFence
					}
				} else if _, err := sourceBackupObserveClosed(ctx, activationInput, evidence, app); err != nil || first.Action == "inspect" || first.Action == "renewal" || first.Action == "receipt" || next.Action == "preflight" {
					app.Close()
					return errComposeOfflineFence
				}
				if first.Action == "fence" && next.Action == "observe" {
					ownerConfig, err := platformmigrate.ParseSourceAuthorityPostgresConfig(strings.TrimSpace(os.Getenv(sourceBackupAPPURL)))
					if err != nil || net.ParseIP(next.Address) == nil {
						app.Close()
						return errComposeOfflineFence
					}
					ownerConfig.ConnConfig.Host, ownerConfig.ConnConfig.Port = next.Address, 5432
					for _, fallback := range ownerConfig.ConnConfig.Fallbacks {
						fallback.Host, fallback.Port = next.Address, 5432
					}
					ownerConfig.ConnConfig.User = enrollment.Config.Roles.Migrator
					ownerConfig.ConnConfig.Password = enrollment.Config.Passwords.Migrator
					ownerConfig.MaxConns, ownerConfig.MinConns = 1, 0
					owner, err := pgxpool.NewWithConfig(ctx, ownerConfig)
					if err != nil || sourceBackupCloseApplication(ctx, evidence, app, owner) != nil {
						if owner != nil {
							owner.Close()
						}
						app.Close()
						return errComposeOfflineFence
					}
					owner.Close()
					conn, err := app.Acquire(ctx)
					if err != nil {
						app.Close()
						return errComposeOfflineFence
					}
					err = sourceBackupDrain(ctx, conn)
					conn.Release()
					if err != nil {
						app.Close()
						return errComposeOfflineFence
					}
				}
				if first.Action != "renewal" && first.Action != "receipt" {
					eligibility := sourceBackupLiveEligibility(ctx, app, first.Request.Application, first.Request.Purpose)
					if errors.Is(eligibility, ErrSourceBackupEligibilityBlocked) {
						blocked = true
					} else if eligibility != nil {
						app.Close()
						return errComposeOfflineFence
					}
				}
				app.Close()
				inventory, err = reader.Inventory(ctx)
				if err != nil || inventory.State.Domain != cfg.Witness || inventory.State.Mode != "active" || inventory.State.Generation != 1 || !inventory.State.HandoffCompleted {
					return errComposeOfflineFence
				}
				if first.Action != "renewal" && first.Action != "receipt" && sourceBackupCheckWitnessBlockers(first.Request.Purpose, first.Request.DeploymentID, inventory) != nil {
					blocked = true
				}
				if !blocked && first.Action == "fence" && next.Action == "observe" && first.Request.Purpose == "final_transfer" {
					witnessBootstrap, err := sourceBackupPinnedWitnessPool(ctx, os.Getenv(sourceBackupW2URL))
					if err != nil {
						return errComposeOfflineFence
					}
					err = sourceBackupEnsureWitness(ctx, witnessBootstrap, readerPool, cfg, enrollment, os.Getenv(sourceBackupProvisionerURL))
					witnessBootstrap.Close()
					if err != nil {
						return errComposeOfflineFence
					}
					inventory, err = reader.Inventory(ctx)
					if err != nil || inventory.State.Domain != cfg.Witness || inventory.State.Mode != "active" || inventory.State.Generation != 1 || !inventory.State.HandoffCompleted {
						return errComposeOfflineFence
					}
					blocked = sourceBackupCheckWitnessBlockers(first.Request.Purpose, first.Request.DeploymentID, inventory) != nil
				}
			} else if first.Action != "stopped-replay" {
				return errComposeOfflineFence
			}
			if encoder.Encode(sourceBackupEvent{Ready: true, Blocked: blocked, Opened: opened, Observation: activationObservation}) != nil {
				return errComposeOfflineFence
			}
			if first.Action == "inspect" || first.Action == "renewal" {
				return nil
			}
			if blocked {
				break
			}
			if next.Action != "preflight" && next.Action != "replay-preflight" && next.Action != "closed-preflight" {
				break
			}
			next = sourceBackupMessage{}
			if decoder.Decode(&next) != nil || next.Request != first.Request || next.RequestSHA256 != evidence.RequestSHA256 || next.Capture != nil || next.StoppedWriterDigest != ([32]byte{}) {
				return errComposeOfflineFence
			}
			if (next.Action == "resume-finish" && first.Request.Purpose == "backup") || next.Action == "resume-refused-finish" {
				if encoder.Encode(sourceBackupEvent{Ready: true}) != nil {
					return errComposeOfflineFence
				}
				break
			}
			if next.Action != "observe" {
				return errComposeOfflineFence
			}
		}
		for {
			var command sourceBackupMessage
			if decoder.Decode(&command) != nil || command.Request != first.Request || command.RequestSHA256 != evidence.RequestSHA256 {
				return errComposeOfflineFence
			}
			if command.Action == "release" && command.Capture == nil {
				return encoder.Encode(sourceBackupEvent{})
			}
			if (command.Action == "drain" || command.Action == "resume" || command.Action == "resume-refused" || command.Action == "close-refused") && command.Capture == nil && command.StoppedWriterDigest == ([32]byte{}) {
				if command.Action == "resume-refused" {
					fresh, err := reader.Inventory(ctx)
					if err != nil || fresh.State.Domain != cfg.Witness || fresh.State.Mode != "active" || fresh.State.Generation != 1 || !fresh.State.HandoffCompleted || sourceBackupEnrollmentActivation(ctx, reader, evidence) != nil {
						return errComposeOfflineFence
					}
				}
				if sourceBackupControlAction(ctx, first.Request, enrollment, evidence, command.Action, command.Address, command.Opened) != nil || encoder.Encode(sourceBackupEvent{Ready: true}) != nil {
					return errComposeOfflineFence
				}
				continue
			}
			if command.Action != "register" || first.Request.Purpose != "final_transfer" || command.Capture == nil || command.StoppedWriterDigest == ([32]byte{}) {
				return errComposeOfflineFence
			}
			capture := *command.Capture
			if capture.CaptureID != first.Request.Fence.RecoveryID || capture.Generation != 1 || capture.DeploymentID != first.Request.DeploymentID || capture.Application != first.Request.Application || capture.Witness != cfg.Witness || capture.Purpose != "final_transfer" || capture.StoppedWriterDigest != command.StoppedWriterDigest {
				return errComposeOfflineFence
			}
			stored, err := sourceBackupReadOrRegisterCapture(capture, reader.ReadRecoveryCapture, func() (sourceretirement.RecoveryCapture, error) {
				fresh, inventoryErr := reader.Inventory(ctx)
				if inventoryErr != nil || fresh.State.Domain != cfg.Witness || fresh.State.Generation != 1 || fresh.State.Mode != "active" || !fresh.State.HandoffCompleted || sourceBackupCheckWitnessBlockers(first.Request.Purpose, first.Request.DeploymentID, fresh) != nil {
					return sourceretirement.RecoveryCapture{}, errComposeOfflineFence
				}
				if next.Action == "stopped-replay" && sourceBackupEnrollmentActivation(ctx, reader, evidence) != nil {
					return sourceretirement.RecoveryCapture{}, errComposeOfflineFence
				}
				return sourceBackupRegisterCapture(ctx, readerPool, cfg.Witness, capture, fresh, os.Getenv(sourceBackupW2URL), os.Getenv(sourceBackupProvisionerURL))
			}, ctx)
			if err != nil {
				return errComposeOfflineFence
			}
			if encoder.Encode(sourceBackupEvent{Capture: &stored}) != nil {
				return errComposeOfflineFence
			}
		}
	})
}
