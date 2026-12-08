//go:build linux

package deploy

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"reflect"
	"strings"
	"time"
)

const sourceLaunchArchiveLimit = (256 << 20) + (1 << 20)

// sourceLaunchArchiveDigest accepts exactly the requested regular executable.
// The limit includes tar metadata and padding, not just the executable body.
func sourceLaunchArchiveDigest(input io.Reader, name string, requireRuntimeAccess bool) ([32]byte, error) {
	var zero [32]byte
	if name != "houfeng-center" && name != "houfeng-content-processor" && name != "houfeng-record-platform-admin" {
		return zero, errComposeOfflineFence
	}
	limited := &io.LimitedReader{R: input, N: sourceLaunchArchiveLimit + 1}
	archive := tar.NewReader(limited)
	header, err := archive.Next()
	if err != nil || header.Name != name || header.Typeflag != tar.TypeReg || header.Linkname != "" || header.Size <= 0 || header.Size > 256<<20 || header.Mode&0o111 == 0 || header.Mode&0o6000 != 0 || len(header.PAXRecords) != 0 {
		return zero, errComposeOfflineFence
	}
	if requireRuntimeAccess && (!sourceLaunchComposeExecutable(header, false) ||
		(name == "houfeng-record-platform-admin" && !sourceLaunchComposeExecutable(header, true))) {
		return zero, errComposeOfflineFence
	}
	hash := sha256.New()
	if n, err := io.CopyN(hash, archive, header.Size); err != nil || n != header.Size {
		return zero, errComposeOfflineFence
	}
	before := limited.N
	_, err = archive.Next()
	padding := (512 - header.Size%512) % 512
	if err != io.EOF || before-limited.N < padding+1024 {
		return zero, errComposeOfflineFence
	}
	// tar.Reader stops after the end markers. Reject extra entries, nonzero
	// garbage and oversized streams rather than silently ignoring the tail.
	var buf [32 << 10]byte
	for {
		n, readErr := limited.Read(buf[:])
		for _, b := range buf[:n] {
			if b != 0 {
				return zero, errComposeOfflineFence
			}
		}
		if limited.N == 0 {
			return zero, errComposeOfflineFence
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil || n == 0 {
			return zero, errComposeOfflineFence
		}
	}
	var digest [32]byte
	copy(digest[:], hash.Sum(nil))
	return digest, nil
}

// The authority runs as 10002:10002 with supplementary group 10001.
// Center, processor and the namespace initializer run as 10001:10001.
func sourceLaunchComposeExecutable(header *tar.Header, authority bool) bool {
	uid := 10001
	if authority {
		uid = 10002
	}
	mask := int64(0o001)
	if header.Uid == uid {
		mask = 0o100
	} else if header.Gid == 10001 || (authority && header.Gid == 10002) {
		mask = 0o010
	}
	return header.Mode&mask != 0
}

func sourceLaunchInspectImageContainer(ctx context.Context, id string, intent ordinaryImageIntent) (ordinaryImageContainer, error) {
	var zero ordinaryImageContainer
	if !fenceID.MatchString(id) {
		return zero, errComposeOfflineFence
	}
	body, err := fenceDocker(ctx, "container", "inspect", id)
	var containers []ordinaryImageContainer
	if err != nil || json.Unmarshal(body, &containers) != nil || len(containers) != 1 || containers[0].ID != id || ordinaryValidateImageContainer(containers[0], intent.Name, intent.Token, intent.Project+"/"+intent.OperationID, intent.ImageID) != nil {
		return zero, errComposeOfflineFence
	}
	return containers[0], nil
}

func sourceLaunchVerifyImageContainer(ctx context.Context, id string, intent ordinaryImageIntent) (ordinaryImageContainer, error) {
	container, err := sourceLaunchInspectImageContainer(ctx, id, intent)
	if err != nil {
		return ordinaryImageContainer{}, errComposeOfflineFence
	}
	changes, err := fenceDocker(ctx, "diff", id)
	if err != nil || len(strings.TrimSpace(string(changes))) != 0 {
		return ordinaryImageContainer{}, errComposeOfflineFence
	}
	return container, nil
}

func sourceLaunchCopyImageDigest(ctx context.Context, id, name string, requireRuntimeAccess bool) ([32]byte, error) {
	var zero [32]byte
	if !fenceID.MatchString(id) || (name != "houfeng-center" && name != "houfeng-content-processor" && name != "houfeng-record-platform-admin") {
		return zero, errComposeOfflineFence
	}
	command := exec.CommandContext(ctx, "/usr/bin/docker", "--host", "unix:///var/run/docker.sock", "cp", id+":/usr/local/bin/"+name, "-")
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	var stderr fenceLimitedBuffer
	command.Stderr = &stderr
	output, err := command.StdoutPipe()
	if err != nil || command.Start() != nil {
		return zero, errComposeOfflineFence
	}
	digest, readErr := sourceLaunchArchiveDigest(output, name, requireRuntimeAccess)
	_ = output.Close()
	waitErr := command.Wait()
	if readErr != nil || waitErr != nil || stderr.overflow {
		return zero, errComposeOfflineFence
	}
	return digest, nil
}

// measureSourceLaunchExecutables inspects the immutable image and hashes bytes
// from a never-started copy container. It does not execute or install the files.
func measureSourceLaunchExecutables(ctx context.Context, imageID, ownerProof string) (center, processor [32]byte, err error) {
	center, processor, _, err = measureSourceLaunchImage(ctx, imageID, ownerProof, false)
	return
}

func measureSourceLaunchImage(ctx context.Context, imageID, ownerProof string, measureAdmin bool) (center, processor, admin [32]byte, err error) {
	if ctx == nil || !fenceID.MatchString(ownerProof) {
		return center, processor, admin, errComposeOfflineFence
	}
	platform, err := ordinaryInspectDockerImage(ctx, imageID)
	if err != nil {
		return center, processor, admin, errComposeOfflineFence
	}
	intent := ordinaryImageIntent{Project: "source", OperationID: "launch", ImageID: imageID, Name: "houfeng-source-launch-" + ownerProof, Token: ownerProof}
	// A previous process may have died after create. Only an exact, still
	// unstarted container bearing this seal and image can be removed. Its
	// contents are never reused for the new measurement.
	previous, found, err := ordinaryFindImageContainer(ctx, intent)
	if err != nil {
		return center, processor, admin, errComposeOfflineFence
	}
	if found && ordinaryCleanupImageContainer(ctx, intent, previous.ID) != nil {
		return center, processor, admin, errComposeOfflineFence
	}
	var id string
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		container, found, cleanupErr := ordinaryFindImageContainer(cleanupCtx, intent)
		if cleanupErr != nil || (found && id != "" && container.ID != id) {
			err = fmt.Errorf("%w: copy container cleanup uncertain (%s)", errComposeOfflineFence, intent.Name)
			return
		}
		if found && ordinaryCleanupImageContainer(cleanupCtx, intent, container.ID) != nil {
			err = fmt.Errorf("%w: copy container cleanup failed (%s, %s)", errComposeOfflineFence, intent.Name, container.ID)
		}
	}()
	created, createErr := fenceDocker(ctx, "create", "--pull", "never", "--name", intent.Name, "--label", "houfeng.ordinary.target="+ownerProof, "--label", "houfeng.ordinary.operation=source/launch", "--network", "none", "--read-only", "--no-healthcheck", "--log-driver", "none", "--restart", "no", "--user", "10002:10001", "--entrypoint", "/bin/false", imageID)
	id = strings.TrimSpace(string(created))
	if createErr != nil || !fenceID.MatchString(id) {
		id = ""
		return center, processor, admin, fmt.Errorf("%w: copy container creation uncertain (%s)", errComposeOfflineFence, intent.Name)
	}
	before, err := sourceLaunchVerifyImageContainer(ctx, id, intent)
	if err != nil {
		return center, processor, admin, errComposeOfflineFence
	}
	center, err = sourceLaunchCopyImageDigest(ctx, id, "houfeng-center", measureAdmin)
	if err != nil {
		return center, processor, admin, err
	}
	middle, err := sourceLaunchVerifyImageContainer(ctx, id, intent)
	if err != nil || !reflect.DeepEqual(before, middle) {
		return center, processor, admin, errComposeOfflineFence
	}
	processor, err = sourceLaunchCopyImageDigest(ctx, id, "houfeng-content-processor", measureAdmin)
	if err != nil {
		return center, processor, admin, err
	}
	after, err := sourceLaunchVerifyImageContainer(ctx, id, intent)
	if err != nil || !reflect.DeepEqual(before, after) {
		return center, processor, admin, errComposeOfflineFence
	}
	if measureAdmin {
		admin, err = sourceLaunchCopyImageDigest(ctx, id, "houfeng-record-platform-admin", true)
		if err != nil {
			return center, processor, admin, err
		}
		afterAdmin, verifyErr := sourceLaunchVerifyImageContainer(ctx, id, intent)
		if verifyErr != nil || !reflect.DeepEqual(before, afterAdmin) {
			return center, processor, admin, errComposeOfflineFence
		}
	}
	finalPlatform, err := ordinaryInspectDockerImage(ctx, imageID)
	if err != nil || finalPlatform != platform {
		return center, processor, admin, errComposeOfflineFence
	}
	return center, processor, admin, nil
}
