package diagnostics

import (
	"crypto/sha256"
	"math"
	"sync"
	"time"
)

const syncWindow = 60
const maxActiveAgents = 8192

var durationBounds = [...]int64{1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000, 10000, 30000, 60000, 120000}

type SyncSnapshot struct {
	WindowSeconds          int64               `json:"window_seconds"`
	Requests               int64               `json:"requests"`
	Success                int64               `json:"success"`
	AvgMS                  float64             `json:"avg_ms"`
	MaxMS                  float64             `json:"max_ms"`
	P95MS                  int64               `json:"p95_ms"`
	Backfill               int64               `json:"backfill"`
	UploadBytes            int64               `json:"upload_bytes"`
	BackfillBytes          int64               `json:"backfill_bytes"`
	ResponseBytes          int64               `json:"response_bytes"`
	Inflight               int64               `json:"inflight"`
	PeakInflight           int64               `json:"peak_inflight"`
	SlotLimit              int                 `json:"slot_limit"`
	GlobalLimit            int                 `json:"global_limit"`
	IPLimit                int                 `json:"ip_limit"`
	BudgetSeconds          float64             `json:"budget_seconds"`
	Admitted               int                 `json:"admitted"`
	ActiveAgents           int                 `json:"active_agents"`
	ActiveTruncated        bool                `json:"active_truncated"`
	Recorded               int64               `json:"recorded"`
	ExactDuplicate         int64               `json:"exact_duplicate"`
	Suppressed             int64               `json:"suppressed"`
	Deferred               int64               `json:"deferred"`
	RateLimited            int64               `json:"rate_limited"`
	CapacityExhausted      int64               `json:"capacity_exhausted"`
	Frozen                 int64               `json:"frozen"`
	DatabaseErrors         int64               `json:"database_errors"`
	InternalErrors         int64               `json:"internal_errors"`
	Invalid                int64               `json:"invalid"`
	Unauthorized           int64               `json:"unauthorized"`
	Conflicts              int64               `json:"conflicts"`
	Stopping               int64               `json:"stopping"`
	WriteErrors            int64               `json:"write_errors"`
	ReleaseRequests        int64               `json:"release_requests"`
	ReleaseBytes           int64               `json:"release_bytes"`
	ReleaseWriteErrors     int64               `json:"release_write_errors"`
	SlotStages             SlotStages          `json:"slot_stages"`
	SlotOwnership          SlotOwnership       `json:"slot_ownership"`
	CapacityExhaustedTotal int64               `json:"capacity_exhausted_total"`
	LastCapacityExhaustion *CapacityExhaustion `json:"last_capacity_exhaustion"`
}

type SyncEvent struct {
	Duration                           time.Duration
	UploadBytes, ResponseBytes         int64
	Backfill                           bool
	Outcome, Disposition, LiveInstance string
	WriteError                         bool
}

type syncBucket struct {
	second     int64
	used       bool
	snapshot   SyncSnapshot
	durationNS int64
	histogram  [len(durationBounds) + 1]int64
}

// Sync stores one bounded process-local rolling window. Its zero value is ready to use.
type Sync struct {
	mu                              sync.Mutex
	clock                           func() time.Time
	started                         time.Time
	buckets                         [syncWindow]syncBucket
	active                          map[[32]byte]time.Time
	truncatedAt                     time.Time
	lastActiveSweep                 time.Time
	inflight                        int64
	slotLimit, globalLimit, ipLimit int
	budget                          time.Duration
	admitted                        func() int
	slots                           map[*Slot]struct{}
	capacityExhaustedTotal          int64
	lastCapacityExhaustion          *CapacityExhaustion
}

func (s *Sync) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// Configure associates the real limiter with this collector.
func (s *Sync) Configure(clock func() time.Time, slots, global, ip int, budget time.Duration, admitted func() int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock, s.slotLimit, s.globalLimit, s.ipLimit, s.budget, s.admitted = clock, slots, global, ip, budget, admitted
	if s.started.IsZero() {
		s.started = s.now()
	}
}

func (s *Sync) bucket(now time.Time) *syncBucket {
	if s.started.IsZero() {
		s.started = now
	}
	sec := int64(now.Sub(s.started) / time.Second)
	index := int((sec%syncWindow + syncWindow) % syncWindow)
	b := &s.buckets[index]
	if !b.used || b.second != sec {
		*b = syncBucket{second: sec, used: true}
	}
	return b
}

