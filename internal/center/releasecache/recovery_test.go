package releasecache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type interruptedBody struct{}

func (interruptedBody) Read(p []byte) (int, error) { return copy(p, "partial"), io.ErrUnexpectedEOF }

func TestInterruptedFillAndOnlineRepair(t *testing.T) {
	root := t.TempDir()
	const data = "complete verified content"
	broken := true
	c := New(root, "owner/repo", &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		r := response(200, data)
		if broken {
			r.Body = io.NopCloser(interruptedBody{})
		}
		return r, nil
	})})
	load := func() error {
		f, closeFile, err := c.asset(t.Context(), "v1.40.0", "asset", digest(data), "https://github.com/test", int64(len(data)))
		if err != nil {
			return err
		}
		defer closeFile()
		b, err := io.ReadAll(f)
		if err != nil || string(b) != data {
			t.Fatal("returned unverified bytes")
		}
		return nil
	}
	if err := load(); err == nil || c.Stats().Bytes != 0 {
		t.Fatal("interrupted download published")
	}
	broken = false
	if err := load(); err != nil {
		t.Fatal(err)
	}
	key := "a-" + cacheKey(c.repo, "v1.40.0", "asset", digest(data))
	if err := os.WriteFile(filepath.Join(root, key), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := load(); err != nil {
		t.Fatal(err)
	}
}

func TestDiskPressureEvictsOnlyIdleEntries(t *testing.T) {
	d := disk{root: t.TempDir()}
	available := int64(12)
	d.spaceOK = func(need int64) bool { return d.bytes+need <= available }
	write := func(key string) {
		t.Helper()
		f, finish, err := d.reserve(4)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString("data"); err != nil {
			t.Fatal(err)
		}
		if err := finish(key, 4); err != nil {
			t.Fatal(err)
		}
	}
	write("pinned")
	_, release, err := d.open("pinned")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	write("idle")
	available = 8
	write("new")
	if _, err := os.Stat(filepath.Join(d.root, "idle")); !os.IsNotExist(err) {
		t.Fatal("idle entry survived disk pressure")
	}
	available = 4
	if _, _, err := d.reserve(1); !errors.Is(err, errStorage) {
		t.Fatal("reservation exceeded physical headroom")
	}
	if _, err := os.Stat(filepath.Join(d.root, "pinned")); err != nil {
		t.Fatal(err)
	}
}

func TestCacheStatsDistinguishMissingAndUnusableStorage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	c := New(root, "owner/repo", nil)
	if stats := c.Stats(); !stats.Available || stats.Bytes != 0 {
		t.Fatal(stats)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if stats := c.Stats(); stats.Available || stats.LastError != "storage_unavailable" {
		t.Fatal(stats)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if stats := c.Stats(); !stats.Available {
		t.Fatal("missing cache directory was not recreated")
	}
}

func TestBundleWithoutWritableCacheAndBadSignature(t *testing.T) {
	root := filepath.Join(t.TempDir(), "not-directory")
	if err := os.WriteFile(root, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	invalid := false
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if filepath.Base(r.URL.Path) == "sha256sums.txt.minisig" {
			if invalid {
				return response(200, "bad signature"), nil
			}
			return response(200, officialSignature), nil
		}
		return response(200, officialManifest), nil
	})}
	c := New(root, "owner/repo", client)
	if _, err := c.bundle(context.Background(), "v1.29.1"); err != nil {
		t.Fatalf("valid bundle with unwritable cache: %v", err)
	}
	invalid = true
	if _, err := c.bundle(context.Background(), "v1.29.1"); err == nil {
		t.Fatal("accepted invalid signature when cache unavailable")
	}
}

func TestSharedFillContinuesAfterOneCallerCancels(t *testing.T) {
	c := New(t.TempDir(), "owner/repo", nil)
	started := make(chan struct{})
	release := make(chan struct{})
	firstCtx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	second := make(chan error, 1)
	work := func(ctx context.Context) (any, error) {
		close(started)
		select {
		case <-release:
			return "ok", nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	go func() { _, err := c.run(firstCtx, "shared", work); first <- err }()
	<-started
	go func() {
		v, err := c.run(context.Background(), "shared", work)
		if err == nil && v != "ok" {
			err = errors.New("wrong result")
		}
		second <- err
	}()
	// Wait until the second caller has joined before canceling the first.
	deadline := time.After(time.Second)
	for {
		c.mu.Lock()
		f := c.flights["shared"]
		joined := f != nil && f.waiters == 2
		c.mu.Unlock()
		if joined {
			break
		}
		select {
		case <-deadline:
			t.Fatal("second caller did not join")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first caller: %v", err)
	}
	close(release)
	if err := <-second; err != nil {
		t.Fatalf("second caller: %v", err)
	}
}

func TestConcurrentFlightLimit(t *testing.T) {
	c := New(t.TempDir(), "owner/repo", nil)
	entered := make(chan struct{}, cap(c.upstream))
	release := make(chan struct{})
	var wg sync.WaitGroup
	for i := range cap(c.upstream) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = c.run(context.Background(), fmt.Sprint(i), func(context.Context) (any, error) { entered <- struct{}{}; <-release; return nil, nil })
		}()
	}
	for range cap(c.upstream) {
		<-entered
	}
	if _, err := c.run(context.Background(), "over-capacity", func(context.Context) (any, error) { t.Error("unexpected upstream request"); return nil, nil }); err == nil {
		t.Fatal("expected bounded upstream saturation")
	}
	close(release)
	wg.Wait()
}
