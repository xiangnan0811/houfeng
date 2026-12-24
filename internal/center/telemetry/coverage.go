package telemetry

import (
	"slices"
	"time"
)

// A gap longer than one full five-minute source window must remain visible
// even if the data on each side is eventually folded into one daily point set.
// This says nothing about whether the agent itself was offline.
const hostContinuity = 5*time.Minute + 10*time.Millisecond

type Interval struct{ Start, End time.Time }

func (w Window) Intervals() []Interval {
	if len(w.Runs) > 0 {
		return w.Runs
	}
	if w.N == 0 || w.First.IsZero() {
		return nil
	}
	return []Interval{{w.First, w.Last}}
}

// Coalesce returns the union in place. A late batch can split or close a
// previous hole; the span of a compressed bucket alone is not coverage.
func Coalesce(runs []Interval) []Interval {
	if !slices.IsSortedFunc(runs, compareStart) {
		slices.SortFunc(runs, compareStart)
	}
	result := runs[:0]
	for _, r := range runs {
		n := len(result)
		if n == 0 || r.Start.Sub(result[n-1].End) > hostContinuity {
			result = append(result, r)
			continue
		}
		if r.End.After(result[n-1].End) {
			result[n-1].End = r.End
		}
	}
	return result
}

func compareStart(a, b Interval) int { return a.Start.Compare(b.Start) }

// MarkTransition records the later actual observation, never a synthetic row.
func MarkTransition(prev Sample, next *Sample) {
	if prev.At.Before(next.At) && boundary(prev, *next) {
		next.Event = true
	}
}

func mergedEvents(a, b Window) []Sample {
	if len(a.Points) == 0 || len(b.Points) == 0 {
		return ordered(a.Events, b.Events)
	}
	var extra []Sample
	if a.Last.Before(b.First) {
		prev, next := a.Points[len(a.Points)-1], b.Points[0]
		if boundary(prev, next) {
			extra = append(extra, next)
		}
	} else {
		// Compare only neighbours from different batches. Differing
		// endpoints within a batch may enclose a known transition already.
		i, j := 0, 0
		var prev Sample
		var fromA bool
		for i < len(a.Points) || j < len(b.Points) {
			left := j == len(b.Points) || (i < len(a.Points) && a.Points[i].At.Before(b.Points[j].At))
			var next Sample
			if left {
				next = a.Points[i]
				i++
			} else {
				next = b.Points[j]
				j++
			}
			if !prev.At.IsZero() && left != fromA && prev.At.Before(next.At) && boundary(prev, next) {
				extra = append(extra, next)
			}
			prev, fromA = next, left
		}
	}
	events := ordered(a.Events, b.Events)
	if len(extra) == 0 {
		return events
	}
	return slices.CompactFunc(ordered(events, extra), func(x, y Sample) bool { return x.At.Equal(y.At) && x.ReceivedAt.Equal(y.ReceivedAt) })
}
