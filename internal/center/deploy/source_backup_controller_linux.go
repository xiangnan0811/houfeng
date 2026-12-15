//go:build linux

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"houfeng/internal/center/sourceretirement"
)

type sourceBackupChild struct {
	cmd      *exec.Cmd
	in       io.WriteCloser
	out      io.ReadCloser
	encoder  *json.Encoder
	decoder  *json.Decoder
	request  SourceBackupRequest
	evidence SourceActivationEvidence
	joined   bool
}

func startSourceBackupChild(ctx context.Context, request SourceBackupRequest, action string, startup ...context.Context) (*sourceBackupChild, error) {
	if ctx == nil || len(startup) > 1 || len(startup) == 1 && startup[0] == nil || os.Getuid() != 0 || os.Geteuid() != 0 || ordinaryControllerExecutablePreflight() != nil {
		return nil, errComposeOfflineFence
	}
	cmd := exec.CommandContext(ctx, "/proc/self/exe", "__source-backup-fence")
	cmd.Env = []string{}
	for _, key := range []string{sourceBackupAPPURL, sourceBackupW2URL, sourceBackupProvisionerURL} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 10002, Gid: 10001, Groups: []uint32{}}, Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = 3 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, errComposeOfflineFence
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, errComposeOfflineFence
	}
	if cmd.Start() != nil {
		_ = in.Close()
		_ = out.Close()
		return nil, errComposeOfflineFence
	}
	stopStartup := func() bool { return true }
	if len(startup) == 1 {
		stopStartup = context.AfterFunc(startup[0], func() { _ = cmd.Process.Kill() })
	}
	defer stopStartup()
	child := &sourceBackupChild{cmd: cmd, in: in, out: out, encoder: json.NewEncoder(in), decoder: json.NewDecoder(io.LimitReader(out, 4*fenceOutputLimit)), request: request}
	child.decoder.DisallowUnknownFields()
	if child.encoder.Encode(sourceBackupMessage{Action: action, Request: request}) != nil {
		child.abort()
		return nil, errComposeOfflineFence
	}
	var event sourceBackupEvent
	if child.decoder.Decode(&event) != nil || event.Evidence == nil || event.Ready || event.Capture != nil {
		child.abort()
		return nil, errComposeOfflineFence
	}
	child.evidence = *event.Evidence
	if child.evidence.ReaderURL != "" || child.evidence.RequestSHA256 == "" || child.evidence.AppIdentity != request.Application || child.evidence.DeploymentID != request.DeploymentID || child.evidence.ImageID != request.ImageID || child.evidence.Request.Project != request.Fence.Project || child.evidence.Request.WorkingDirectory != request.Fence.WorkingDirectory || child.evidence.Request.ControlConfigPath != request.Fence.ControlConfigPath {
		child.abort()
		return nil, errComposeOfflineFence
	}
	if len(startup) == 1 && startup[0].Err() != nil {
		child.abort()
		return nil, errComposeOfflineFence
	}
	return child, nil
}

func (c *sourceBackupChild) abort() {
	if c == nil || c.joined {
		return
	}
	_ = c.in.Close()
	_ = c.cmd.Process.Kill()
	_ = c.cmd.Wait()
	_ = c.out.Close()
	c.joined = true
}

func (c *sourceBackupChild) send(action, address string, digest [32]byte, capture *sourceretirement.RecoveryCapture) (sourceBackupEvent, error) {
	var event sourceBackupEvent
	if c == nil || c.joined || c.encoder.Encode(sourceBackupMessage{Action: action, Request: c.request, RequestSHA256: c.evidence.RequestSHA256, Address: address, StoppedWriterDigest: digest, Capture: capture}) != nil || c.decoder.Decode(&event) != nil {
		return sourceBackupEvent{}, errComposeOfflineFence
	}
	return event, nil
}

func (c *sourceBackupChild) finish() error {
	if c == nil || c.joined {
		return errComposeOfflineFence
	}
	if c.in.Close() != nil {
		c.abort()
		return errComposeOfflineFence
	}
	var extra json.RawMessage
	if err := c.decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		c.abort()
		return errComposeOfflineFence
	}
	err := c.cmd.Wait()
	c.joined = true
	_ = c.out.Close()
	if err != nil {
		return errComposeOfflineFence
	}
	return nil
}

