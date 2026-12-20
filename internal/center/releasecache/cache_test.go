package releasecache

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const officialManifest = `4393b5e0db7647b12598dcef794cc5542f42a4e063878008f8086316e6811e1d  houfeng-agent_v1.29.1_linux_amd64
cba450a5fe8053f17848853139e0e01b4cbbfa69b06de75fd8d3d7ab67f40420  houfeng-agent_v1.29.1_linux_arm64
76f812e86eef841da0983f1eebc27cb33d5cb4483612f64b05c549a18f3d0cfb  houfeng-agent_v1.29.1_source.tar.gz
867d8b1b31723b888a800bded87d67121d3a6ef435a890c0b2b9e7035bec72eb  houfeng-agent_v1.29.1_licenses.txt
`
const officialSignature = `untrusted comment: signature from minisign secret key
RUS4uZTCLx9cUl2y7X0QIPZ/BKpRD//eWVAKz3rFaWn/p1IhmeyzQdgQjaIpum2oefrVoU21e/8cW2HyGU+QDpTV4T6v2bnaQgA=
trusted comment: houfeng v1.29.1 checksum manifest
BIXDCmZ/hNqA4d7rA2L3+7o2IvrcklUGMXNvnsfjId3eIfrGIudbMnJaU1K+QOzpm5IKxnUVCNA4BPop0liRBQ==
`

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Header: make(http.Header)}
}
func digest(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }

func TestSignedManifestOfflineAndRestart(t *testing.T) {
	var requests atomic.Int32
	offline := atomic.Bool{}
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if offline.Load() {
			return nil, fmt.Errorf("private upstream detail")
		}
		if strings.HasSuffix(r.URL.Path, "sha256sums.txt.minisig") {
			return response(200, officialSignature), nil
		}
		if strings.HasSuffix(r.URL.Path, "sha256sums.txt") {
			return response(200, officialManifest), nil
		}
		return response(404, ""), nil
	})}
	root := t.TempDir()
	c := New(root, "owner/repo", client)
	request := func(cache *Cache, path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		cache.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	path := "/api/agent/releases/v1.29.1/sha256sums.txt"
	if w := request(c, path); w.Code != 200 || w.Body.String() != officialManifest {
		t.Fatalf("first response: %d %q", w.Code, w.Body.String())
	}
	offline.Store(true)
	restarted := New(root, "owner/repo", client)
	if w := request(restarted, path); w.Code != 200 || w.Body.String() != officialManifest {
		t.Fatalf("offline response: %d", w.Code)
	}
	if requests.Load() != 2 {
		t.Fatalf("upstream requests: %d", requests.Load())
	}
	for _, p := range []string{"/api/agent/releases/v1.29.1/../secret", "/api/agent/releases/v1.29.1/houfeng-agent_v1.29.1_source.tar.gz", "/api/agent/releases/v1.29.1/agent-upgrade.json", "/api/agent/releases/v1.29.1/%2Fsha256sums.txt"} {
		if w := request(restarted, p); w.Code != 404 {
			t.Fatalf("path %q: %d", p, w.Code)
		}
	}
	if _, err := restarted.Release(context.Background(), "v1.29.1"); err == nil {
		t.Fatal("legacy release accepted for online upgrade")
	}
	bundleFile := filepath.Join(root, "b-"+cacheKey("owner/repo", "v1.29.1"))
	if err := os.WriteFile(bundleFile, []byte(`{"manifest":"dGFtcGVyZWQ="}`), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request(restarted, path); w.Code != http.StatusBadGateway {
		t.Fatalf("corrupt bundle served offline: %d", w.Code)
	}
}

func TestAssetCoalescingOfflineRestartAndCorruption(t *testing.T) {
	const data = "verified release bytes"
	var calls atomic.Int32
	gate := make(chan struct{})
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		select {
		case <-gate:
			return response(200, data), nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})}
	root := t.TempDir()
	c := New(root, "owner/repo", client)
	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f, done, err := c.asset(context.Background(), "v1.30.0", "asset", digest(data), "https://github.com/test", 0)
			if err == nil {
				var b []byte
				b, err = io.ReadAll(f)
				done()
				if string(b) != data {
					err = fmt.Errorf("wrong bytes")
				}
			}
			errs <- err
		}()
	}
	// Wait until the fill is actually in progress before releasing it.
	deadline := time.After(time.Second)
	for calls.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("fill did not start")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	close(gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("coalescing issued %d requests", calls.Load())
	}
	offline := New(root, "owner/repo", &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) { return nil, fmt.Errorf("offline") })})
	f, done, err := offline.asset(context.Background(), "v1.30.0", "asset", digest(data), "https://github.com/test", 0)
	if err != nil {
		t.Fatal(err)
	}
	done()
	_ = f
	key := "a-" + cacheKey("owner/repo", "v1.30.0", "asset", digest(data))
	if err := os.WriteFile(filepath.Join(root, key), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := offline.asset(context.Background(), "v1.30.0", "asset", digest(data), "https://github.com/test", 0); err == nil {
		t.Fatal("served corrupt cached asset")
	}
}

