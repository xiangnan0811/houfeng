//go:build linux

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"houfeng/agent/upgradehost"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "houfeng-agent-updater:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("expected init, serve, recover or decommission")
	}
	switch os.Args[1] {
	case "init":
		flags := flag.NewFlagSet("init", flag.ContinueOnError)
		center := flags.String("center-key", "", "Center Ed25519 public key")
		repo := flags.String("release-repo", "", "GitHub release repository")
		version := flags.String("version", "", "installed version")
		digest := flags.String("asset-sha256", "", "installed binary SHA-256")
		if err := flags.Parse(os.Args[2:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return fmt.Errorf("unexpected arguments")
		}
		key, err := upgradehost.Init(*center, *repo, *version, *digest)
		if err != nil {
			return err
		}
		fmt.Println(key)
		return nil
	case "serve":
		if len(os.Args) != 2 {
			return fmt.Errorf("unexpected arguments")
		}
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer cancel()
		return upgradehost.Serve(ctx)
	case "recover":
		if len(os.Args) != 2 {
			return fmt.Errorf("unexpected arguments")
		}
		return upgradehost.Recover()
	case "decommission":
		if len(os.Args) != 2 {
			return fmt.Errorf("unexpected arguments")
		}
		id, err := upgradehost.Decommission()
		if err != nil {
			return err
		}
		fmt.Printf("Updater identity and state archived with suffix .archived-%s\n", id)
		return nil
	default:
		return fmt.Errorf("unknown command %q", os.Args[1])
	}
}
