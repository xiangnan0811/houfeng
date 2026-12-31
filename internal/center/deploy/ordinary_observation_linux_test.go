//go:build linux

package deploy

import (
	"testing"
	"time"
)

func TestOrdinaryReceiverContinuous(t *testing.T) {
	start := time.Unix(100, 0)
	recovered := start.Add(25 * time.Second)
	if !ordinaryReceiverContinuous("first", start, "first", &start, true) ||
		ordinaryReceiverContinuous("first", start, "first", &recovered, true) ||
		ordinaryReceiverContinuous("first", start, "second", &start, true) ||
		ordinaryReceiverContinuous("first", start, "first", nil, false) {
		t.Fatal("cleanup requires uninterrupted receiver health from the start of observation")
	}
}

func TestOrdinaryObservationComparison(t *testing.T) {
	baseTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	healthySince := baseTime.Add(time.Second)
	binding := baseTime.Add(-time.Hour)
	live := baseTime.Add(-5 * time.Second)
	newLive := baseTime.Add(10 * time.Second)
	instance := func(id string) ordinaryObservationInstance {
		return ordinaryObservationInstance{ID: id, Fingerprint: "binding-" + id, BindingAt: binding, LiveAt: &live, Managed: true}
	}
	base := ordinaryObservationSnapshot{At: baseTime, ActiveWindowSeconds: 60, Instances: []ordinaryObservationInstance{instance("a"), instance("b")}}
	current := func() ordinaryObservationSnapshot {
		return ordinaryObservationSnapshot{At: baseTime.Add(61 * time.Second), ActiveWindowSeconds: 60, Instances: []ordinaryObservationInstance{instance("a"), instance("b")}}
	}
	t.Run("all previously active instances missing", func(t *testing.T) {
		if got := ordinaryObservationCompare(base, current(), ordinaryObservationRecovery{}, healthySince); got != 2 {
			t.Fatalf("newly missing = %d", got)
		}
	})
	t.Run("receipt before target health is not advancement", func(t *testing.T) {
		after := current()
		preTarget := baseTime.Add(500 * time.Millisecond)
		after.Instances[0].LiveAt = &preTarget
		if ordinaryObservationCompare(base, after, ordinaryObservationRecovery{}, healthySince) != 2 {
			t.Fatal("source receipt counted as target advancement")
		}
	})
	t.Run("within heartbeat policy window", func(t *testing.T) {
		after := current()
		after.At = baseTime.Add(30 * time.Second)
		if ordinaryObservationCompare(base, after, ordinaryObservationRecovery{}, healthySince) != 0 {
			t.Fatal("premature report")
		}
	})
	t.Run("new receipt can become stale on retry", func(t *testing.T) {
		after := current()
		after.Instances[0].LiveAt = &newLive
		if ordinaryObservationCompare(base, after, ordinaryObservationRecovery{}, healthySince) != 1 {
			t.Fatal("expected one isolated outage")
		}
		after.At = newLive.Add(time.Minute)
		if ordinaryObservationCompare(base, after, ordinaryObservationRecovery{}, healthySince) != 2 {
			t.Fatal("stale target receipt masked an outage")
		}
	})
	t.Run("previously offline ignored", func(t *testing.T) {
		before := base
		before.Instances = append([]ordinaryObservationInstance(nil), base.Instances...)
		old := baseTime.Add(-time.Hour)
		before.Instances[1].LiveAt = &old
		if ordinaryObservationCompare(before, current(), ordinaryObservationRecovery{}, healthySince) != 1 {
			t.Fatal("preexisting outage counted as new")
		}
	})
	t.Run("reconnect grace", func(t *testing.T) {
		after := current()
		recovery := ordinaryObservationRecovery{}
		recovery.Instances = map[string]struct {
			Until       time.Time `json:"until"`
			Since       time.Time `json:"since"`
			Fingerprint string    `json:"fingerprint"`
			BindingAt   time.Time `json:"binding_at"`
		}{"a": {Until: after.At.Add(time.Second), Since: baseTime.Add(time.Second), Fingerprint: "binding-a", BindingAt: binding}}
		if ordinaryObservationCompare(base, after, recovery, healthySince) != 1 {
			t.Fatal("ignored current reconnect grace")
		}
		entry := recovery.Instances["a"]
		entry.Fingerprint = "obsolete-binding"
		recovery.Instances["a"] = entry
		if ordinaryObservationCompare(base, after, recovery, healthySince) != 2 {
			t.Fatal("grace from a different binding hid regression")
		}
		entry.Fingerprint = "binding-a"
		after.At = baseTime.Add(62 * time.Second)
		entry.Until = baseTime.Add(2 * time.Second)
		recovery.Instances["a"] = entry
		if ordinaryObservationCompare(base, after, recovery, healthySince) != 2 {
			t.Fatal("expired reconnect grace and missing interval hid regression")
		}
	})
	t.Run("paused instance is excluded", func(t *testing.T) {
		after := current()
		after.Instances[0].Managed = false
		if ordinaryObservationCompare(base, after, ordinaryObservationRecovery{}, healthySince) != 1 {
			t.Fatal("unrelated binding counted as missing")
		}
	})
	t.Run("rebind is not a failure", func(t *testing.T) {
		after := current()
		after.Instances[0].Fingerprint = "new-binding"
		if ordinaryObservationCompare(base, after, ordinaryObservationRecovery{}, healthySince) != 1 {
			t.Fatal("unrelated binding counted as missing")
		}
	})
}