func TestAssetRejectsInvalidBytesAndRecovers(t *testing.T) {
	var valid atomic.Bool
	c := New(t.TempDir(), "owner/repo", &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		if valid.Load() {
			return response(200, "good"), nil
		}
		return response(200, "bad"), nil
	})})
	if _, _, err := c.asset(context.Background(), "v1.30.0", "asset", digest("good"), "https://github.com/test", 0); err == nil {
		t.Fatal("accepted bad digest")
	}
	valid.Store(true)
	if _, _, err := c.asset(t.Context(), "v1.30.0", "asset", digest("good"), "https://github.com/test", 5); err == nil || c.Stats().Bytes != 0 {
		t.Fatal("published bytes inconsistent with signed size")
	}
	f, done, err := c.asset(context.Background(), "v1.30.0", "asset", digest("good"), "https://github.com/test", 4)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	b, _ := io.ReadAll(f)
	if string(b) != "good" {
		t.Fatalf("got %q", b)
	}
}

func TestFillCancellationAndSaturation(t *testing.T) {
	c := New(t.TempDir(), "owner/repo", nil)
	started := make(chan struct{})
	stopped := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := c.run(ctx, "same", func(ctx context.Context) (any, error) {
			close(started)
			<-ctx.Done()
			close(stopped)
			return nil, ctx.Err()
		})
		result <- err
	}()
	<-started
	cancel()
	if err := <-result; err != context.Canceled {
		t.Fatalf("got %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("upstream was not canceled")
	}
	for range cap(c.public) {
		c.public <- struct{}{}
	}
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "/api/agent/releases/bootstrap/minisign-0.12-linux.tar.gz", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("saturation returned %d", w.Code)
	}
}

func TestStorageBoundsRestartCleanupAndPinnedEviction(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".fill-orphan"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	d := disk{root: root}
	f, finish, err := d.reserve(10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("content"); err != nil {
		t.Fatal(err)
	}
	name := "a-" + cacheKey("one")
	if err = finish(name, 7); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, ".fill-orphan")); !os.IsNotExist(err) {
		t.Fatalf("orphan remains: %v", err)
	}
	pinned, done, err := d.open(name)
	if err != nil {
		t.Fatal(err)
	}
	_ = pinned
	d.mu.Lock()
	possible := d.evict(cacheLimit)
	d.mu.Unlock()
	if possible {
		t.Fatal("evicted pinned entry")
	}
	done()
	d.mu.Lock()
	possible = d.evict(cacheLimit)
	d.mu.Unlock()
	if !possible {
		t.Fatal("could not evict idle entry")
	}
	if got, available := d.snapshot(); !available || got != 0 {
		t.Fatalf("bytes=%d", got)
	}
}

func TestBootstrapUsesPinnedURLAndRejectsInvalidBytes(t *testing.T) {
	var requested string
	c := New(t.TempDir(), "owner/repo", &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		requested = r.URL.String()
		return response(http.StatusOK, "not the pinned archive"), nil
	})})
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "/api/agent/releases/bootstrap/minisign-0.12-linux.tar.gz", nil))
	if requested != bootstrapURL || w.Code != http.StatusBadGateway {
		t.Fatalf("bootstrap URL %q, status %d", requested, w.Code)
	}
}

func TestFailureIsSanitized(t *testing.T) {
	c := New(t.TempDir(), "owner/repo", &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) { return nil, fmt.Errorf("secret URL token") })})
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "/api/agent/releases/v1.29.1/sha256sums.txt", nil))
	if w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), "secret") || strings.Contains(c.Stats().LastError, "secret") {
		t.Fatalf("failure leaked data: %d %q %+v", w.Code, w.Body.String(), c.Stats())
	}
}
