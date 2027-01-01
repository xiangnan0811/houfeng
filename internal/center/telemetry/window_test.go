package telemetry

import (
	"math"
	"testing"
	"time"
)

func series(n int) []Sample {
	rows := make([]Sample, n)
	for i := range rows {
		at := time.Unix(int64(i)*3, 0).UTC()
		rows[i] = Sample{At: at, ReceivedAt: at, Values: map[string]float64{"cpu_usage_pct": 3 + float64(i%3)*0.1, "disk_used_pct": 20, "net_in_bytes_per_sec": float64(i%8) * 1024, "disk_write_bytes_per_sec": 0, "uptime_seconds": float64(i) * 3}}
	}
	return rows
}

func TestQuietAndCorrelatedBursts(t *testing.T) {
	rows := series(100)
	if got := Compress(rows); len(got.Points) != 2 {
		t.Fatalf("quiet points: %d", len(got.Points))
	}
	rows[22].Values["net_in_bytes_per_sec"] = 112 << 20
	rows[22].Values["cpu_usage_pct"] = 4.5
	rows[23].Values["disk_write_bytes_per_sec"] = 99 << 20
	rows[24].Values["cpu_usage_pct"] = 95
	rows[78].Values["cpu_usage_pct"] = 96
	w := Compress(rows)
	if len(w.Points) > 8 {
		t.Fatal(len(w.Points))
	}
	for _, i := range []int{22, 23, 24, 78} {
		found := false
		for _, p := range w.Points {
			if p.At.Equal(rows[i].At) {
				found = true
				for k, v := range rows[i].Values {
					if p.Values[k] != v {
						t.Fatalf("mismatched %s at %d", k, i)
					}
				}
			}
		}
		if !found {
			t.Errorf("lost burst at %d", i)
		}
	}
}

func TestHostIOBurstsPreserveSampleIdentityAndEvents(t *testing.T) {
	for _, key := range []string{"disk_await_ms", "disk_queue_depth", "io_psi_some_pct", "io_psi_full_pct"} {
		t.Run(key, func(t *testing.T) {
			rows := series(100)
			for i := range rows {
				rows[i].Values[key] = 0
			}
			delete(rows[10].Values, key)
			rows[46].Event = true
			rows[47].Values[key] = 45
			rows[47].Backfilled = true
			w := Merge(Compress(rows[:60]), Compress(rows[60:]))
			stat := w.Stats[key]
			if stat.N != 99 || stat.Backfilled != 1 || stat.Sum != 45 || stat.Min != 0 || !stat.MaxAt.Equal(rows[47].At) {
				t.Fatalf("invalid burst statistics: %#v", stat)
			}
			if len(w.Points) > 8 || len(w.Events) != 1 || !w.Events[0].At.Equal(rows[46].At) {
				t.Fatalf("representatives=%d protected events=%d", len(w.Points), len(w.Events))
			}
			for _, p := range w.Points {
				if p.At.Equal(rows[47].At) && p.Values[key] == 45 && p.Values["uptime_seconds"] == 141 && p.Backfilled {
					return
				}
			}
			t.Fatal("lost the real I/O spike snapshot")
		})
	}
}

func TestDiskStepsAndEvents(t *testing.T) {
	rows := series(100)
	for i := range rows {
		rows[i].Values["cpu_usage_pct"] = float64(80 + i%20)
		rows[i].Event = i%7 == 0
		if i >= 20 {
			rows[i].Values["disk_used_pct"] = 26
		}
		if i >= 80 {
			rows[i].Values["disk_used_pct"] = 14
		}
	}
	rows[33].Values["uptime_seconds"] = 0
	w := Compress(rows)
	if len(w.Events) != 16 || len(w.Points) > 8 {
		t.Fatalf("events %d, points %d", len(w.Events), len(w.Points))
	}
	for _, i := range []int{19, 20, 79, 80} {
		found := false
		for _, p := range w.Points {
			found = found || p.At.Equal(rows[i].At)
		}
		if !found {
			t.Fatalf("missing step %d", i)
		}
	}
}

