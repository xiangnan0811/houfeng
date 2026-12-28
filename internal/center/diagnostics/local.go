package diagnostics

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"houfeng/internal/center/releasecache"
)

const (
	localInterval   = 10 * time.Second
	maxNetworkBytes = 256 << 10
	maxInterfaces   = 256
)

type NetworkInterfaceSnapshot struct {
	Name    string `json:"name"`
	RXBytes uint64 `json:"rx_bytes"`
	TXBytes uint64 `json:"tx_bytes"`
}

type NetworkSnapshot struct {
	Status          string                     `json:"status"`
	SampledAt       *time.Time                 `json:"sampled_at"`
	IntervalSeconds float64                    `json:"interval_seconds"`
	Interfaces      []NetworkInterfaceSnapshot `json:"interfaces"`
	Partial         bool                       `json:"partial"`
}

type LocalSnapshot struct {
	Network    NetworkSnapshot                    `json:"network"`
	Filesystem *releasecache.DiagnosticFilesystem `json:"filesystem"`
	Cache      releasecache.DiagnosticSnapshot    `json:"cache"`
}

type networkCounters struct{ rx, tx uint64 }

// Local collects bounded network-namespace and cache-volume observations.
type Local struct {
	cache           *releasecache.Cache
	mu              sync.RWMutex
	snapshot        LocalSnapshot
	sampleMu        sync.Mutex
	previous        map[string]networkCounters
	previousAt      time.Time
	previousPartial bool
	readNetwork     func() (map[string]networkCounters, bool, error)
}

func NewLocal(cache *releasecache.Cache) *Local {
	cacheSnapshot, filesystem := cache.Diagnostics()
	return &Local{cache: cache, snapshot: LocalSnapshot{
		Network:    NetworkSnapshot{Status: "pending", Interfaces: []NetworkInterfaceSnapshot{}},
		Cache:      cacheSnapshot,
		Filesystem: filesystem,
	}, readNetwork: readNetworkCounters}
}

// Snapshot returns a copy safe for concurrent callers to modify.
func (l *Local) Snapshot() LocalSnapshot {
	l.mu.RLock()
	defer l.mu.RUnlock()
	s := l.snapshot
	s.Network.Interfaces = append([]NetworkInterfaceSnapshot{}, s.Network.Interfaces...)
	if s.Network.SampledAt != nil {
		t := *s.Network.SampledAt
		s.Network.SampledAt = &t
	}
	if s.Filesystem != nil {
		fs := *s.Filesystem
		s.Filesystem = &fs
	}
	if s.Cache.Bytes != nil {
		v := *s.Cache.Bytes
		s.Cache.Bytes = &v
	}
	if s.Cache.Hits != nil {
		v := *s.Cache.Hits
		s.Cache.Hits = &v
	}
	if s.Cache.Misses != nil {
		v := *s.Cache.Misses
		s.Cache.Misses = &v
	}
	return s
}

// Run samples immediately and then at ten-second intervals until canceled.
func (l *Local) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		l.sample(time.Now())
		timer := time.NewTimer(localInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
	return nil
}

func (l *Local) sample(now time.Time) {
	l.sampleMu.Lock()
	defer l.sampleMu.Unlock()
	counters, partial, err := l.readNetwork()
	stamp := now.UTC()
	network := NetworkSnapshot{Status: "pending", SampledAt: &stamp, Interfaces: []NetworkInterfaceSnapshot{}, Partial: partial}
	if err != nil {
		network.Status = "unavailable"
		l.previous, l.previousAt, l.previousPartial = nil, time.Time{}, false
	} else {
		interval := now.Sub(l.previousAt).Seconds()
		if l.previous != nil && interval > 0 {
			network.Status, network.IntervalSeconds = "ok", interval
			network.Partial = network.Partial || l.previousPartial
			for name, current := range counters {
				old, exists := l.previous[name]
				if !exists || current.rx < old.rx || current.tx < old.tx {
					network.Partial = true
					continue
				}
				network.Interfaces = append(network.Interfaces, NetworkInterfaceSnapshot{Name: name, RXBytes: current.rx - old.rx, TXBytes: current.tx - old.tx})
			}
			for name := range l.previous {
				if _, exists := counters[name]; !exists {
					network.Partial = true
				}
			}
			sort.Slice(network.Interfaces, func(i, j int) bool { return network.Interfaces[i].Name < network.Interfaces[j].Name })
		}
		l.previous, l.previousAt, l.previousPartial = counters, now, partial
	}
	cache, filesystem := l.cache.Diagnostics()
	l.mu.Lock()
	l.snapshot = LocalSnapshot{Network: network, Filesystem: filesystem, Cache: cache}
	l.mu.Unlock()
}

func readNetworkCounters() (map[string]networkCounters, bool, error) {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	return parseNetworkCounters(f)
}

func parseNetworkCounters(r io.Reader) (map[string]networkCounters, bool, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxNetworkBytes+1))
	if err != nil {
		return nil, false, err
	}
	partial := len(data) > maxNetworkBytes
	if partial {
		data = data[:maxNetworkBytes]
		if end := bytes.LastIndexByte(data, '\n'); end >= 0 {
			data = data[:end+1]
		} else {
			data = nil
		}
	}
	result := make(map[string]networkCounters)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 1024), maxNetworkBytes)
	line := 0
	for scanner.Scan() {
		line++
		if line <= 2 {
			continue
		}
		name, fields, found := strings.Cut(scanner.Text(), ":")
		name = strings.TrimSpace(name)
		if !found || name == "" || len(name) > 64 {
			partial = true
			continue
		}
		if name == "lo" {
			continue
		}
		parts := strings.Fields(fields)
		if len(parts) < 16 {
			partial = true
			continue
		}
		rx, rxErr := strconv.ParseUint(parts[0], 10, 64)
		tx, txErr := strconv.ParseUint(parts[8], 10, 64)
		if rxErr != nil || txErr != nil {
			partial = true
			continue
		}
		if len(result) == maxInterfaces {
			partial = true
			continue
		}
		result[name] = networkCounters{rx: rx, tx: tx}
	}
	if err := scanner.Err(); err != nil {
		return nil, partial, err
	}
	if line < 2 {
		return nil, partial, io.ErrUnexpectedEOF
	}
	return result, partial, nil
}
