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
	case "release-source-capable":
		if len(os.Args) != 2 {
			return fmt.Errorf("unexpected arguments")
		}
		return nil
	case "init":
		flags := flag.NewFlagSet("init", flag.ContinueOnError)
		center := flags.String("center-key", "", "Center Ed25519 public key")
		https := flags.Bool("center-from-agent-config", false, "use the configured HTTPS Center origin")
		repo := flags.String("release-repo", "", "GitHub release repository")
		version := flags.String("version", "", "installed version")
		digest := flags.String("asset-sha256", "", "installed binary SHA-256")
		if err := flags.Parse(os.Args[2:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return fmt.Errorf("unexpected arguments")
		}
		var key string
		var err error
		if *https && *center != "" {
			return fmt.Errorf("Center key and HTTPS origin are mutually exclusive")
		}
		if *https {
			key, err = upgradehost.InitHTTPS(*repo, *version, *digest)
		} else {
			key, err = upgradehost.Init(*center, *repo, *version, *digest)
		}
		if err != nil {
			return err
		}
		fmt.Println(key)
		return nil
	case "check-center-url":
		flags := flag.NewFlagSet("check-center-url", flag.ContinueOnError)
		center := flags.String("center-url", "", "HTTPS Center URL")
		fromAgent := flags.Bool("center-from-agent-config", false, "read the Agent configuration")
		if err := flags.Parse(os.Args[2:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || (*fromAgent == (*center != "")) {
			return fmt.Errorf("provide one Center URL source")
		}
		return upgradehost.CheckCenterURL(*center, *fromAgent)
	case "installed-version":
		if len(os.Args) != 2 {
			return fmt.Errorf("unexpected arguments")
		}
		version, err := upgradehost.InstalledVersion()
		if err != nil {
			return err
		}
		fmt.Println(version)
		return nil
	case "check-setup":
		flags := flag.NewFlagSet("check-setup", flag.ContinueOnError)
		repo := flags.String("release-repo", "", "GitHub release repository")
		version := flags.String("version", "", "installed version")
		digest := flags.String("asset-sha256", "", "installed binary SHA-256")
		pin := flags.String("center-key", "", "existing pinned Center key")
		retainPin := flags.Bool("retain-pin", false, "allow HTTPS setup with the existing pinned Center")
		if err := flags.Parse(os.Args[2:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return fmt.Errorf("unexpected arguments")
		}
		return upgradehost.CheckSetup(*repo, *version, *digest, *pin, *retainPin)
	case "setup":
		if len(os.Args) != 2 {
			return fmt.Errorf("unexpected arguments")
		}
		return upgradehost.QueueSetup(os.Stdin)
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
