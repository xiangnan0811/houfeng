package syncqueue_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"houfeng/agent/syncqueue"
)

func TestUpgradePreflightChecksExistingQueueWithoutMutation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.json")
	store := openStore(t, path, syncqueue.Options{})
	before := readBytes(t, path)
	replay, err := store.ReplayState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	producerID, err := syncqueue.ReadExistingProducer(path, testSession)
	if err != nil || producerID != replay.ProducerID {
		t.Fatalf("read producer %q, want %q; error %v", producerID, replay.ProducerID, err)
	}
	if _, err := syncqueue.ReadExistingProducer(path, "different-session"); err == nil {
		t.Fatal("accepted another session")
	}
	if after := readBytes(t, path); !bytes.Equal(before, after) {
		t.Fatal("preflight changed queue bytes")
	}
	if err := os.WriteFile(path, []byte(`{"version":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := syncqueue.ReadExistingProducer(path, testSession); err == nil {
		t.Fatal("accepted malformed queue")
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := syncqueue.ReadExistingProducer(missing, testSession); err == nil {
		t.Fatal("accepted missing queue")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("preflight created queue")
	}
}