// sourceBackupObserveProject is read-only and runs while the participant holds
// the source guard. The original source mount checks prevent aliased controllers.
func sourceBackupObserveProject(ctx context.Context, request SourceBackupRequest, evidence SourceActivationEvidence) ([]fenceObservation, string, error) {
	cfg := SourceMaintenanceConfig{GuardIdentity: evidence.GuardIdentity, portableGuard: true}
	project, err := fenceSourceInventory(ctx, request.Fence, &cfg)
	if err != nil {
		return nil, "", errComposeOfflineFence
	}
	var address string
	var dbCount int
	for _, item := range project {
		if item.anchor.ID == request.Fence.DatabaseContainerID {
			dbCount++
			if item.anchor.Service != "db" || item.state != "running" {
				return nil, "", errComposeOfflineFence
			}
			for _, network := range item.networks {
				if net.ParseIP(network.IP) != nil {
					if address != "" {
						return nil, "", errComposeOfflineFence
					}
					address = network.IP
				}
			}
		}
		if (item.anchor.Service == "houfeng" || item.anchor.Service == "houfeng-content-processor" || item.anchor.Service == "houfeng-record-authority") && item.anchor.Image != request.ImageID {
			return nil, "", errComposeOfflineFence
		}
	}
	if dbCount != 1 || address == "" {
		return nil, "", errComposeOfflineFence
	}
	return project, address, nil
}

// sourceBackupProtectedPaths rejects physical aliases of stock capture roots.
func sourceBackupProtectedPaths(request SourceBackupRequest) error {
	resolver, err := fenceReadMountResolver()
	if err != nil {
		return errComposeOfflineFence
	}
	protected := []string{request.EnrollmentRequestPath, filepath.Dir(request.Fence.ControlConfigPath)}
	for _, path := range protected {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return errComposeOfflineFence
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil || resolved != path {
			return errComposeOfflineFence
		}
		for _, name := range []string{"data", "optional-secrets"} {
			root := filepath.Join(request.Fence.WorkingDirectory, name)
			resolvedRoot, err := filepath.EvalSymlinks(root)
			if errors.Is(err, os.ErrNotExist) && name == "optional-secrets" {
				continue
			}
			if err != nil {
				return errComposeOfflineFence
			}
			overlap, err := resolver.overlap(path, resolvedRoot)
			if err != nil || overlap {
				return errComposeOfflineFence
			}
		}
	}
	return nil
}

// InspectSourceBackup checks the signed enrollment and current C84 APP/W2
// identities without modifying Docker, APP or W2 state.
func InspectSourceBackup(ctx context.Context, request SourceBackupRequest) (SourceBackupFence, error) {
	var result SourceBackupFence
	if ctx == nil || !fenceRequestValid(request.Fence) || fenceValidateDocker(ctx) != nil || sourceBackupProtectedPaths(request) != nil {
		return result, errComposeOfflineFence
	}
	child, err := startSourceBackupChild(ctx, request, "inspect")
	if err != nil {
		return result, err
	}
	defer child.abort()
	project, address, err := sourceBackupObserveProject(ctx, request, child.evidence)
	if err != nil {
		return result, err
	}
	event, err := child.send("observe", address, [32]byte{}, nil)
	if err != nil || !event.Ready || event.Evidence != nil || event.Capture != nil {
		return result, errComposeOfflineFence
	}
	if child.finish() != nil {
		return result, errComposeOfflineFence
	}
	if event.Blocked {
		return result, ErrSourceBackupEligibilityBlocked
	}
	anchors := make([]fenceContainer, 0, len(project))
	for _, item := range project {
		anchors = append(anchors, item.anchor)
	}
	body, err := json.Marshal(anchors)
	if err != nil {
		return result, errComposeOfflineFence
	}
	return SourceBackupFence{ComposeOfflineFence: ComposeOfflineFence{RecoveryID: request.Fence.RecoveryID, DatabaseContainerID: request.Fence.DatabaseContainerID, DatabaseAddress: address, InventoryDigest: sha256.Sum256(body)}, Application: request.Application, Witness: child.evidence.WitnessIdentity}, nil
}
