// Package telemetry folds disjoint sets of observations into historical windows.
// Only actual observations are eligible for display as representative points.
package telemetry

import (
	"math"
	"slices"
	"time"
)

type Sample struct {
	At           time.Time
	Values       map[string]float64 `json:",omitempty"`
	Backfilled   bool               `json:",omitempty"`
	Maintenance  bool               `json:",omitempty"`
	Event        bool               `json:",omitempty"`
	ReceivedAt   time.Time
	AgentVersion string `json:",omitempty"`
	NetworkScope string `json:",omitempty"`
}

type Stat struct {
	N, Backfilled, Maintenance int64
	Sum, Min, Max              float64
	MinAt, MaxAt               time.Time
	EstimatedBytes             float64 `json:",omitempty"`
	CoveredSeconds             float64 `json:",omitempty"`
}

type Window struct {
	N, Backfilled, Maintenance int64
	First, Last                time.Time
	Stats                      map[string]Stat
	Points, Events             []Sample
	Runs                       []Interval `json:",omitempty"`
	MaxGapMS, Gaps             int64
	Partial                    bool
	ReceivedAt                 time.Time
	AgentVersion, NetworkScope string
	// Offline replay cannot fill holes in the live receipt timeline.
	LiveFirst, LiveLast time.Time
}

func scope(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" || a == b {
		return a
	}
	return "mixed"
}

func (s *Stat) add(t Stat) {
	if s.N == 0 || t.Min < s.Min || (t.Min == s.Min && t.MinAt.Before(s.MinAt)) {
		s.Min, s.MinAt = t.Min, t.MinAt
	}
	if s.N == 0 || t.Max > s.Max || (t.Max == s.Max && t.MaxAt.Before(s.MaxAt)) {
		s.Max, s.MaxAt = t.Max, t.MaxAt
	}
	s.N += t.N
	s.Sum += t.Sum
	s.EstimatedBytes += t.EstimatedBytes
	s.CoveredSeconds += t.CoveredSeconds
	s.Maintenance += t.Maintenance
	s.Backfilled += t.Backfilled
}

// A long receipt gap is a diagnostic observation, not an offline incident.
const gapThreshold = 10*time.Second + 10*time.Millisecond

func (w *Window) gap(from, to time.Time) {
	d := to.Sub(from)
	w.MaxGapMS = max(w.MaxGapMS, d.Milliseconds())
	if d > gapThreshold {
		w.Gaps++
	}
}

func (w *Window) observe(s Sample) {
	if w.N == 0 || s.At.Before(w.First) {
		w.First = s.At
	}
	if w.N == 0 || s.At.After(w.Last) {
		w.Last = s.At
	}
	if w.N == 0 || s.ReceivedAt.After(w.ReceivedAt) {
		w.ReceivedAt, w.AgentVersion = s.ReceivedAt, s.AgentVersion
	}
	w.NetworkScope = scope(w.NetworkScope, s.NetworkScope)
	w.N++
	if s.Backfilled {
		w.Backfilled++
	}
	if s.Maintenance {
		w.Maintenance++
	}
}

// Heartbeats accepts ordered receipt times for live rows and observation times
// for backfill. Backfill is counted but never establishes live connectivity.
func Heartbeats(samples []Sample) Window {
	var w Window
	for _, s := range samples {
		w.observe(s)
		if s.Backfilled {
			continue
		}
		if w.LiveFirst.IsZero() {
			w.LiveFirst = s.At
		} else {
			w.gap(w.LiveLast, s.At)
		}
		w.LiveLast = s.At
	}
	return w
}

