package incidents

import (
	"sync"
	"time"

	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/runtimefacts"
	centersettings "houfeng/internal/center/settings"
)

const hostTrendInterval = time.Minute

// Keep only scheduling and evidence boundaries, never a prior decision or
// incident row. The HTTP lane serializes these checks per instance; periodic
// heartbeat sweeps never consume a queued trigger's evaluation slot.
type hostCheckSchedule struct {
	mu      sync.Mutex
	byID    map[string]hostCheck
	pruneAt time.Time
}

type hostCheck struct {
	checkedAt, trendAt time.Time
	epoch              time.Time
	interval           time.Duration
	thresholds         MetricThresholds
	trendTriggers      centersettings.HostTrendTriggers
	window             resourceWindowMark
}

func nextHostCheck(instance monitoringinstances.Record, now time.Time, thresholds MetricThresholds, interval time.Duration, triggers centersettings.HostTrendTriggers) hostCheck {
	c := hostCheck{checkedAt: now, thresholds: thresholds, interval: interval, trendTriggers: triggers}
	if instance.BindingEpochStartedAt != nil {
		c.epoch = *instance.BindingEpochStartedAt
	}
	return c
}

func (c hostCheck) canReuse(next hostCheck) bool {
	return !c.trendAt.IsZero() && !next.checkedAt.Before(c.checkedAt) && next.checkedAt.Sub(c.trendAt) < hostTrendInterval &&
		c.trendAt.UTC().YearDay() == next.checkedAt.UTC().YearDay() && c.epoch.Equal(next.epoch) && c.thresholds == next.thresholds && c.trendTriggers == next.trendTriggers && c.interval == next.interval
}

// Consume before evaluation. Failure, administrative closure or a stale CAS
// leaves no reusable marker. Do not hold a mutex while awaiting PostgreSQL.
func (s *hostCheckSchedule) take(id string) hostCheck {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.byID[id]
	delete(s.byID, id)
	return c
}

func (s *hostCheckSchedule) record(id string, c hostCheck) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID == nil {
		s.byID = make(map[string]hostCheck)
	}
	if !c.checkedAt.Before(s.pruneAt) {
		for k, prev := range s.byID {
			if c.checkedAt.Sub(prev.trendAt) >= hostTrendInterval {
				delete(s.byID, k)
			}
		}
		s.pruneAt = c.checkedAt.Add(hostTrendInterval)
	}
	s.byID[id] = c
}

type resourceWindowMark struct {
	oldest, anchor time.Time
	count          int64
}

// Recent samples are append-only. Once the previous read included the exact
// left edge or its predecessor, counting from that timestamp through now also
// detects a new predecessor, duplicate timestamps and late or newly due rows.
// Never rely on this invariant across the retention boundary or a sparse gap.
func unchangedWindowCandidate(samples []runtimefacts.HostSample, now time.Time) resourceWindowMark {
	if len(samples) == 0 {
		return resourceWindowMark{}
	}
	anchor, oldest := samples[0].ObservedAt, samples[len(samples)-1].ObservedAt
	if oldest.After(anchor.Add(-30*time.Minute)) || now.Sub(oldest) > time.Hour {
		return resourceWindowMark{}
	}
	return resourceWindowMark{oldest: oldest, anchor: anchor, count: int64(len(samples))}
}

func (w resourceWindowMark) matches(latest *runtimefacts.HostSample, now time.Time) bool {
	return w.count > 0 && latest != nil && latest.ObservedAt.Equal(w.anchor) && now.Sub(w.oldest) <= time.Hour
}
