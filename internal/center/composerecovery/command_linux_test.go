//go:build linux

package composerecovery

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestComposeAssetMatchesPreviousCacheFreeRecipe(t *testing.T) {
	trusted, err := os.ReadFile(filepath.Join("..", "..", "..", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	prepare := []byte("        install -d -o 10001 -g 10001 -m 0700 /state/agent-release-cache &&\n")
	mount := []byte("      - ./data/agent-release-cache:/var/lib/houfeng/agent-release-cache\n")
	if bytes.Count(trusted, prepare) != 1 || bytes.Count(trusted, mount) != 1 {
		t.Fatal("stock recipe does not contain precisely the two cache additions")
	}
	previous := bytes.Replace(trusted, prepare, nil, 1)
	previous = bytes.Replace(previous, mount, nil, 1)
	legacy := bytes.Replace(trusted, []byte("clamav/clamav:1.4.7"), []byte("clamav/clamav:1.4.3"), 1)
	legacyPrevious := bytes.Replace(previous, []byte("clamav/clamav:1.4.7"), []byte("clamav/clamav:1.4.3"), 1)
	drift := bytes.Replace(previous, []byte("restart: unless-stopped"), []byte("restart: always"), 1)
	if bytes.Equal(drift, previous) {
		t.Fatal("unrelated drift fixture did not change the recipe")
	}
	duplicate := bytes.Replace(trusted, mount, append(bytes.Clone(mount), mount...), 1)
	for _, tc := range []struct {
		name, asset        string
		trusted, candidate []byte
		want               bool
	}{
		{"current", "compose.yaml", trusted, trusted, true},
		{"retained scanner", "compose.yaml", trusted, legacy, true},
		{"retained scanner without cache", "compose.yaml", trusted, legacyPrevious, true},
		{"older image cannot authorize newer scanner", "compose.yaml", legacy, trusted, false},
		{"other scanner", "compose.yaml", trusted, bytes.Replace(legacy, []byte("clamav/clamav:1.4.3"), []byte("clamav/clamav:latest"), 1), false},
		{"retained scanner with unrelated drift", "compose.yaml", trusted, bytes.Replace(legacy, []byte("restart: unless-stopped"), []byte("restart: always"), 1), false},
		{"previous", "compose.yaml", trusted, previous, true},
		{"previous pinned image", "compose.yaml", previous, previous, true},
		{"new recipe against old image", "compose.yaml", previous, trusted, false},
		{"unrelated recipe drift", "compose.yaml", trusted, drift, false},
		{"missing only initializer", "compose.yaml", trusted, bytes.Replace(trusted, prepare, nil, 1), false},
		{"missing only mount", "compose.yaml", trusted, bytes.Replace(trusted, mount, nil, 1), false},
		{"ambiguous trusted recipe", "compose.yaml", duplicate, previous, false},
		{"host proxy does not accept recipe projection", "compose.proxy-host.yaml", trusted, previous, false},
		{"network proxy does not accept recipe projection", "compose.proxy-network.yaml", trusted, previous, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := composeAssetMatches(tc.asset, tc.trusted, tc.candidate); got != tc.want {
				t.Fatalf("asset match = %v, want %v", got, tc.want)
			}
		})
	}
}
