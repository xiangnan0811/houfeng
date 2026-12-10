//go:build linux

package deploy

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os/exec"
	"reflect"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// sourceActivationImageRecipe checks the actual files shipped in the selected
// image, using a never-started, isolated copy container. No container output is
// interpreted as a recipe; only the three fixed archive members are accepted.
func sourceActivationImageRecipe(ctx context.Context, e SourceActivationEvidence) (base, host, network string, worker bool, err error) {
	intent := ordinaryImageIntent{Project: "source", OperationID: "launch", ImageID: e.ImageID, Name: "houfeng-source-launch-" + e.TargetSHA256, Token: e.TargetSHA256}
	if !fenceID.MatchString(e.TargetSHA256) {
		return "", "", "", false, errComposeOfflineFence
	}
	platform, err := ordinaryInspectDockerImage(ctx, e.ImageID)
	if err != nil {
		return "", "", "", false, errComposeOfflineFence
	}
	previous, found, err := ordinaryFindImageContainer(ctx, intent)
	if err != nil || (found && ordinaryCleanupImageContainer(ctx, intent, previous.ID) != nil) {
		return "", "", "", false, errComposeOfflineFence
	}
	var id string
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		container, found, cleanupErr := ordinaryFindImageContainer(cleanup, intent)
		if cleanupErr != nil || (found && id != "" && container.ID != id) || (found && ordinaryCleanupImageContainer(cleanup, intent, container.ID) != nil) {
			err = errComposeOfflineFence
		}
	}()
	created, createErr := fenceDocker(ctx, "create", "--pull", "never", "--name", intent.Name, "--label", "houfeng.ordinary.target="+e.TargetSHA256, "--label", "houfeng.ordinary.operation=source/launch", "--network", "none", "--read-only", "--no-healthcheck", "--log-driver", "none", "--restart", "no", "--user", "10002:10001", "--entrypoint", "/bin/false", e.ImageID)
	id = strings.TrimSpace(string(created))
	if createErr != nil || !fenceID.MatchString(id) {
		id = ""
		return "", "", "", false, errComposeOfflineFence
	}
	before, err := sourceLaunchVerifyImageContainer(ctx, id, intent)
	if err != nil {
		return "", "", "", false, errComposeOfflineFence
	}
	digests := make([]string, 3)
	for i, name := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		digests[i], err = sourceActivationCopyRecipeDigest(ctx, id, name, &worker)
		if err != nil {
			return "", "", "", false, err
		}
		after, verifyErr := sourceLaunchVerifyImageContainer(ctx, id, intent)
		if verifyErr != nil || !reflect.DeepEqual(before, after) {
			return "", "", "", false, errComposeOfflineFence
		}
	}
	finalPlatform, err := ordinaryInspectDockerImage(ctx, e.ImageID)
	if err != nil || finalPlatform != platform {
		return "", "", "", false, errComposeOfflineFence
	}
	return digests[0], digests[1], digests[2], worker, nil
}

func sourceActivationCopyRecipeDigest(ctx context.Context, id, name string, worker *bool) (string, error) {
	if !fenceID.MatchString(id) || (name != "compose.yaml" && name != "compose.proxy-host.yaml" && name != "compose.proxy-network.yaml") {
		return "", errComposeOfflineFence
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", "--host", "unix:///var/run/docker.sock", "cp", id+":/usr/share/houfeng/compose/"+name, "-")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	var stderr fenceLimitedBuffer
	cmd.Stderr = &stderr
	stream, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return "", errComposeOfflineFence
	}
	limited := &io.LimitedReader{R: stream, N: (2 << 20) + (1 << 20) + 1}
	archive := tar.NewReader(limited)
	h, readErr := archive.Next()
	digest := sha256.New()
	var base bytes.Buffer
	var contents io.Writer = digest
	if name == "compose.yaml" {
		contents = io.MultiWriter(digest, &base)
	}
	if readErr == nil && (h.Name != name || h.Typeflag != tar.TypeReg || h.Linkname != "" || h.Size <= 0 || h.Size > 2<<20 || len(h.PAXRecords) != 0) {
		readErr = errComposeOfflineFence
	}
	if readErr == nil {
		var n int64
		n, readErr = io.CopyN(contents, archive, h.Size)
		if n != h.Size {
			readErr = errComposeOfflineFence
		}
	}
	if readErr == nil {
		before := limited.N
		_, nextErr := archive.Next()
		padding := (512 - h.Size%512) % 512
		if nextErr != io.EOF || before-limited.N < padding+1024 {
			readErr = errComposeOfflineFence
		}
		var buf [32 << 10]byte
		for readErr == nil {
			n, tailErr := limited.Read(buf[:])
			for _, b := range buf[:n] {
				if b != 0 {
					readErr = errComposeOfflineFence
					break
				}
			}
			if tailErr == io.EOF {
				break
			}
			if tailErr != nil || limited.N == 0 {
				readErr = errComposeOfflineFence
			}
		}
	}
	_ = stream.Close()
	waitErr := cmd.Wait()
	if readErr != nil || waitErr != nil || stderr.overflow || limited.N == 0 {
		return "", errComposeOfflineFence
	}
	if name == "compose.yaml" && worker != nil {
		var err error
		*worker, err = sourceActivationRecipeHasWorker(base.Bytes())
		if err != nil {
			return "", errComposeOfflineFence
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func sourceActivationRecipeHasWorker(body []byte) (bool, error) {
	var recipe struct {
		Services map[string]yaml.Node `yaml:"services"`
	}
	if yaml.Unmarshal(body, &recipe) != nil || len(recipe.Services) == 0 {
		return false, errComposeOfflineFence
	}
	_, found := recipe.Services["houfeng-record-deletion-worker"]
	return found, nil
}
