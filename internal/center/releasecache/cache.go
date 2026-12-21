// Package releasecache serves verified release assets from a bounded local cache.
package releasecache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

const (
	bootstrapName   = "minisign-0.12-linux.tar.gz"
	bootstrapURL    = "https://github.com/jedisct1/minisign/releases/download/0.12/minisign-0.12-linux.tar.gz"
	bootstrapDigest = "9a599b48ba6eb7b1e80f12f36b94ceca7c00b7a5173c95c3efc88d9822957e73"
	metadataLimit   = 64 << 10
	bundleLimit     = 3 * metadataLimit * 2
	writeTimeout    = 2 * time.Minute
)

var errUnavailable = errors.New("release unavailable")

type Stats struct {
	Available  bool   `json:"available"`
	Bytes      int64  `json:"bytes"`
	LimitBytes int64  `json:"limit_bytes"`
	Hits       uint64 `json:"hits"`
	Misses     uint64 `json:"misses"`
	LastError  string `json:"last_error"`
}

type bundle struct {
	Manifest  []byte `json:"manifest"`
	Signature []byte `json:"signature"`
	Metadata  []byte `json:"metadata,omitempty"`
}

type flight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	value   any
	err     error
}

type Cache struct {
	repo         string
	client       http.Client
	disk         disk
	mu           sync.Mutex
	flights      map[string]*flight
	hits, misses uint64
	lastError    string
	upstream     chan struct{}
	public       chan struct{}
}

// New creates a lazy cache. The supplied client retains its redirect policy;
// its copy uses a longer timeout suitable for release binaries.
func New(root, repo string, client *http.Client) *Cache {
	if client == nil {
		client = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Port() != "" {
				return errUnavailable
			}
			switch req.URL.Hostname() {
			case "github.com", "api.github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
				return nil
			default:
				return errUnavailable
			}
		}}
	}
	copyClient := *client
	copyClient.Timeout = 3 * time.Minute
	return &Cache{repo: repo, client: copyClient, disk: disk{root: root}, flights: make(map[string]*flight), upstream: make(chan struct{}, 8), public: make(chan struct{}, 16)}
}

func (c *Cache) Stats() Stats {
	b, available := c.disk.snapshot()
	c.mu.Lock()
	defer c.mu.Unlock()
	reason := c.lastError
	if !available {
		reason = "storage_unavailable"
	}
	return Stats{Available: available, Bytes: b, LimitBytes: cacheLimit, Hits: c.hits, Misses: c.misses, LastError: reason}
}

func (c *Cache) count(hit bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if hit {
		c.hits++
	} else {
		c.misses++
	}
}

func (c *Cache) failed(err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	reason := "upstream_unavailable"
	switch {
	case errors.Is(err, errStorage):
		reason = "storage_unavailable"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timeout"
	case errors.Is(err, errIntegrity):
		reason = "verification_failed"
	}
	c.mu.Lock()
	c.lastError = reason
	c.mu.Unlock()
}

var errIntegrity = errors.New("release verification failed")

// A fill survives an individual cancellation, but stops when its last caller leaves.
func (c *Cache) run(ctx context.Context, key string, fn func(context.Context) (any, error)) (any, error) {
	c.mu.Lock()
	f := c.flights[key]
	if f == nil {
		select {
		case c.upstream <- struct{}{}:
		default:
			c.mu.Unlock()
			return nil, errUnavailable
		}
		work, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		f = &flight{done: make(chan struct{}), cancel: cancel}
		c.flights[key] = f
		go func() {
			value, err := fn(work)
			c.mu.Lock()
			f.value, f.err = value, err
			if c.flights[key] == f {
				delete(c.flights, key)
			}
			close(f.done)
			c.mu.Unlock()
			cancel()
			<-c.upstream
		}()
	}
	f.waiters++
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		c.mu.Lock()
		f.waiters--
		if f.waiters == 0 {
			if c.flights[key] == f {
				delete(c.flights, key)
			}
			f.cancel()
		}
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-f.done:
		c.mu.Lock()
		f.waiters--
		value, err := f.value, f.err
		c.mu.Unlock()
		return value, err
	}
}

func (c *Cache) fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	for range 2 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, errUnavailable
		}
		res, err := c.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			if res.StatusCode >= 500 {
				continue
			}
			return nil, errUnavailable
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		res.Body.Close()
		if err == nil && int64(len(data)) <= limit {
			return data, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, errUnavailable
}

