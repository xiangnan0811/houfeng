package releasecache

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const cacheLimit int64 = 1 << 30

var errStorage = errors.New("release cache storage unavailable")

type entry struct {
	size int64
	used time.Time
	refs int
}

type disk struct {
	root     string
	mu       sync.Mutex
	ready    bool
	entries  map[string]*entry
	active   map[string]struct{}
	bytes    int64
	reserved int64
	spaceOK  func(int64) bool
}

func cacheKey(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		io.WriteString(h, p)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (d *disk) init() error {
	if d.ready {
		info, err := os.Stat(d.root)
		if err == nil && info.IsDir() {
			return nil
		}
		if !os.IsNotExist(err) || len(d.active) != 0 {
			return errStorage
		}
		d.ready = false
	}
	if err := os.MkdirAll(d.root, 0700); err != nil {
		return errStorage
	}
	items, err := os.ReadDir(d.root)
	if err != nil {
		return errStorage
	}
	if d.spaceOK == nil {
		d.spaceOK = func(need int64) bool {
			const headroom = 128 << 20
			var fs unix.Statfs_t
			return unix.Statfs(d.root, &fs) == nil && uint64(need+headroom) <= fs.Bavail*uint64(fs.Bsize)
		}
	}
	d.entries = make(map[string]*entry)
	d.active = make(map[string]struct{})
	d.bytes = 0
	for _, item := range items {
		name := item.Name()
		if strings.HasPrefix(name, ".fill-") {
			_ = os.Remove(filepath.Join(d.root, name))
			continue
		}
		if len(name) != 66 || (name[:2] != "a-" && name[:2] != "b-") {
			continue
		}
		if _, err := hex.DecodeString(name[2:]); err != nil {
			continue
		}
		info, err := item.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		d.entries[name] = &entry{size: info.Size(), used: info.ModTime()}
		d.bytes += info.Size()
	}
	d.ready = true
	d.evict(0)
	return nil
}

func (d *disk) fits(need int64) bool {
	if d.bytes+d.reserved+need > cacheLimit {
		return false
	}
	if need == 0 {
		return true
	}
	return d.spaceOK(need + d.reserved)
}

// evict is called with the lock held. Pinned files cannot be removed while served.
func (d *disk) evict(need int64) bool {
	if d.fits(need) {
		return true
	}
	type candidate struct {
		name string
		used time.Time
	}
	var candidates []candidate
	for name, e := range d.entries {
		if e.refs == 0 {
			candidates = append(candidates, candidate{name, e.used})
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].used.Before(candidates[j].used) })
	for _, c := range candidates {
		if err := os.Remove(filepath.Join(d.root, c.name)); err != nil && !os.IsNotExist(err) {
			continue
		}
		d.bytes -= d.entries[c.name].size
		delete(d.entries, c.name)
		if d.fits(need) {
			return true
		}
	}
	return false
}

func (d *disk) open(name string) (*os.File, func(), error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.init(); err != nil {
		return nil, nil, err
	}
	e := d.entries[name]
	if e == nil {
		return nil, nil, os.ErrNotExist
	}
	f, err := os.Open(filepath.Join(d.root, name))
	if err != nil {
		d.bytes -= e.size
		delete(d.entries, name)
		return nil, nil, err
	}
	e.refs++
	e.used = time.Now()
	// Persist recency for eviction after restart; a failure does not affect integrity.
	_ = os.Chtimes(filepath.Join(d.root, name), e.used, e.used)
	return f, func() { d.mu.Lock(); e.refs--; d.mu.Unlock(); _ = f.Close() }, nil
}

func (d *disk) remove(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e := d.entries[name]; e != nil && e.refs == 0 {
		if err := os.Remove(filepath.Join(d.root, name)); err == nil || os.IsNotExist(err) {
			d.bytes -= e.size
			delete(d.entries, name)
		}
	}
}

// reserve bounds both committed entries and simultaneous temporary fills.
func (d *disk) reserve(size int64) (*os.File, func(string, int64) error, error) {
	d.mu.Lock()
	if err := d.init(); err != nil {
		d.mu.Unlock()
		return nil, nil, err
	}
	if size < 0 || !d.evict(size) {
		d.mu.Unlock()
		return nil, nil, errStorage
	}
	d.reserved += size
	f, err := os.CreateTemp(d.root, ".fill-")
	if err != nil {
		d.reserved -= size
		d.mu.Unlock()
		return nil, nil, errStorage
	}
	d.active[f.Name()] = struct{}{}
	d.mu.Unlock()
	return f, func(name string, actual int64) error {
		err := f.Close()
		d.mu.Lock()
		defer d.mu.Unlock()
		defer func() { d.reserved -= size; delete(d.active, f.Name()) }()
		if name == "" || err != nil || actual < 0 || actual > size {
			_ = os.Remove(f.Name())
			if err != nil {
				return errStorage
			}
			return nil
		}
		if old := d.entries[name]; old != nil && old.refs != 0 {
			_ = os.Remove(f.Name())
			return errStorage
		}
		if err := os.Rename(f.Name(), filepath.Join(d.root, name)); err != nil {
			_ = os.Remove(f.Name())
			return errStorage
		}
		if old := d.entries[name]; old != nil {
			d.bytes -= old.size
		}
		d.entries[name] = &entry{size: actual, used: time.Now()}
		d.bytes += actual
		return nil
	}, nil
}

func (d *disk) snapshot() (int64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.init() != nil {
		return 0, false
	}
	bytes := d.bytes
	for path := range d.active {
		if info, err := os.Stat(path); err == nil {
			bytes += info.Size()
		}
	}
	return bytes, true
}
