package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	agentconfig "houfeng/agent/config"
	"houfeng/agent/fingerprint"
	"houfeng/agent/ipquality"
	agentruntime "houfeng/agent/runtime"
	"houfeng/agent/syncqueue"
	"houfeng/agent/token"
	"houfeng/internal/contracts/agentupgrade"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "ip-quality-fetch" {
		os.Exit(ipquality.RunIPQualityFetch(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "upgrade-local-check" {
		if _, err := readUpgradeLocalAuthority(context.Background()); err != nil {
			fmt.Println("houfeng-upgrade-local-check: failed")
			os.Exit(1)
		}
		fmt.Println("houfeng-upgrade-local-check: ready")
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "upgrade-local-authority" {
		authority, err := readUpgradeLocalAuthority(context.Background())
		if err != nil || json.NewEncoder(os.Stdout).Encode(authority) != nil {
			os.Exit(1)
		}
		return
	}
	cfg, err := agentconfig.LoadAgentConfig()
	if err != nil {
		slog.Error("load agent config", "error", err)
		os.Exit(78)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	runtime := agentruntime.New(cfg, logger, token.FileSource{Path: cfg.TokenFile}, fingerprint.Provider{})

	if err := runtime.Run(ctx); err != nil {
		logger.Error("run agent runtime", "error", err)
		os.Exit(1)
	}
}

// readUpgradeLocalAuthority only reads the existing Agent and queue identity.
// It must never enroll, open the queue for writing, or contact the Center.
func readUpgradeLocalAuthority(ctx context.Context) (agentupgrade.LocalAuthority, error) {
	cfg, err := agentconfig.LoadAgentConfig()
	if err != nil {
		return agentupgrade.LocalAuthority{}, err
	}
	server, err := url.Parse(cfg.ServerURL)
	if err != nil || (server.Scheme != "https" && server.Scheme != "http") || server.Host == "" || server.User != nil {
		return agentupgrade.LocalAuthority{}, fmt.Errorf("invalid center URL")
	}
	instanceID, syncToken, ok, err := (token.FileSource{Path: cfg.TokenFile}).SyncCredentials(ctx)
	if err != nil {
		return agentupgrade.LocalAuthority{}, err
	}
	parts := strings.SplitN(syncToken, ".", 2)
	if !ok || len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return agentupgrade.LocalAuthority{}, fmt.Errorf("existing sync credentials required")
	}
	producerID, err := syncqueue.ReadExistingProducer(cfg.BufferFile, parts[0])
	if err != nil {
		return agentupgrade.LocalAuthority{}, err
	}
	value, err := (fingerprint.Provider{}).Fingerprint(ctx)
	if err != nil {
		return agentupgrade.LocalAuthority{}, err
	}
	if value == "" {
		return agentupgrade.LocalAuthority{}, fmt.Errorf("empty fingerprint")
	}
	return agentupgrade.LocalAuthority{InstanceID: instanceID, SessionID: parts[0], ProducerID: producerID}, nil
}
