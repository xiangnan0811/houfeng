// Package deletionworker provides the private, fixed-operation health channels
// between Center and the local record-deletion worker.
package deletionworker

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
)

const (
	CenterDir = "/run/houfeng-deletion/center"
	WorkerDir = "/run/houfeng-deletion/worker"

	comparisonSocket = "health.sock"
	workerSocket     = "status.sock"
	requestSize      = 8 + 1 + 67 + 32
	responseSize     = requestSize + 1 + 8 + 32
	channelTimeout   = 3 * time.Second
	maxRequests      = 16
)

var unavailable = recorddeletion.ErrDeletionSafetyUnavailable

// Binding identifies the deployment and the protected Center launch binding.
// The project is the fixed default project in this protocol.
type Binding struct {
	DeploymentID string
	LaunchSHA256 [32]byte
}

// Probe returns one validated adapter health snapshot.
type Probe func(context.Context) (recorddeletion.AdapterHealthSnapshot, error)

const (
	opContinuation byte = 1
	opMarkdown     byte = 2
	opComparison   byte = 3
)

// ServeComparison exposes only the continuation Comparison health operation.
func ServeComparison(ctx context.Context, binding Binding, probe Probe) error {
	return serve(ctx, CenterDir, comparisonSocket, binding, map[byte]Probe{opContinuation: probe})
}

// ReadComparison reads the Center's continuation Comparison health.
func ReadComparison(ctx context.Context, binding Binding) (recorddeletion.AdapterHealthSnapshot, error) {
	return read(ctx, CenterDir, comparisonSocket, binding, opContinuation)
}

// ServeWorker exposes only Markdown and Comparison health operations.
func ServeWorker(ctx context.Context, binding Binding, markdown, comparison Probe) error {
	return serve(ctx, WorkerDir, workerSocket, binding, map[byte]Probe{opMarkdown: markdown, opComparison: comparison})
}

// ReadWorker reads one of the two worker health operations.
func ReadWorker(ctx context.Context, binding Binding, name recorddeletion.AdapterName) (recorddeletion.AdapterHealthSnapshot, error) {
	switch name {
	case recorddeletion.AdapterNameRecordMarkdownClient:
		return read(ctx, WorkerDir, workerSocket, binding, opMarkdown)
	case recorddeletion.AdapterNameRecordComparison:
		return read(ctx, WorkerDir, workerSocket, binding, opComparison)
	default:
		return recorddeletion.AdapterHealthSnapshot{}, unavailable
	}
}

func request(binding Binding, op byte) ([]byte, error) {
	if os.Geteuid() == 0 || recordplatform.ValidateDeploymentID(recordplatform.DeploymentID(binding.DeploymentID)) != nil || binding.LaunchSHA256 == [32]byte{} {
		return nil, unavailable
	}
	b := make([]byte, requestSize)
	copy(b, "HFDPH001") // protocol fixes project to recordplatform.ProjectIDDefault
	b[8] = op
	copy(b[9:76], binding.DeploymentID)
	copy(b[76:], binding.LaunchSHA256[:])
	return b, nil
}

// openDirectory pins the single-writer directory and refuses symlinks or
// access by other UIDs. The peer's mount is read-only in the Compose recipe.
func openDirectory(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, unavailable
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&07777 != 0700 {
		unix.Close(fd)
		return -1, unavailable
	}
	return fd, nil
}

