//go:build linux

package main

import (
	"os"
	"testing"
)

func TestReleaseSourceCapability(t *testing.T) {
	original := os.Args
	t.Cleanup(func() { os.Args = original })
	os.Args = []string{"houfeng-agent-updater", "release-source-capable"}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	os.Args = append(os.Args, "extra")
	if err := run(); err == nil {
		t.Fatal("unexpected argument accepted")
	}
}
