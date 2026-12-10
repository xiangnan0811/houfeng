package deletionworker

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/recorddeletion"
)

func testDirectory(t *testing.T) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("health channels require a non-root UID")
	}
	dir, err := os.MkdirTemp("/tmp", "hfd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func testBinding() Binding {
	return Binding{DeploymentID: "dp-" + strings.Repeat("a", 64), LaunchSHA256: [32]byte{1}}
}

func testHealth(t *testing.T, healthy bool) recorddeletion.AdapterHealthSnapshot {
	t.Helper()
	h, err := recorddeletion.NewAdapterHealthSnapshot(healthy, 7, [32]byte{2})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func startServer(t *testing.T, dir, name string, binding Binding, probes map[byte]Probe) (context.CancelFunc, chan error) {
	t.Helper()
	path := filepath.Join(dir, name)
	var previous os.FileInfo
	old, err := os.OpenFile(path, unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err == nil {
		// Keep the old inode allocated until the replacement is observable.
		defer old.Close()
		previous, err = old.Stat()
		if err != nil {
			t.Fatal(err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, dir, name, binding, probes) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			t.Error("server did not stop")
		}
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket != 0 && st.Mode().Perm() == 0600 && (previous == nil || !os.SameFile(previous, st)) {
			return cancel, done
		}
		select {
		case err := <-done:
			t.Fatalf("server failed: %v", err)
		default:
		}
		runtime.Gosched()
	}
	t.Fatal("server did not start")
	return nil, nil
}

func TestHealthChannelsAndRefusals(t *testing.T) {
	dir := testDirectory(t)
	binding := testBinding()
	healthy, unhealthy := testHealth(t, true), testHealth(t, false)
	probes := map[byte]Probe{
		opMarkdown:   func(context.Context) (recorddeletion.AdapterHealthSnapshot, error) { return healthy, nil },
		opComparison: func(context.Context) (recorddeletion.AdapterHealthSnapshot, error) { return unhealthy, nil },
	}
	startServer(t, dir, workerSocket, binding, probes)
	for _, tt := range []struct {
		op   byte
		want recorddeletion.AdapterHealthSnapshot
	}{{opMarkdown, healthy}, {opComparison, unhealthy}} {
		got, err := read(context.Background(), dir, workerSocket, binding, tt.op)
		if err != nil || got != tt.want {
			t.Fatalf("op %d: got %+v, %v", tt.op, got, err)
		}
	}
	wrongDeployment := binding
	wrongDeployment.DeploymentID = "dp-" + strings.Repeat("b", 64)
	wrongLaunch := binding
	wrongLaunch.LaunchSHA256[0]++
	for _, tt := range []struct {
		name    string
		binding Binding
		op      byte
	}{
		{"wrong deployment", wrongDeployment, opMarkdown}, {"stale launch", wrongLaunch, opMarkdown},
		{"unknown opcode", binding, 9}, {"wrong direction", binding, opContinuation},
		{"invalid binding", Binding{}, opMarkdown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := read(context.Background(), dir, workerSocket, tt.binding, tt.op); err == nil {
				t.Fatal("request accepted")
			}
		})
	}
	if _, err := ReadWorker(context.Background(), binding, recorddeletion.AdapterNameRecordCore); err == nil {
		t.Fatal("arbitrary adapter accepted")
	}
}

func TestMalformedRequestAndProbeFailure(t *testing.T) {
	dir := testDirectory(t)
	binding := testBinding()
	startServer(t, dir, comparisonSocket, binding, map[byte]Probe{opContinuation: func(context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
		return recorddeletion.AdapterHealthSnapshot{}, errors.New("private database error")
	}})
	if _, err := read(context.Background(), dir, comparisonSocket, binding, opContinuation); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("probe failure leaked or succeeded: %v", err)
	}
	packet, err := request(binding, opContinuation)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: filepath.Join(dir, comparisonSocket), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write(append(packet, 1)); err != nil {
		t.Fatal(err)
	}
	if err := conn.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(conn)
	if err != nil || len(data) != 0 {
		t.Fatalf("overlong request response %x, %v", data, err)
	}
}

