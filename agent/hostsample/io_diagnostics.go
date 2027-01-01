package hostsample

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// IODiagnostics describes one host observation. Nil means unavailable, including
// latency during an interval with no completed reads or writes.
type IODiagnostics struct {
	DiskAwaitMS    *float64 `json:"disk_await_ms,omitempty"`
	DiskQueueDepth *float64 `json:"disk_queue_depth,omitempty"`
	IOPSISomePct   *float64 `json:"io_psi_some_pct,omitempty"`
	IOPSIFullPct   *float64 `json:"io_psi_full_pct,omitempty"`
}

type diskIdentity struct {
	major, minor uint32
	name         string
}

type diskIOCounters struct {
	reads, writes, readMS, writeMS, weightedMS uint64
}

type diskIOSnapshot struct {
	at                         time.Time
	devices                    map[diskIdentity]diskIOCounters
	invalidAwait, invalidQueue bool
}

func (s *diskIOSnapshot) addDevice(fields []string) {
	major, errMajor := strconv.ParseUint(fields[0], 10, 32)
	minor, errMinor := strconv.ParseUint(fields[1], 10, 32)
	id := diskIdentity{uint32(major), uint32(minor), strings.Clone(fields[2])}
	if _, duplicate := s.devices[id]; duplicate || errMajor != nil || errMinor != nil {
		s.invalidAwait, s.invalidQueue = true, true
		return
	}
	counter := func(i int, invalid *bool) uint64 {
		if i < len(fields) {
			if v, err := strconv.ParseUint(fields[i], 10, 64); err == nil {
				return v
			}
		}
		*invalid = true
		return 0
	}
	s.devices[id] = diskIOCounters{
		reads: counter(3, &s.invalidAwait), readMS: counter(6, &s.invalidAwait),
		writes: counter(7, &s.invalidAwait), writeMS: counter(10, &s.invalidAwait),
		weightedMS: counter(13, &s.invalidQueue),
	}
}

func addDiskDelta(sum *uint64, before, after uint64) bool {
	if after < before || after-before > math.MaxUint64-*sum {
		return false
	}
	*sum += after - before
	return true
}

func (d *IODiagnostics) diskRates(previous, current *diskIOSnapshot) {
	if previous == nil || len(current.devices) == 0 || len(previous.devices) != len(current.devices) {
		return
	}
	elapsed := current.at.Sub(previous.at)
	if elapsed <= 0 {
		return
	}
	awaitOK := !previous.invalidAwait && !current.invalidAwait
	queueOK := !previous.invalidQueue && !current.invalidQueue
	var completed, spentMS, weightedMS uint64
	for id, after := range current.devices {
		before, ok := previous.devices[id]
		if !ok {
			return
		}
		awaitOK = awaitOK && addDiskDelta(&completed, before.reads, after.reads) &&
			addDiskDelta(&completed, before.writes, after.writes) &&
			addDiskDelta(&spentMS, before.readMS, after.readMS) &&
			addDiskDelta(&spentMS, before.writeMS, after.writeMS)
		queueOK = queueOK && addDiskDelta(&weightedMS, before.weightedMS, after.weightedMS)
	}
	if awaitOK && completed > 0 {
		d.DiskAwaitMS = new(float64(spentMS) / float64(completed))
	}
	if queueOK {
		// Weighted time measures all outstanding I/O, including concurrent requests.
		d.DiskQueueDepth = new(float64(weightedMS) / (float64(elapsed) / float64(time.Millisecond)))
	}
}

func (d *IODiagnostics) readPressure(raw []byte) {
	for line := range strings.Lines(string(raw)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		for _, field := range fields[1:] {
			value, ok := strings.CutPrefix(field, "avg10=")
			if !ok {
				continue
			}
			pct, err := strconv.ParseFloat(value, 64)
			if err == nil && pct >= 0 && pct <= 100 {
				switch fields[0] {
				case "some":
					d.IOPSISomePct = &pct
				case "full":
					d.IOPSIFullPct = &pct
				}
			}
			break
		}
	}
}
