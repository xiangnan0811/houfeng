package releasecache

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// Public v1.40.0 release, signed by the pinned release key.
const modernManifest = `689fa6c747f665886b5382f616de225a37aa282a130e8dca418b25a36f7ee14a  houfeng-agent_v1.40.0_linux_amd64
373144e8d92179dba4c17963ec4dfc6b0b6c7efa2ef233b882fa707c24dfda44  houfeng-agent_v1.40.0_linux_arm64
78da8918d98c8e0e2320f97b7de198913cdc07c1199bde983874d3259e1bdc56  houfeng-agent-updater_v1.40.0_linux_amd64
c5251dfbf99c5010ddd977f62f898d1029680b83de3dfefeb092eab63ef95c86  houfeng-agent-updater_v1.40.0_linux_arm64
166ab16e7b35280e9d58ae4c77a6549fb86a329a6af32279623e37c14c7bbb5d  agent-upgrade.json
e8f68f3d84f1e638af1ffa7950fd0c537a0950ef158b557fcf30e5ebf05a99eb  houfeng-agent_v1.40.0_source.tar.gz
867d8b1b31723b888a800bded87d67121d3a6ef435a890c0b2b9e7035bec72eb  houfeng-agent_v1.40.0_licenses.txt
`
const modernSignature = `untrusted comment: signature from minisign secret key
RUS4uZTCLx9cUq4w7esr4XHSaTtABT/JgqB3BWhmK+yrb9VcJ/NRnf4FZAerVCbVcnWG5IkmyBY5W7So++IeDeD9VHeYNNHBGwQ=
trusted comment: houfeng v1.40.0 checksum manifest
6hNLSG3HAaE4aaBy43OYLeZkYJXzS9Epgg3WZxMuZSjzj4J/31eLwk6LsrMILyGpSM9IpAEGv8MsMFQ2H/OGBg==
`
const modernMetadata = `{
  "version": "v1.40.0",
  "revision": 2,
  "queue_format": 2,
  "compatibility": 1,
  "min_updater": 1,
  "assets": {
    "amd64": {
      "sha256": "689fa6c747f665886b5382f616de225a37aa282a130e8dca418b25a36f7ee14a",
      "size": 7839906
    },
    "arm64": {
      "sha256": "373144e8d92179dba4c17963ec4dfc6b0b6c7efa2ef233b882fa707c24dfda44",
      "size": 7274658
    }
  }
}
`

func TestModernReleaseWithoutDiskAndOfflineRestart(t *testing.T) {
	var offline, tamper atomic.Bool
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if offline.Load() {
			return nil, fmt.Errorf("offline")
		}
		switch filepath.Base(r.URL.Path) {
		case "sha256sums.txt":
			return response(200, modernManifest), nil
		case "sha256sums.txt.minisig":
			return response(200, modernSignature), nil
		case "agent-upgrade.json":
			if tamper.Load() {
				return response(200, modernMetadata+" "), nil
			}
			return response(200, modernMetadata), nil
		default:
			return response(404, ""), nil
		}
	})}
	root := t.TempDir()
	c := New(root, "owner/repo", client)
	r, err := c.Release(context.Background(), "v1.40.0")
	if err != nil || r.Version != "v1.40.0" || r.Assets["amd64"].Size != 7839906 {
		t.Fatalf("release %+v: %v", r, err)
	}
	offline.Store(true)
	r, err = New(root, "owner/repo", client).Release(context.Background(), "v1.40.0")
	if err != nil || r.Version != "v1.40.0" {
		t.Fatalf("offline release %+v: %v", r, err)
	}
	offline.Store(false)
	badRoot := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(badRoot, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	noDisk := New(badRoot, "owner/repo", client)
	if _, err := noDisk.Release(context.Background(), "v1.40.0"); err != nil {
		t.Fatalf("verified release without cache: %v", err)
	}
	tamper.Store(true)
	if _, err := noDisk.Release(context.Background(), "v1.40.0"); err == nil {
		t.Fatal("accepted modified metadata when disk unavailable")
	}
}
