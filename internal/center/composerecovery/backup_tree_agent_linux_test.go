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
	"slices"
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
	coverage, err := stageAgentInventory(context.Background(), []recoverySession{
		{ID: "mas_z", Required: true}, session, {ID: "mas_a", Required: true},
	}, key, root, "", true)
	if err != nil || !slices.Equal(coverage.IncludedSessions, []string{sessionID}) || !slices.Equal(coverage.OmittedActiveSessions, []string{"mas_a", "mas_z"}) {
		t.Fatalf("partial coverage = %+v, error %v", coverage, err)
	}
	if _, err := stageAgentInventory(context.Background(), []recoverySession{{ID: "mas_z", Required: true}, session}, key, root, "", false); err == nil {
		t.Fatal("strict recovery accepted an omitted active session")
	}
	invalid := session
	invalid.TokenHash = "invalid"
	if _, err := stageAgentInventory(context.Background(), []recoverySession{invalid}, key, root, "", true); err == nil {
		t.Fatal("partial recovery accepted mismatched credentials")
	}
	invalid = session
	invalid.Producer = "00000000-0000-0000-0000-000000000000"
	if _, err := stageAgentInventory(context.Background(), []recoverySession{invalid}, key, root, "", true); err == nil {
		t.Fatal("partial recovery accepted a mismatched queue")
	}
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

func TestAgentRecoveryPartialInputValidation(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("Agent recovery files must be root-owned")
	}
	ctx := context.Background()
	if _, err := stageAgentState(ctx, "unused", "key", "", "", "invalid'; SELECT 1; --", true); err == nil || err.Error() != "invalid backup snapshot identity" {
		t.Fatalf("invalid snapshot error = %v", err)
	}
	active := []recoverySession{{ID: "mas_b", Required: true}, {ID: "mas_a", Required: true}}
	for _, source := range []string{"", t.TempDir()} {
		coverage, err := stageAgentInventory(ctx, active, "key", source, "", true)
		if err != nil || coverage.IncludedSessions == nil || !slices.Equal(coverage.OmittedActiveSessions, []string{"mas_a", "mas_b"}) {
			t.Fatalf("empty input coverage = %+v, error %v", coverage, err)
		}
		if _, err := stageAgentInventory(ctx, active, "key", source, "", false); err == nil {
			t.Fatal("strict recovery accepted empty Agent state")
		}
	}
	if _, err := stageAgentInventory(ctx, active, "key", "", "", false); err == nil || err.Error() != "active Agent sessions require stopped Agent credentials and v2 queues at the same recovery point" {
		t.Fatalf("strict missing directory error = %v", err)
	}
	coverage, err := stageAgentInventory(ctx, nil, "key", "", "", true)
	if err != nil || coverage.IncludedSessions == nil || coverage.OmittedActiveSessions == nil {
		t.Fatalf("empty inventory coverage = %+v, error %v", coverage, err)
	}
	root := t.TempDir()
	missing := filepath.Join(root, "missing")
	if _, err := stageAgentInventory(ctx, active, "key", missing, "", true); err == nil {
		t.Fatal("partial recovery accepted an explicitly missing directory")
	}
	if _, err := stageAgentInventory(ctx, nil, "key", missing, "", false); err != nil {
		t.Fatalf("legacy no-required missing directory: %v", err)
	}
	if _, err := stageAgentInventory(ctx, nil, "key", missing, "", true); err == nil {
		t.Fatal("partial recovery accepted a missing directory with no required sessions")
	}
	for _, inventory := range [][]recoverySession{
		{{ID: "invalid", Required: true}},
		{{ID: "mas_a", Required: true}, {ID: "mas_a", Required: true}},
	} {
		if _, err := stageAgentInventory(ctx, inventory, "key", "", "", true); err == nil {
			t.Fatal("partial recovery accepted invalid inventory")
		}
	}
	if err := os.Mkdir(filepath.Join(root, "mas_a"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := stageAgentInventory(ctx, active, "key", root, "", true); err == nil {
		t.Fatal("partial recovery accepted an incomplete supplied pair")
	}
	if _, err := stageAgentInventory(ctx, nil, "key", root, "", true); err == nil {
		t.Fatal("partial recovery accepted an unknown session")
	}
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := stageAgentInventory(ctx, active, "key", root, "", true); err == nil {
		t.Fatal("partial recovery accepted a non-private directory")
	}
}