// socketIdentityStat validates the identity of a server-owned socket. The
// listener can be interrupted before its permissions are tightened.
func socketIdentityStat(dir int, name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err != nil {
		return st, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFSOCK || st.Uid != uint32(os.Geteuid()) {
		return st, unavailable
	}
	return st, nil
}

func socketStat(dir int, name string) (unix.Stat_t, error) {
	st, err := socketIdentityStat(dir, name)
	if err != nil {
		return st, err
	}
	if st.Mode&07777 != 0600 {
		return st, unavailable
	}
	return st, nil
}

func sameFile(a, b unix.Stat_t) bool { return a.Dev == b.Dev && a.Ino == b.Ino }

func sameDirectory(fd int, path string) bool {
	var pinned, current unix.Stat_t
	return unix.Fstat(fd, &pinned) == nil && unix.Lstat(path, &current) == nil && sameFile(pinned, current)
}

func peerOK(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var peer *unix.Ucred
	var peerErr error
	if raw.Control(func(fd uintptr) { peer, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }) != nil {
		return false
	}
	return peerErr == nil && peer != nil && peer.Uid != 0 && peer.Uid == uint32(os.Geteuid())
}

func deadline(ctx context.Context) time.Time {
	d := time.Now().Add(channelTimeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(d) {
		return limit
	}
	return d
}

func readExactEOF(r io.Reader, dst []byte) error {
	if _, err := io.ReadFull(r, dst); err != nil {
		return err
	}
	var extra [1]byte
	n, err := r.Read(extra[:])
	if n != 0 || err != io.EOF {
		return unavailable
	}
	return nil
}

func read(ctx context.Context, dir, name string, binding Binding, op byte) (recorddeletion.AdapterHealthSnapshot, error) {
	var zero recorddeletion.AdapterHealthSnapshot
	packet, err := request(binding, op)
	if err != nil || ctx == nil || ctx.Err() != nil {
		return zero, unavailable
	}
	dirfd, err := openDirectory(dir)
	if err != nil {
		return zero, unavailable
	}
	defer unix.Close(dirfd)
	before, err := socketStat(dirfd, name)
	if err != nil || !sameDirectory(dirfd, dir) {
		return zero, unavailable
	}
	dialer := net.Dialer{Deadline: deadline(ctx)}
	c, err := dialer.DialContext(ctx, "unix", filepath.Join(dir, name))
	if err != nil {
		return zero, unavailable
	}
	conn, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return zero, unavailable
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if conn.SetDeadline(deadline(ctx)) != nil || !peerOK(conn) {
		return zero, unavailable
	}
	if _, err = conn.Write(packet); err != nil || conn.CloseWrite() != nil {
		return zero, unavailable
	}
	var response [responseSize]byte
	if readExactEOF(conn, response[:]) != nil || !peerOK(conn) || ctx.Err() != nil {
		return zero, unavailable
	}
	after, err := socketStat(dirfd, name)
	if err != nil || !sameFile(before, after) || !sameDirectory(dirfd, dir) || string(response[:requestSize]) != string(packet) || response[requestSize] > 1 {
		return zero, unavailable
	}
	var proof [32]byte
	copy(proof[:], response[requestSize+9:])
	snapshot, err := recorddeletion.NewAdapterHealthSnapshot(response[requestSize] == 1, binary.BigEndian.Uint64(response[requestSize+1:]), proof)
	if err != nil {
		return zero, unavailable
	}
	return snapshot, nil
}

func serve(ctx context.Context, dir, name string, binding Binding, probes map[byte]Probe) error {
	if _, err := request(binding, 0); err != nil || ctx == nil || ctx.Err() != nil {
		return unavailable
	}
	for _, probe := range probes {
		if probe == nil {
			return unavailable
		}
	}
	dirfd, err := openDirectory(dir)
	if err != nil {
		return unavailable
	}
	defer unix.Close(dirfd)
	lockfd, err := unix.Openat(dirfd, ".health.lock", unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return unavailable
	}
	defer unix.Close(lockfd)
	var lockstat unix.Stat_t
	if unix.Fstat(lockfd, &lockstat) != nil || lockstat.Mode&unix.S_IFMT != unix.S_IFREG || lockstat.Mode&07777 != 0600 || lockstat.Uid != uint32(os.Geteuid()) || lockstat.Nlink != 1 || unix.Flock(lockfd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return unavailable
	}
	if !sameDirectory(dirfd, dir) {
		return unavailable
	}
	old, statErr := socketIdentityStat(dirfd, name)
	if statErr == nil {
		// Only a refused connection establishes that a validated socket is stale.
		c, dialErr := net.DialTimeout("unix", filepath.Join(dir, name), channelTimeout)
		if c != nil {
			c.Close()
		}
		if !errors.Is(dialErr, unix.ECONNREFUSED) {
			return unavailable
		}
		again, err := socketIdentityStat(dirfd, name)
		if err != nil || !sameFile(old, again) || !sameDirectory(dirfd, dir) || unix.Unlinkat(dirfd, name, 0) != nil {
			return unavailable
		}
	} else if !errors.Is(statErr, unix.ENOENT) {
		return unavailable
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, name), Net: "unix"})
	if err != nil {
		return unavailable
	}
	listener.SetUnlinkOnClose(false)
	defer listener.Close()
	var owned unix.Stat_t
	if unix.Fstatat(dirfd, name, &owned, unix.AT_SYMLINK_NOFOLLOW) != nil || owned.Mode&unix.S_IFMT != unix.S_IFSOCK || owned.Uid != uint32(os.Geteuid()) || !sameDirectory(dirfd, dir) {
		return unavailable
	}
	defer func() {
		_ = listener.Close()
		var current unix.Stat_t
		if unix.Fstatat(dirfd, name, &current, unix.AT_SYMLINK_NOFOLLOW) == nil && sameFile(owned, current) && current.Mode&unix.S_IFMT == unix.S_IFSOCK && current.Uid == uint32(os.Geteuid()) && sameDirectory(dirfd, dir) {
			_ = unix.Unlinkat(dirfd, name, 0)
		}
	}()
	if os.Chmod(filepath.Join(dir, name), 0600) != nil {
		return unavailable
	}
	current, err := socketStat(dirfd, name)
	if err != nil || !sameFile(owned, current) || !sameDirectory(dirfd, dir) {
		return unavailable
	}
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	limit := make(chan struct{}, maxRequests)
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return unavailable
		}
		select {
		case limit <- struct{}{}:
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-limit }()
				handle(ctx, conn, binding, probes)
			}()
		default:
			conn.Close()
		}
	}
}

func handle(ctx context.Context, conn *net.UnixConn, binding Binding, probes map[byte]Probe) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if conn.SetDeadline(deadline(ctx)) != nil || !peerOK(conn) {
		return
	}
	var packet [requestSize]byte
	if readExactEOF(conn, packet[:]) != nil {
		return
	}
	probe := probes[packet[8]]
	expected, err := request(binding, packet[8])
	if probe == nil || err != nil || string(packet[:]) != string(expected) {
		return
	}
	probeCtx, cancel := context.WithDeadline(ctx, deadline(ctx))
	defer cancel()
	snapshot, err := probe(probeCtx)
	if err != nil || snapshot.Validate() != nil || probeCtx.Err() != nil || !peerOK(conn) {
		return
	}
	var response [responseSize]byte
	copy(response[:], packet[:])
	if snapshot.Healthy() {
		response[requestSize] = 1
	}
	binary.BigEndian.PutUint64(response[requestSize+1:], snapshot.Revision())
	proof := snapshot.ProofDigest()
	copy(response[requestSize+9:], proof[:])
	_, _ = conn.Write(response[:])
}
