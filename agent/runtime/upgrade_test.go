package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"houfeng/agent/syncqueue"
	"houfeng/internal/contracts/agentapi"
	au "houfeng/internal/contracts/agentupgrade"
)

func TestUpgradeCoordinatorKeepsSocketOffSyncLoopAndRejectsStaleReport(t *testing.T) {
	// Go's default test directory includes this long test name. A short
	// basename also works under the repository's nested scratch directory.
	dir, err := os.MkdirTemp("", "hfu-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	requests := make(chan au.HostRequest, 2)
	release := make(chan struct{})
	go func() {
		for i := range 2 {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var req au.HostRequest
			if json.NewDecoder(conn).Decode(&req) != nil {
				conn.Close()
				return
			}
			requests <- req
			if i == 0 {
				<-release
			}
			_ = json.NewEncoder(conn).Encode(au.SignedHostReport{Body: au.HostReport{Challenge: req.Challenge}})
			conn.Close()
		}
	}()
	coordinator := &upgradeCoordinator{socket: socket}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	coordinator.schedule(ctx, "first", &au.SyncDirective{Offer: &au.Offer{AttemptID: "attempt"}})
	select {
	case req := <-requests:
		if req.Offer == nil || req.Offer.AttemptID != "attempt" {
			t.Fatalf("offer lost: %+v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("helper request did not start")
	}
	coordinator.schedule(ctx, "second", nil)
	if coordinator.reportFor("first") != nil {
		t.Fatal("unfinished report was returned")
	}
	close(release)
	select {
	case req := <-requests:
		if req.Challenge != "second" || req.Offer != nil {
			t.Fatalf("stale directive: %+v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("latest challenge was not requested")
	}
	deadline := time.After(time.Second)
	for {
		if report := coordinator.reportFor("second"); report != nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("latest report missing")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if coordinator.reportFor("first") != nil {
		t.Fatal("stale report accepted")
	}
}

func TestUpgradeDirectiveWaitsForDurableAcknowledgement(t *testing.T) {
	queue := &deleteFailureReplayQueue{FileStore: syncqueue.NewFileStore(filepath.Join(t.TempDir(), "queue.json"), syncqueue.Options{}), err: errors.New("delete failed")}
	client := &replayRuntimeClient{sync: func(request agentapi.SyncRequest) (*agentapi.SyncResponse, error) {
		ack := replayTestAck(t, request, agentapi.SyncDispositionRecorded)
		ack.Upgrade = &au.SyncDirective{Offer: &au.Offer{AttemptID: "attempt"}}
		return ack, nil
	}}
	rt := replayRuntime(t, client, queue)
	rt.upgrade = &upgradeCoordinator{}
	ctx, _ := replayRunContext(t)
	if err := rt.Run(ctx); err == nil {
		t.Fatal("queue delete failure was ignored")
	}
	rt.upgrade.mu.Lock()
	defer rt.upgrade.mu.Unlock()
	if rt.upgrade.challenge != "" || rt.upgrade.busy {
		t.Fatal("upgrade started before durable acknowledgement")
	}
}
