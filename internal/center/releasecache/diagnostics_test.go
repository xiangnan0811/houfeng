package releasecache

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestDiagnosticsDoesNotInitializeCache(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	c := New(root, "", nil)
	got, fs := c.Diagnostics()
	if got.Status != "pending" || got.Bytes != nil || got.Available || fs != nil {
		t.Fatalf("uninitialized cache: %+v, filesystem=%+v", got, fs)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("diagnostics created cache: %v", err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	fill := filepath.Join(root, ".fill-existing")
	if err := os.WriteFile(fill, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	got, fs = c.Diagnostics()
	if got.Status != "pending" || got.Bytes != nil || fs == nil || fs.TotalBytes == 0 {
		t.Fatalf("existing uninitialized cache: %+v, filesystem=%+v", got, fs)
	}
	if _, err := os.Stat(fill); err != nil {
		t.Fatalf("diagnostics changed files: %v", err)
	}
	c.Stats()
	got, fs = c.Diagnostics()
	if got.Status != "ok" || !got.Available || got.Bytes == nil || *got.Bytes != 0 || fs == nil {
		t.Fatalf("initialized cache: %+v, filesystem=%+v", got, fs)
	}
}

func TestDiagnosticsConcurrentCacheActivity(t *testing.T) {
	c := New(t.TempDir(), "", nil)
	c.Stats()
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				c.count(true)
				c.Stats()
			}
		}()
	}
	for range 400 {
		c.Diagnostics()
	}
	wg.Wait()
	got, _ := c.Diagnostics()
	if got.Hits == nil || *got.Hits != 400 || got.Bytes == nil || *got.Bytes != 0 {
		t.Fatalf("final metrics: %+v", got)
	}
}

func TestDiagnosticsDoesNotWaitForCacheLocks(t *testing.T) {
	c := New(t.TempDir(), "", nil)
	c.disk.mu.Lock()
	got, fs := c.Diagnostics()
	c.disk.mu.Unlock()
	if got.Status != "busy" || got.Bytes != nil || fs != nil {
		t.Fatalf("disk busy: %+v, %+v", got, fs)
	}
	c.mu.Lock()
	got, _ = c.Diagnostics()
	c.mu.Unlock()
	if got.Status != "busy" || got.Hits != nil || got.Misses != nil {
		t.Fatalf("metrics busy: %+v", got)
	}
}
