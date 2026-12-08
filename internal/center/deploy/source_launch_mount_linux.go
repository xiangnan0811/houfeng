//go:build linux

package deploy

import (
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const sourceLaunchDestination = "/run/houfeng/records-authority"

var errSourceLaunchNonStock = errors.New("source launch has non-stock service or mount geometry")

// sourceLaunchTarget records only Docker's immutable image identity and the
// observed publication mount. It does not measure the image's executable bytes.
type sourceLaunchTarget struct {
	ImageID              string `json:"image_id"`
	CenterContainerID    string `json:"center_container_id"`
	ProcessorContainerID string `json:"processor_container_id"`
	Directory            string `json:"directory"`
	Destination          string `json:"destination"`
	Device               uint64 `json:"device"`
	Inode                uint64 `json:"inode"`
}

// sourceLaunchMountObservation checks the already-fenced local Docker
// observations. The caller establishes the original fence and service states.
func sourceLaunchMountObservation(r ComposeOfflineFenceRequest, project []fenceObservation) (sourceLaunchTarget, error) {
	var target sourceLaunchTarget
	if !filepath.IsAbs(r.WorkingDirectory) || filepath.Clean(r.WorkingDirectory) != r.WorkingDirectory || r.WorkingDirectory == "/" || strings.ContainsRune(r.WorkingDirectory, '\x00') {
		return target, errComposeOfflineFence
	}
	target.Directory = filepath.Join(r.WorkingDirectory, "data", "center-config")
	target.Destination = sourceLaunchDestination
	nonStock := false
	for _, observation := range project {
		service := observation.anchor.Service
		if observation.oneOff || (service != "houfeng" && service != "houfeng-content-processor") {
			continue
		}
		id, image := observation.anchor.ID, observation.anchor.Image
		if !fenceID.MatchString(id) || !strings.HasPrefix(image, "sha256:") || !fenceID.MatchString(strings.TrimPrefix(image, "sha256:")) || (target.ImageID != "" && target.ImageID != image) {
			return sourceLaunchTarget{}, errComposeOfflineFence
		}
		if service == "houfeng" {
			if target.CenterContainerID != "" {
				return sourceLaunchTarget{}, errComposeOfflineFence
			}
			target.CenterContainerID = id
		} else {
			if target.ProcessorContainerID != "" {
				return sourceLaunchTarget{}, errComposeOfflineFence
			}
			target.ProcessorContainerID = id
		}
		target.ImageID = image
		matched := false
		for _, mount := range observation.mounts {
			if !filepath.IsAbs(mount.Destination) || filepath.Clean(mount.Destination) != mount.Destination || strings.ContainsRune(mount.Destination, '\x00') {
				return sourceLaunchTarget{}, errComposeOfflineFence
			}
			if !fenceOverlap(mount.Destination, sourceLaunchDestination) {
				continue
			}
			if matched || mount.Destination != sourceLaunchDestination || mount.RW == nil || *mount.RW {
				return sourceLaunchTarget{}, errComposeOfflineFence
			}
			matched = true
			if mount.Type != "bind" || mount.Source != target.Directory {
				nonStock = true
			}
		}
		if !matched {
			nonStock = true
		}
		for destination := range observation.tmpfs {
			if !filepath.IsAbs(destination) || filepath.Clean(destination) != destination || strings.ContainsRune(destination, '\x00') || fenceOverlap(destination, sourceLaunchDestination) {
				return sourceLaunchTarget{}, errComposeOfflineFence
			}
		}
	}
	if target.CenterContainerID != "" && target.CenterContainerID == target.ProcessorContainerID {
		return sourceLaunchTarget{}, errComposeOfflineFence
	}
	if nonStock || target.CenterContainerID == "" || target.ProcessorContainerID == "" {
		return sourceLaunchTarget{}, errSourceLaunchNonStock
	}
	return target, nil
}

func observeSourceLaunchTarget(r ComposeOfflineFenceRequest, project []fenceObservation) (sourceLaunchTarget, error) {
	target, err := sourceLaunchMountObservation(r, project)
	if err != nil {
		return sourceLaunchTarget{}, err
	}
	device, inode, err := sourceLaunchDirectoryIdentity(target.Directory)
	if err != nil {
		return sourceLaunchTarget{}, err
	}
	target.Device, target.Inode = device, inode
	return target, nil
}

func (target sourceLaunchTarget) revalidateDirectory() error {
	device, inode, err := sourceLaunchDirectoryIdentity(target.Directory)
	if err != nil || device != target.Device || inode != target.Inode {
		return errComposeOfflineFence
	}
	return nil
}

// The data directory may be a host mount, but center-config and everything
// below it must remain on that mount. All path components are opened without
// symlinks and checked again while the descriptors remain open.
func sourceLaunchDirectoryIdentity(directory string) (uint64, uint64, error) {
	dirs, err := openComposeLaunchDirectories(directory)
	if err != nil {
		return 0, 0, errComposeOfflineFence
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	if len(dirs) < 2 {
		return 0, 0, errComposeOfflineFence
	}
	fd, err := unix.Openat2(dirs[len(dirs)-2].fd, dirs[len(dirs)-1].name, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return 0, 0, errComposeOfflineFence
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	last := dirs[len(dirs)-1].before
	if unix.Fstat(fd, &st) != nil || !sameComposeLaunchDirectory(last, st) {
		return 0, 0, errComposeOfflineFence
	}
	resolver, err := fenceReadMountResolver()
	if err != nil {
		return 0, 0, errComposeOfflineFence
	}
	for _, mount := range resolver.mounts {
		if mount.target == directory || !fencePathWithin(directory, mount.target) {
			continue
		}
		visible, err := resolver.mountAt(mount.target)
		if err != nil || visible.id == mount.id {
			return 0, 0, errComposeOfflineFence
		}
	}
	if !composeLaunchDirectoriesUnchanged(dirs) {
		return 0, 0, errComposeOfflineFence
	}
	return uint64(last.Dev), last.Ino, nil
}
