//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"houfeng/agent/syncqueue"
)

// managedLifecycleAssets verifies the actual assets in the image used at a
// transition, rather than assuming that recipes from different releases match.
func managedLifecycleAssets(t *testing.T, ctx context.Context, image, dir string) {
	t.Helper()
	id := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "create", "--read-only", "--network", "none", "--entrypoint", "/bin/false", image)))
	if !fenceID.MatchString(id) {
		t.Fatal("invalid image asset container identity")
	}
	t.Cleanup(func() { coldCommand(t, context.Background(), "/usr/bin/docker", "rm", "-f", id) })
	if strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.Image}}", id))) != image {
		t.Fatal("asset container image identity changed")
	}
	for _, asset := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		path := filepath.Join(t.TempDir(), asset)
		coldCommand(t, ctx, "/usr/bin/docker", "cp", id+":/usr/share/houfeng/compose/"+asset, path)
		if !bytes.Equal(coldSuccessorRead(t, path), coldSuccessorRead(t, filepath.Join(dir, asset))) {
			t.Fatalf("%s differs from packaged image %s", asset, image)
		}
	}
}

func managedLifecyclePrefix(t *testing.T, before, after string, added int, kind string) {
	t.Helper()
	var oldRows, newRows []json.RawMessage
	if json.Unmarshal([]byte(before), &oldRows) != nil || json.Unmarshal([]byte(after), &newRows) != nil || len(newRows) != len(oldRows)+added {
		t.Fatalf("%s history has unexpected length", kind)
	}
	for i := range oldRows {
		if !bytes.Equal(oldRows[i], newRows[i]) {
			t.Fatalf("%s history changed at entry %d", kind, i)
		}
	}
}

func managedLifecycleAgent(t *testing.T, f *ordinaryColdFixture, session, token string, queue []byte) {
	t.Helper()
	state, _, entries, err := syncqueue.DecodeRecoverySnapshot(queue)
	if err != nil || state.SessionID != session || len(entries) != 1 {
		t.Fatal("pre-upgrade Agent queue did not preserve its session and pending batch")
	}
	recoveryReplayAgent(t, f, recoveryDatabase(t, f), token, entries[0].Request)
}