func TestCancellationDrainsProbeAndAllowsRestart(t *testing.T) {
	dir := testDirectory(t)
	binding := testBinding()
	entered := make(chan struct{})
	finished := make(chan struct{})
	probe := func(ctx context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
		close(entered)
		<-ctx.Done()
		close(finished)
		return recorddeletion.AdapterHealthSnapshot{}, ctx.Err()
	}
	cancel, done := startServer(t, dir, comparisonSocket, binding, map[byte]Probe{opContinuation: probe})
	readDone := make(chan error, 1)
	go func() {
		_, err := read(context.Background(), dir, comparisonSocket, binding, opContinuation)
		readDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("probe not entered")
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("probe not canceled")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not drain")
	}
	// Preserve the consumed result for the helper's cleanup.
	done <- nil
	select {
	case err := <-readDone:
		if err == nil {
			t.Fatal("canceled request succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("reader did not stop")
	}
	if _, err := os.Lstat(filepath.Join(dir, comparisonSocket)); !os.IsNotExist(err) {
		t.Fatalf("socket remains: %v", err)
	}
	want := testHealth(t, true)
	startServer(t, dir, comparisonSocket, binding, map[byte]Probe{opContinuation: func(context.Context) (recorddeletion.AdapterHealthSnapshot, error) { return want, nil }})
	if got, err := read(context.Background(), dir, comparisonSocket, binding, opContinuation); err != nil || got != want {
		t.Fatalf("restart: %+v, %v", got, err)
	}
}

func TestStaleSocketAndLiveListener(t *testing.T) {
	dir := testDirectory(t)
	path := filepath.Join(dir, comparisonSocket)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	binding := testBinding()
	want := testHealth(t, true)
	probes := map[byte]Probe{opContinuation: func(context.Context) (recorddeletion.AdapterHealthSnapshot, error) { return want, nil }}
	if err := serve(context.Background(), dir, comparisonSocket, binding, probes); err == nil {
		t.Fatal("replaced live listener")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	startServer(t, dir, comparisonSocket, binding, probes)
	if got, err := read(context.Background(), dir, comparisonSocket, binding, opContinuation); err != nil || got != want {
		t.Fatalf("stale recovery: %+v, %v", got, err)
	}
}

func TestInterruptedSocketModeRecovery(t *testing.T) {
	dir := testDirectory(t)
	path := filepath.Join(dir, comparisonSocket)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	defer listener.Close()
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	binding := testBinding()
	want := testHealth(t, true)
	called := make(chan struct{}, 1)
	probes := map[byte]Probe{opContinuation: func(context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
		called <- struct{}{}
		return want, nil
	}}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			handle(context.Background(), conn, binding, probes)
		}
	}()
	if _, err := read(context.Background(), dir, comparisonSocket, binding, opContinuation); err == nil {
		t.Fatal("reader accepted socket with interrupted permissions")
	}
	select {
	case <-called:
		t.Fatal("reader probed socket with interrupted permissions")
	default:
	}
	if err := serve(context.Background(), dir, comparisonSocket, binding, probes); err == nil {
		t.Fatal("replaced live socket with interrupted permissions")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	<-stopped
	startServer(t, dir, comparisonSocket, binding, probes)
	if got, err := read(context.Background(), dir, comparisonSocket, binding, opContinuation); err != nil || got != want {
		t.Fatalf("interrupted socket recovery: %+v, %v", got, err)
	}
}

func TestUntrustedPathsAndInvalidSnapshots(t *testing.T) {
	dir := testDirectory(t)
	binding := testBinding()
	probe := func(context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
		return recorddeletion.AdapterHealthSnapshot{}, nil
	}
	probes := map[byte]Probe{opContinuation: probe}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := serve(context.Background(), dir, comparisonSocket, binding, probes); err == nil {
		t.Fatal("accepted public directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", filepath.Join(dir, comparisonSocket)); err != nil {
		t.Fatal(err)
	}
	if err := serve(context.Background(), dir, comparisonSocket, binding, probes); err == nil {
		t.Fatal("accepted symlink")
	}
	if err := os.Remove(filepath.Join(dir, comparisonSocket)); err != nil {
		t.Fatal(err)
	}
	startServer(t, dir, comparisonSocket, binding, probes)
	if _, err := read(context.Background(), dir, comparisonSocket, binding, opContinuation); err == nil {
		t.Fatal("accepted invalid snapshot")
	}
}

func TestRejectsMismatchedOrOverlongReplies(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"deployment", func(b []byte) []byte { b[9] ^= 1; return b }},
		{"launch", func(b []byte) []byte { b[76] ^= 1; return b }},
		{"opcode", func(b []byte) []byte { b[8] = opMarkdown; return b }},
		{"overlong", func(b []byte) []byte { return append(b, 1) }},
		{"invalid health flag", func(b []byte) []byte { b[requestSize] = 2; return b }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := testDirectory(t)
			listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, comparisonSocket), Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			if err := os.Chmod(filepath.Join(dir, comparisonSocket), 0600); err != nil {
				t.Fatal(err)
			}
			binding := testBinding()
			done := make(chan error, 1)
			go func() {
				conn, err := listener.AcceptUnix()
				if err != nil {
					done <- err
					return
				}
				defer conn.Close()
				var packet [requestSize]byte
				if err := readExactEOF(conn, packet[:]); err != nil {
					done <- err
					return
				}
				response := make([]byte, responseSize)
				copy(response, packet[:])
				response[requestSize] = 1
				response[requestSize+8] = 1
				response[requestSize+9] = 1
				_, err = conn.Write(tt.mutate(response))
				done <- err
			}()
			if _, err := read(context.Background(), dir, comparisonSocket, binding, opContinuation); err == nil {
				t.Fatal("accepted invalid reply")
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestListenerOwnershipAndReplacement(t *testing.T) {
	dir := testDirectory(t)
	binding := testBinding()
	want := testHealth(t, true)
	probes := map[byte]Probe{opContinuation: func(context.Context) (recorddeletion.AdapterHealthSnapshot, error) { return want, nil }}
	cancel, done := startServer(t, dir, comparisonSocket, binding, probes)
	if err := serve(context.Background(), dir, comparisonSocket, binding, probes); err == nil {
		t.Fatal("accepted second server")
	}
	path := filepath.Join(dir, comparisonSocket)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	replacement, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not stop")
	}
	done <- nil
	if st, err := os.Lstat(path); err != nil || st.Mode()&os.ModeSocket == 0 {
		t.Fatalf("replacement removed: %v", err)
	}
}