func (c *Cache) verify(version string, b bundle) (map[string]string, au.Release, error) {
	if len(b.Manifest) > metadataLimit || len(b.Signature) > metadataLimit || len(b.Metadata) > metadataLimit {
		return nil, au.Release{}, errIntegrity
	}
	digests, err := au.VerifyManifest(version, b.Manifest, b.Signature)
	if err != nil {
		return nil, au.Release{}, errIntegrity
	}
	if au.LegacyVersion(version) {
		return digests, au.Release{}, nil
	}
	r, err := au.VerifyRelease(b.Manifest, b.Signature, b.Metadata)
	if err != nil || r.Version != version {
		return nil, au.Release{}, errIntegrity
	}
	return digests, r, nil
}

func (c *Cache) bundle(ctx context.Context, version string) (bundle, error) {
	if err := ctx.Err(); err != nil {
		return bundle{}, err
	}
	if !au.ValidVersion(version) {
		return bundle{}, errUnavailable
	}
	key := "b-" + cacheKey(c.repo, version)
	load := func() (bundle, bool) {
		f, release, err := c.disk.open(key)
		if err != nil {
			return bundle{}, false
		}
		data, err := io.ReadAll(io.LimitReader(f, bundleLimit+1))
		release()
		var b bundle
		if err == nil && len(data) <= bundleLimit && json.Unmarshal(data, &b) == nil {
			if _, _, err = c.verify(version, b); err == nil {
				return b, true
			}
		}
		c.disk.remove(key)
		return bundle{}, false
	}
	if b, ok := load(); ok {
		c.count(true)
		return b, nil
	}
	c.count(false)
	v, err := c.run(ctx, key, func(ctx context.Context) (any, error) {
		if b, ok := load(); ok {
			return b, nil
		}
		var b bundle
		for _, part := range []struct {
			name string
			out  *[]byte
		}{{au.ManifestName, &b.Manifest}, {au.SignatureName, &b.Signature}} {
			url, err := au.AssetURL(c.repo, version, part.name)
			if err != nil {
				return nil, errUnavailable
			}
			*part.out, err = c.fetch(ctx, url, metadataLimit)
			if err != nil {
				return nil, err
			}
		}
		// Authenticate before requesting any metadata.
		if _, err := au.VerifyManifest(version, b.Manifest, b.Signature); err != nil {
			return nil, errIntegrity
		}
		if !au.LegacyVersion(version) {
			url, err := au.AssetURL(c.repo, version, au.MetadataName)
			if err != nil {
				return nil, errUnavailable
			}
			b.Metadata, err = c.fetch(ctx, url, metadataLimit)
			if err != nil {
				return nil, err
			}
		}
		if _, _, err := c.verify(version, b); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := json.Marshal(b)
		if err != nil {
			return nil, errUnavailable
		}
		// Storage failure must not prevent control-plane verification.
		if f, finish, err := c.disk.reserve(int64(len(data))); err == nil {
			if _, err := f.Write(data); err == nil {
				if err := finish(key, int64(len(data))); err != nil {
					c.failed(err)
				}
			} else {
				_ = finish("", 0)
				c.failed(errStorage)
			}
		} else {
			c.failed(err)
		}
		return b, nil
	})
	if err != nil {
		return bundle{}, err
	}
	return v.(bundle), nil
}

