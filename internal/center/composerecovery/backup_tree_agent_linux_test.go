//go:build linux

package composerecovery

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"houfeng/agent/syncqueue"
	"houfeng/internal/center/store"
	"houfeng/internal/contracts/agentapi"
)

func TestAgentRecoveryFileUsesVerifiedSize(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("Agent recovery files must be root-owned")
	}
	path := filepath.Join(t.TempDir(), "queue")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	const size = 64<<20 + 1
	if err := file.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := readPrivateRecoveryFile(path, 0)
	if err != nil || len(data) != size {
		t.Fatalf("read queue beyond default Agent capacity: size %d, error %v", len(data), err)
	}
	clear(data)
	if _, err := readPrivateRecoveryFile(path, 64<<20); err == nil {
		t.Fatal("bounded recovery input accepted a file over its limit")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readPrivateRecoveryFile(path, 0); err == nil {
		t.Fatal("accepted a non-private Agent recovery file")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, path+"-link"); err != nil {
		t.Fatal(err)
	}
	if _, err := readPrivateRecoveryFile(path, 0); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("accepted a hard-linked Agent recovery file: %v", err)
	}
}

func TestAgentRecoveryPreservesIdentityAndReceipts(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("Agent recovery files must be root-owned")
	}
	root := t.TempDir()
	const sessionID, instance, token, key = "mas_test", "instance", "mas_test.secret", "test-hmac-key"
	dir := filepath.Join(root, sessionID)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	credentials, err := json.Marshal(map[string]string{"monitoring_instance_id": instance, "sync_token": token})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sync-token"), credentials, 0600); err != nil {
		t.Fatal(err)
	}
	queuePath := filepath.Join(dir, "sync-queue.json")
	queue := syncqueue.NewFileStore(queuePath, syncqueue.Options{SkipFsync: true})
	if err := queue.OpenSession(context.Background(), sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(context.Background(), agentapi.SyncRequest{SessionID: sessionID, MonitoringInstanceID: instance, SyncToken: token}); err != nil {
		t.Fatal(err)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(queuePath + ".lock"); err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(queuePath)
	if err != nil {
		t.Fatal(err)
	}
	state, _, pending, err := syncqueue.DecodeRecoverySnapshot(payload)
	if err != nil || len(pending) != 1 {
		t.Fatalf("read pending queue: %v", err)
	}
	digest, err := agentapi.CanonicalSyncBatchDigest(pending[0].Request)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte("houfeng-agent-sync-token-v1"))
	mac = hmac.New(sha256.New, mac.Sum(nil))
	_, _ = mac.Write([]byte(token))
	session := recoverySession{ID: sessionID, Instance: instance, TokenHash: "hmac-sha256:v1:" + hex.EncodeToString(mac.Sum(nil)), Producer: state.ProducerID, Allocated: state.AllocatedThrough, Retired: state.RetiredThrough, Receipts: map[string]string{"1": hex.EncodeToString(digest[:])}}
	verifier := store.NewPostgresSyncRepositoryWithTokenHMACKey(nil, []byte(key))
	stage := filepath.Join(root, "staged")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := stageAgentSession(root, stage, session, verifier); err != nil {
		t.Fatalf("stage matching Agent state: %v", err)
	}
	for _, name := range []string{"sync-token", "sync-queue.json"} {
		info, err := os.Stat(filepath.Join(stage, sessionID, name))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("staged %s mode: %v, %v", name, info, err)
		}
	}
	session.Receipts["1"] = "conflicting receipt"
	if err := stageAgentSession(root, "", session, verifier); err == nil {
		t.Fatal("accepted a conflicting receipt")
	}
	session.Receipts["1"] = hex.EncodeToString(digest[:])
	session.Producer = "00000000-0000-0000-0000-000000000000"
	if err := stageAgentSession(root, "", session, verifier); err == nil {
		t.Fatal("accepted a different producer")
	}
}