func TestMergeWeightsAndLateArrival(t *testing.T) {
	rows := series(100)
	for i, s := range rows {
		s.Values["cpu_usage_pct"] = 3
		if i >= 90 {
			s.Values["cpu_usage_pct"] = 90
			rows[i].Backfilled = true
			rows[i].Maintenance = true
		}
	}
	rows[1].NetworkScope = "legacy"
	rows[92].NetworkScope = "uplink"
	delete(rows[93].Values, "cpu_usage_pct")
	a, b := Compress(rows[:90]), Compress(rows[90:])
	w := Merge(b, a)
	s := w.Stats["cpu_usage_pct"]
	if s.N != 99 || s.Sum != 1080 || s.Max != 90 || s.Backfilled != 9 || s.Maintenance != 9 || !s.MaxAt.Equal(rows[90].At) || w.Backfilled != 10 || w.NetworkScope != "mixed" || a.Stats["cpu_usage_pct"].N != 90 {
		t.Fatal(w)
	}
	if w.N != 100 || !w.ReceivedAt.Equal(rows[99].At) {
		t.Fatal("lost receipt watermark")
	}
}

func TestGapAcrossWindowsAndOverlappingBackfill(t *testing.T) {
	r := series(20)
	r[4].Backfilled = true
	w := Merge(Heartbeats(r[:4]), Heartbeats(r[9:]))
	w = Merge(w, Heartbeats(r[4:5]))
	if w.Gaps != 1 || w.MaxGapMS != 18000 || w.Partial || w.Backfilled != 1 {
		t.Fatal(w)
	}
	if !Merge(w, Heartbeats(r[6:8])).Partial {
		t.Fatal("late live rows cannot prove gap coverage")
	}
}

func TestRateCoverageNeverBridgesGapsOrReplay(t *testing.T) {
	rows := series(8)
	for _, s := range rows {
		s.Values["net_in_bytes_per_sec"] = 1024
	}
	rows[2].Backfilled = true
	rows[7].At = rows[6].At.Add(time.Hour)
	w := Merge(Compress(rows[:4]), Compress(rows[4:]))
	s := w.Stats["net_in_bytes_per_sec"]
	if s.CoveredSeconds != 9 || s.EstimatedBytes != 9216 {
		t.Fatalf("coverage = %+v", s)
	}
}

func TestCoverageSurvivesPromotionAndLateTransitions(t *testing.T) {
	at := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	point := func(minutes int, up float64) Sample {
		return Sample{At: at.Add(time.Duration(minutes) * time.Minute), Values: map[string]float64{"uptime_seconds": up}}
	}
	a := Compress([]Sample{point(0, 800), point(5, 1100), point(15, 1700)})
	b := Compress([]Sample{point(18*60, 2000)})
	day := Merge(a, b)
	if len(day.Intervals()) != 3 {
		t.Fatalf("lost missing 5m window or intra-day outage: %+v", day.Intervals())
	}
	late := Merge(day, Compress([]Sample{point(10, 5)}))
	if len(late.Intervals()) != 2 || len(late.Events) != 1 || !late.Events[0].At.Equal(at.Add(10*time.Minute)) {
		t.Fatalf("late reboot or coverage lost: %+v", late)
	}
}

func TestTimeOrderedNoisyHistory(t *testing.T) {
	rows := series(720)
	var w Window
	for i, s := range rows {
		s.Values["cpu_usage_pct"] = math.Abs(math.Sin(float64(i))) * 100
		if i%60 == 59 {
			w = Merge(w, Compress(rows[i-59:i+1]))
		}
	}
	if len(w.Points) > 8 || w.Stats["cpu_usage_pct"].N != 720 {
		t.Fatal(w)
	}
	for i := 1; i < len(w.Points); i++ {
		if !w.Points[i].At.After(w.Points[i-1].At) {
			t.Fatal("out of order")
		}
	}
}