func (s *Sync) Record(event SyncEvent) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	b := s.bucket(now)
	v := &b.snapshot
	v.Requests++
	v.UploadBytes += event.UploadBytes
	v.ResponseBytes += event.ResponseBytes
	if event.Backfill {
		v.Backfill++
		v.BackfillBytes += event.UploadBytes
	}
	if event.WriteError {
		v.WriteErrors++
	}
	ns := event.Duration.Nanoseconds()
	if ns < 0 {
		ns = 0
	}
	b.durationNS += ns
	ms := float64(ns) / float64(time.Millisecond)
	if ms > v.MaxMS {
		v.MaxMS = ms
	}
	idx := len(durationBounds)
	for i, bound := range durationBounds {
		if ms <= float64(bound) {
			idx = i
			break
		}
	}
	b.histogram[idx]++
	switch event.Outcome {
	case "success":
		v.Success++
	case "rate_limited":
		v.RateLimited++
	case "capacity_exhausted":
		v.CapacityExhausted++
	case "frozen":
		v.Frozen++
	case "database_errors":
		v.DatabaseErrors++
	case "internal_errors":
		v.InternalErrors++
	case "invalid":
		v.Invalid++
	case "unauthorized":
		v.Unauthorized++
	case "conflicts":
		v.Conflicts++
	case "stopping":
		v.Stopping++
	}
	if event.Outcome == "success" {
		switch event.Disposition {
		case "recorded":
			v.Recorded++
		case "exact_duplicate":
			v.ExactDuplicate++
		case "suppressed":
			v.Suppressed++
		case "deferred":
			v.Deferred++
		}
	}
	if event.Outcome == "success" && event.LiveInstance != "" {
		if s.active == nil {
			s.active = make(map[[32]byte]time.Time)
		}
		key := sha256.Sum256([]byte(event.LiveInstance))
		if _, ok := s.active[key]; !ok && len(s.active) >= maxActiveAgents && (s.lastActiveSweep.IsZero() || now.Sub(s.lastActiveSweep) >= time.Second || now.Before(s.lastActiveSweep)) {
			for id, seen := range s.active {
				if !seen.After(now.Add(-time.Minute)) {
					delete(s.active, id)
				}
			}
			s.lastActiveSweep = now
		}
		if _, ok := s.active[key]; ok || len(s.active) < maxActiveAgents {
			s.active[key] = now
		} else {
			s.truncatedAt = now
		}
	}
}

func (s *Sync) RecordRelease(bytes int64, writeError bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := &s.bucket(s.now()).snapshot
	v.ReleaseRequests++
	v.ReleaseBytes += bytes
	if writeError {
		v.ReleaseWriteErrors++
	}
}

func (s *Sync) Snapshot() SyncSnapshot {
	if s == nil {
		return SyncSnapshot{}
	}
	s.mu.Lock()
	now := s.now()
	v := SyncSnapshot{Inflight: s.inflight, SlotLimit: s.slotLimit, GlobalLimit: s.globalLimit, IPLimit: s.ipLimit, BudgetSeconds: s.budget.Seconds(), CapacityExhaustedTotal: s.capacityExhaustedTotal}
	v.SlotStages, v.SlotOwnership = s.slotSnapshot(now)
	if s.lastCapacityExhaustion != nil {
		last := *s.lastCapacityExhaustion
		v.LastCapacityExhaustion = &last
	}
	if !s.started.IsZero() {
		v.WindowSeconds = int64(math.Ceil(now.Sub(s.started).Seconds()))
		if v.WindowSeconds < 0 {
			v.WindowSeconds = 0
		}
		if v.WindowSeconds > syncWindow {
			v.WindowSeconds = syncWindow
		}
	}
	var totalNS int64
	var histogram [len(durationBounds) + 1]int64
	second := int64(now.Sub(s.started) / time.Second)
	for i := range s.buckets {
		b := &s.buckets[i]
		if !b.used || b.second > second || b.second <= second-syncWindow {
			continue
		}
		x := b.snapshot
		v.Requests += x.Requests
		v.Success += x.Success
		v.Backfill += x.Backfill
		v.UploadBytes += x.UploadBytes
		v.BackfillBytes += x.BackfillBytes
		v.ResponseBytes += x.ResponseBytes
		if x.MaxMS > v.MaxMS {
			v.MaxMS = x.MaxMS
		}
		if x.PeakInflight > v.PeakInflight {
			v.PeakInflight = x.PeakInflight
		}
		v.Recorded += x.Recorded
		v.ExactDuplicate += x.ExactDuplicate
		v.Suppressed += x.Suppressed
		v.Deferred += x.Deferred
		v.RateLimited += x.RateLimited
		v.CapacityExhausted += x.CapacityExhausted
		v.Frozen += x.Frozen
		v.DatabaseErrors += x.DatabaseErrors
		v.InternalErrors += x.InternalErrors
		v.Invalid += x.Invalid
		v.Unauthorized += x.Unauthorized
		v.Conflicts += x.Conflicts
		v.Stopping += x.Stopping
		v.WriteErrors += x.WriteErrors
		v.ReleaseRequests += x.ReleaseRequests
		v.ReleaseBytes += x.ReleaseBytes
		v.ReleaseWriteErrors += x.ReleaseWriteErrors
		totalNS += b.durationNS
		for j, n := range b.histogram {
			histogram[j] += n
		}
	}
	if v.Inflight > v.PeakInflight {
		v.PeakInflight = v.Inflight
	}
	if v.Requests > 0 {
		v.AvgMS = float64(totalNS) / float64(v.Requests) / float64(time.Millisecond)
		threshold := (v.Requests*95 + 99) / 100
		var n int64
		for i, count := range histogram {
			n += count
			if n >= threshold {
				if i < len(durationBounds) {
					v.P95MS = durationBounds[i]
				} else {
					v.P95MS = int64(math.Ceil(v.MaxMS))
				}
				break
			}
		}
	}
	for id, seen := range s.active {
		if !seen.After(now.Add(-time.Minute)) {
			delete(s.active, id)
		}
	}
	v.ActiveAgents = len(s.active)
	v.ActiveTruncated = !s.truncatedAt.IsZero() && s.truncatedAt.After(now.Add(-time.Minute))
	admitted := s.admitted
	s.mu.Unlock()
	if admitted != nil {
		v.Admitted = admitted()
	}
	return v
}
