package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"sync"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

const upgradeSocket = au.SocketPath

// upgradeCoordinator keeps privileged local I/O out of the collection loop.
// A report is usable only for the exact live sequence for which it was signed.
type upgradeCoordinator struct {
	mu        sync.Mutex
	socket    string
	challenge string
	offer     *au.Offer
	permit    *au.SignedPermit
	report    *au.SignedHostReport
	busy      bool
}

func (c *upgradeCoordinator) reportFor(challenge string) *au.SignedHostReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.report == nil || c.report.Body.Challenge != challenge {
		return nil
	}
	report := c.report
	c.report = nil
	return report
}

func (c *upgradeCoordinator) schedule(ctx context.Context, challenge string, directive *au.SyncDirective) {
	c.mu.Lock()
	if directive == nil {
		c.offer, c.permit = nil, nil
	} else {
		c.offer, c.permit = directive.Offer, directive.Permit
	}
	c.challenge = challenge
	if c.busy || challenge == "" {
		c.mu.Unlock()
		return
	}
	c.busy = true
	c.mu.Unlock()
	go c.run(ctx)
}

func (c *upgradeCoordinator) run(ctx context.Context) {
	for {
		c.mu.Lock()
		challenge := c.challenge
		request := au.HostRequest{Challenge: challenge, Offer: c.offer, Permit: c.permit}
		c.mu.Unlock()
		report, err := requestHostReport(ctx, c.socket, request)
		c.mu.Lock()
		if err == nil && report.Body.Challenge == challenge && c.challenge == challenge {
			c.report = report
		}
		if c.challenge == challenge || c.challenge == "" || ctx.Err() != nil {
			c.busy = false
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
	}
}

func requestHostReport(ctx context.Context, socket string, request au.HostRequest) (*au.SignedHostReport, error) {
	if socket == "" {
		socket = upgradeSocket
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return nil, err
	}
	var report au.SignedHostReport
	if err := json.NewDecoder(io.LimitReader(conn, au.MaxHostMessage)).Decode(&report); err != nil {
		return nil, err
	}
	return &report, nil
}
