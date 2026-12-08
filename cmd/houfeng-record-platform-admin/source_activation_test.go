//go:build linux

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSourceActivationInputRejectsAmbiguousJSON(t *testing.T) {
	valid := `{"action":"open","request_file":"/private/request","request_sha256":"digest","image_id":"sha256:target","address":"10.0.0.1","intent_sha256":"intent","manifest_sha256":"manifest"}`
	input, err := sourceActivationReadInput(json.NewDecoder(strings.NewReader(valid)))
	if err != nil || input.Action != "open" || input.ManifestSHA256 != "manifest" {
		t.Fatalf("valid private input rejected: %v", err)
	}
	for name, value := range map[string]string{
		"duplicate":  strings.Replace(valid, `"action":"open"`, `"action":"open","action":"drain"`, 1),
		"case alias": strings.Replace(valid, `"action":"open"`, `"Action":"open"`, 1),
		"unknown":    strings.TrimSuffix(valid, `}`) + `,"unknown":"x"}`,
		"missing":    strings.Replace(valid, `,"manifest_sha256":"manifest"`, ``, 1),
		"null":       strings.Replace(valid, `"address":"10.0.0.1"`, `"address":null`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := sourceActivationReadInput(json.NewDecoder(strings.NewReader(value))); err == nil {
				t.Fatal("accepted ambiguous private input")
			}
		})
	}
}

func TestSourceComposeActivationRejectsInvalidArguments(t *testing.T) {
	for _, args := range [][]string{
		{"source-authority", "activate-compose-launch"},
		{"source-authority", "activate-compose-launch", "--request-file", "r", "--target-image-id", "sha256:short"},
		{"source-authority", "activate-compose-launch", "--target-image-id", "x", "--request-file", "r"},
	} {
		if err := runSourceComposeActivation(context.Background(), args); err == nil {
			t.Fatalf("accepted invalid activation arguments %v", args)
		}
	}
}

func TestSourceActivationPipeRequiresAnonymousPipe(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	if !sourceActivationPipe(int(reader.Fd()), unix.O_RDONLY) || !sourceActivationPipe(int(writer.Fd()), unix.O_WRONLY) || sourceActivationPipe(int(reader.Fd()), unix.O_WRONLY) {
		t.Fatal("anonymous pipe direction was misidentified")
	}
	name := filepath.Join(t.TempDir(), "named-pipe")
	if err := unix.Mkfifo(name, 0600); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if sourceActivationPipe(fd, unix.O_RDONLY) {
		t.Fatal("accepted a named pipe")
	}
}