// Release returns only signed modern compatibility metadata.
func (c *Cache) Release(ctx context.Context, version string) (au.Release, error) {
	if au.LegacyVersion(version) {
		return au.Release{}, errUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	b, err := c.bundle(ctx, version)
	if err != nil {
		c.failed(err)
		return au.Release{}, err
	}
	_, r, err := c.verify(version, b)
	if err != nil {
		c.failed(err)
	}
	return r, err
}

func (c *Cache) asset(ctx context.Context, version, name, digest, url string, expectedSize int64) (*os.File, func(), error) {
	limit := int64(au.MaxAssetSize)
	if expectedSize > 0 {
		limit = expectedSize
	}
	key := "a-" + cacheKey(c.repo, version, name, digest)
	load := func(ctx context.Context) (*os.File, func(), bool) {
		f, closeFile, err := c.disk.open(key)
		if err != nil {
			return nil, nil, false
		}
		h := sha256.New()
		n, err := io.Copy(h, io.LimitReader(contextReader{ctx, f}, limit+1))
		if err == nil && n <= limit && (expectedSize == 0 || n == expectedSize) && hex.EncodeToString(h.Sum(nil)) == digest {
			if _, err = f.Seek(0, io.SeekStart); err == nil {
				return f, closeFile, true
			}
		}
		closeFile()
		if ctx.Err() == nil {
			c.disk.remove(key)
		}
		return nil, nil, false
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if f, done, ok := load(ctx); ok {
		c.count(true)
		return f, done, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	c.count(false)
	_, err := c.run(ctx, key, func(ctx context.Context) (any, error) {
		if _, done, ok := load(ctx); ok {
			done()
			return nil, nil
		}
		f, finish, err := c.disk.reserve(limit + 1)
		if err != nil {
			return nil, err
		}
		committed := false
		defer func() {
			if !committed {
				_ = finish("", 0)
			}
		}()
		for range 2 {
			if err := f.Truncate(0); err != nil {
				return nil, errStorage
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return nil, errStorage
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return nil, errUnavailable
			}
			res, err := c.client.Do(req)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			if res.StatusCode != http.StatusOK {
				res.Body.Close()
				if res.StatusCode >= 500 {
					continue
				}
				return nil, errUnavailable
			}
			if res.ContentLength > limit {
				res.Body.Close()
				return nil, errIntegrity
			}
			h := sha256.New()
			n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, limit+1))
			res.Body.Close()
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			if n > limit || expectedSize > 0 && n != expectedSize || hex.EncodeToString(h.Sum(nil)) != digest {
				return nil, errIntegrity
			}
			if err := f.Sync(); err != nil {
				return nil, errStorage
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			committed = true
			if err := finish(key, n); err != nil {
				return nil, err
			}
			return nil, nil
		}
		return nil, errUnavailable
	})
	if err != nil {
		return nil, nil, err
	}
	if f, done, ok := load(ctx); ok {
		return f, done, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return nil, nil, errStorage
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func (c *Cache) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	select {
	case c.public <- struct{}{}:
		defer func() { <-c.public }()
	default:
		http.Error(w, "release service busy", http.StatusServiceUnavailable)
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(3*time.Minute + writeTimeout))
	defer controller.SetWriteDeadline(time.Time{})
	path := strings.TrimPrefix(r.URL.Path, au.ReleasePathPrefix)
	if path == r.URL.Path || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(path, "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	version, name := parts[0], parts[1]
	var digest, url string
	var expectedSize int64
	if version == "bootstrap" && name == bootstrapName {
		digest, url = bootstrapDigest, bootstrapURL
	} else {
		if !au.ValidVersion(version) || !au.SupportedAsset(version, name) {
			http.NotFound(w, r)
			return
		}
		b, err := c.bundle(r.Context(), version)
		if err != nil {
			c.failed(err)
			http.Error(w, "release unavailable", http.StatusBadGateway)
			return
		}
		digests, release, err := c.verify(version, b)
		if err != nil {
			c.failed(err)
			http.Error(w, "release unavailable", http.StatusBadGateway)
			return
		}
		switch name {
		case au.ManifestName:
			serveBytes(w, b.Manifest)
			return
		case au.SignatureName:
			serveBytes(w, b.Signature)
			return
		case au.MetadataName:
			serveBytes(w, b.Metadata)
			return
		}
		if !au.LegacyVersion(version) {
			for _, arch := range []string{"amd64", "arm64"} {
				if name == au.AgentAsset(version, arch) {
					expectedSize = release.Assets[arch].Size
				}
			}
		}
		digest = digests[name]
		if !au.ValidDigest(digest) {
			c.failed(errIntegrity)
			http.Error(w, "release unavailable", http.StatusBadGateway)
			return
		}
		url, err = au.AssetURL(c.repo, version, name)
		if err != nil {
			c.failed(err)
			http.Error(w, "release unavailable", http.StatusBadGateway)
			return
		}
	}
	f, done, err := c.asset(r.Context(), version, name, digest, url, expectedSize)
	if err != nil {
		c.failed(err)
		http.Error(w, "release unavailable", http.StatusBadGateway)
		return
	}
	defer done()
	info, err := f.Stat()
	if err != nil || expectedSize > 0 && info.Size() != expectedSize {
		c.failed(errStorage)
		http.Error(w, "release unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
	_ = controller.SetWriteDeadline(time.Now().Add(writeTimeout))
	// Pace large responses independently of control-plane connections.
	const chunk = 256 << 10
	var ticker *time.Ticker
	if info.Size() > chunk {
		ticker = time.NewTicker(time.Second / 16)
		defer ticker.Stop()
	}
	for remaining := info.Size(); remaining > 0; remaining -= chunk {
		if _, err := io.CopyN(w, f, min(remaining, chunk)); err != nil || remaining <= chunk {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

func serveBytes(w http.ResponseWriter, b []byte) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(len(b)))
	_, _ = io.Copy(w, bytes.NewReader(b))
}
