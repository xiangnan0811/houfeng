package releasecache

import (
	"os"

	"golang.org/x/sys/unix"
)

// DiagnosticSnapshot is a passive, potentially incomplete view of the cache.
// Nil counters mean they could not be observed without waiting or initialization.
type DiagnosticSnapshot struct {
	Available  bool    `json:"available"`
	Bytes      *int64  `json:"bytes"`
	LimitBytes int64   `json:"limit_bytes"`
	Hits       *uint64 `json:"hits"`
	Misses     *uint64 `json:"misses"`
	LastError  string  `json:"last_error"`
	Status     string  `json:"status"`
}

// DiagnosticFilesystem describes the volume containing the cache directory.
type DiagnosticFilesystem struct {
	TotalBytes     uint64 `json:"total_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
}

// Diagnostics does not initialize, create, scan or evict cache entries. It
// skips busy locks so a diagnostics read cannot delay cache operations.
func (c *Cache) Diagnostics() (DiagnosticSnapshot, *DiagnosticFilesystem) {
	result := DiagnosticSnapshot{LimitBytes: cacheLimit, Status: "pending"}
	if c == nil {
		return result, nil
	}
	if c.mu.TryLock() {
		hits, misses := c.hits, c.misses
		result.Hits, result.Misses, result.LastError = &hits, &misses, c.lastError
		c.mu.Unlock()
	} else {
		result.Status = "busy"
	}
	if !c.disk.mu.TryLock() {
		result.Status = "busy"
		return result, nil
	}
	ready, bytes, root := c.disk.ready, c.disk.bytes, c.disk.root
	active := make([]string, 0, len(c.disk.active))
	for path := range c.disk.active {
		active = append(active, path)
	}
	c.disk.mu.Unlock()

	// Only the cache directory identifies its actual volume; a parent may live
	// on a different mount, and the directory may not exist before first use.
	var fs unix.Statfs_t
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() || unix.Statfs(root, &fs) != nil {
		if ready {
			result.Status = "unavailable"
			result.LastError = "storage_unavailable"
		}
		return result, nil
	}
	filesystem := &DiagnosticFilesystem{TotalBytes: fs.Blocks * uint64(fs.Bsize), AvailableBytes: fs.Bavail * uint64(fs.Bsize)}
	if ready {
		result.Available = true
		complete := true
		for _, path := range active {
			info, err := os.Stat(path)
			if err != nil {
				complete = false
				break
			}
			bytes += info.Size()
		}
		if complete {
			result.Bytes = &bytes
		}
		if result.Status != "busy" {
			result.Status = "ok"
			if !complete {
				result.Status = "busy"
			}
		}
	}
	return result, filesystem
}
