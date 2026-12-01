package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"houfeng/agent/syncqueue"
)

func TestUpgradeLocalCheckRequiresExistingCompatibleSession(t *testing.T) {
	dir := t.TempDir()
	queuePath := filepath.Join(dir, "queue.json")
	tokenPath := filepath.Join(dir, "token")
	t.Setenv("HOUFENG_AGENT_SERVER_URL", "https://center.example")
	t.Setenv("HOUFENG_AGENT_TOKEN_FILE", tokenPath)
	t.Setenv("HOUFENG_AGENT_BUFFER_FILE", queuePath)
	if err := os.WriteFile(tokenPath, []byte(`{"monitoring_instance_id":"mi_1","sync_token":"session.secret"}`), 0600); err != nil {
		t.Fatal(err)
	}
	queue := syncqueue.NewFileStore(queuePath, syncqueue.Options{})
	if err := queue.OpenSession(context.Background(), "session"); err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	replay, err := queue.ReplayState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	authority, err := readUpgradeLocalAuthority(context.Background())
	if err != nil || authority.InstanceID != "mi_1" || authority.SessionID != "session" || authority.ProducerID != replay.ProducerID {
		t.Fatalf("unexpected local authority %+v: %v", authority, err)
	}
	if err := os.WriteFile(tokenPath, []byte(`{"monitoring_instance_id":"mi_1","sync_token":"other.secret"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readUpgradeLocalAuthority(context.Background()); err == nil {
		t.Fatal("accepted mismatched session")
	}
}