// Compress consumes an ordered slice from a single instance. Values contains
// only valid metrics. Missing readings never contribute to a denominator.
func Compress(samples []Sample) Window {
	if len(samples) == 0 {
		return Window{}
	}
	w := Window{Stats: make(map[string]Stat, len(samples[0].Values))}
	runStart := samples[0].At
	for i, s := range samples {
		w.observe(s)
		for name, v := range s.Values {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			st := w.Stats[name]
			p := Stat{N: 1, Sum: v, Min: v, Max: v, MinAt: s.At, MaxAt: s.At}
			if s.Backfilled {
				p.Backfilled = 1
			}
			if s.Maintenance {
				p.Maintenance = 1
			}
			// The rate at the right endpoint describes the preceding interval.
			// Do not extrapolate through gaps, replay, reboots or batch edges.
			if i > 0 && !s.Backfilled && !samples[i-1].Backfilled {
				switch name {
				case "net_in_bytes_per_sec", "net_out_bytes_per_sec", "disk_read_bytes_per_sec", "disk_write_bytes_per_sec":
					prev := samples[i-1]
					d := s.At.Sub(prev.At)
					_, ok := prev.Values[name]
					if ok && d > 0 && d <= gapThreshold && v >= 0 && prev.NetworkScope == s.NetworkScope && !boundary(prev, s) {
						p.CoveredSeconds = d.Seconds()
						p.EstimatedBytes = v * p.CoveredSeconds
					}
				}
			}
			st.add(p)
			w.Stats[name] = st
		}
		if i > 0 && s.At.Sub(samples[i-1].At) > hostContinuity {
			w.Runs = append(w.Runs, Interval{runStart, samples[i-1].At})
			runStart = s.At
		}
		if s.Event || (i > 0 && boundary(samples[i-1], s)) {
			w.Events = append(w.Events, s)
		}
	}
	if len(w.Runs) > 0 {
		w.Runs = append(w.Runs, Interval{runStart, w.Last})
	}
	w.Points = selectPoints(samples)
	return w
}

func boundary(a, b Sample) bool {
	if a.Maintenance != b.Maintenance {
		return true
	}
	for _, k := range []string{"mem_total_bytes", "disk_total_bytes", "uptime_seconds"} {
		x, left := a.Values[k]
		y, right := b.Values[k]
		if left && right && x != y && (k != "uptime_seconds" || x > y) {
			return true
		}
	}
	return false
}

func ordered(a, b []Sample) []Sample {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	both := slices.Concat(a, b)
	if a[len(a)-1].At.After(b[0].At) {
		slices.SortStableFunc(both, func(a, b Sample) int { return a.At.Compare(b.At) })
	}
	return both
}

// Merge accepts disjoint rows, including batches whose time ranges overlap.
// The caller retires the sources in the same transaction. Never derive stats
// from the selected points, which deliberately overrepresent unusual activity.
func Merge(a, b Window) Window {
	if a.N == 0 {
		return b
	}
	if b.N == 0 {
		return a
	}
	if b.First.Before(a.First) {
		a, b = b, a
	}
	w := a
	w.N += b.N
	w.Backfilled += b.Backfilled
	w.Maintenance += b.Maintenance
	if b.Last.After(w.Last) {
		w.Last = b.Last
	}
	if b.ReceivedAt.After(w.ReceivedAt) {
		w.ReceivedAt, w.AgentVersion = b.ReceivedAt, b.AgentVersion
	}
	w.NetworkScope = scope(a.NetworkScope, b.NetworkScope)
	w.Partial = a.Partial || b.Partial
	w.MaxGapMS = max(a.MaxGapMS, b.MaxGapMS)
	w.Gaps += b.Gaps
	if !b.LiveFirst.IsZero() {
		switch {
		case a.LiveFirst.IsZero():
			w.LiveFirst, w.LiveLast = b.LiveFirst, b.LiveLast
		case !b.LiveFirst.Before(a.LiveLast):
			w.gap(a.LiveLast, b.LiveFirst)
			w.LiveLast = b.LiveLast
		case !a.LiveFirst.Before(b.LiveLast):
			w.gap(b.LiveLast, a.LiveFirst)
			w.LiveFirst = b.LiveFirst
		default:
			// Interior intervals cannot be reconstructed from endpoints.
			w.Partial = true
			if b.LiveFirst.Before(w.LiveFirst) {
				w.LiveFirst = b.LiveFirst
			}
			if b.LiveLast.After(w.LiveLast) {
				w.LiveLast = b.LiveLast
			}
		}
	}
	if len(a.Stats)+len(b.Stats) > 0 {
		w.Stats = make(map[string]Stat, max(len(a.Stats), len(b.Stats)))
		for k, s := range a.Stats {
			w.Stats[k] = s
		}
		for k, t := range b.Stats {
			s := w.Stats[k]
			s.add(t)
			w.Stats[k] = s
		}
	}
	w.Events = mergedEvents(a, b)
	if len(a.Points) > 0 && len(b.Points) > 0 && (len(a.Runs) > 0 || len(b.Runs) > 0 || b.First.Sub(a.Last) > hostContinuity) {
		w.Runs = Coalesce(slices.Concat(a.Intervals(), b.Intervals()))
		if len(w.Runs) == 1 {
			w.Runs = nil
		}
	}
	w.Points = selectPoints(ordered(a.Points, b.Points))
	return w
}
