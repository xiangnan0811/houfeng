package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLocalNetworkIntervalsAndRecovery(t *testing.T) {
	l := NewLocal(nil)
	samples := []map[string]networkCounters{
		{"eth0": {100, 200}, "gone": {8, 9}, "reset": {50, 60}},
		{"eth0": {125, 230}, "new": {7, 8}, "reset": {2, 3}},
		nil,
		{"eth0": {150, 250}},
		{"eth0": {155, 260}},
	}
	index := 0
	l.readNetwork = func() (map[string]networkCounters, bool, error) {
		v := samples[index]
		index++
		if v == nil {
			return nil, false, errors.New("unavailable")
		}
		return v, false, nil
	}
	now := time.Now()
	l.sample(now)
	if s := l.Snapshot().Network; s.Status != "pending" || len(s.Interfaces) != 0 {
		t.Fatalf("first: %+v", s)
	}
	l.sample(now.Add(10 * time.Second))
	s := l.Snapshot().Network
	if s.Status != "ok" || !s.Partial || s.IntervalSeconds != 10 || len(s.Interfaces) != 1 || s.Interfaces[0] != (NetworkInterfaceSnapshot{"eth0", 25, 30}) {
		t.Fatalf("interval: %+v", s)
	}
	l.sample(now.Add(20 * time.Second))
	if s = l.Snapshot().Network; s.Status != "unavailable" || len(s.Interfaces) != 0 {
		t.Fatalf("failed: %+v", s)
	}
	l.sample(now.Add(30 * time.Second))
	if s = l.Snapshot().Network; s.Status != "pending" || len(s.Interfaces) != 0 {
		t.Fatalf("recovery baseline: %+v", s)
	}
	l.sample(now.Add(40 * time.Second))
	if s = l.Snapshot().Network; s.Status != "ok" || len(s.Interfaces) != 1 || s.Interfaces[0].RXBytes != 5 {
		t.Fatalf("recovered: %+v", s)
	}
	s.Interfaces[0].RXBytes = 999
	if l.Snapshot().Network.Interfaces[0].RXBytes != 5 {
		t.Fatal("snapshot shares its interface slice")
	}
}

func TestNetworkParsingIsBounded(t *testing.T) {
	line := func(name string) string { return fmt.Sprintf("%s: 10 0 0 0 0 0 0 0 20 0 0 0 0 0 0 0\n", name) }
	text := "header\nheader\n" + line("lo") + line("eth0")
	for i := range maxInterfaces + 10 {
		text += line(fmt.Sprintf("v%d", i))
	}
	got, partial, err := parseNetworkCounters(strings.NewReader(text))
	if err != nil || !partial || len(got) != maxInterfaces || got["eth0"] != (networkCounters{10, 20}) {
		t.Fatalf("bounded parse: %d %v %v", len(got), partial, err)
	}
	if _, found := got["lo"]; found {
		t.Fatal("loopback included")
	}
	_, partial, err = parseNetworkCounters(strings.NewReader("header\nheader\n" + strings.Repeat(line("eth0"), maxNetworkBytes/len(line("eth0"))+1)))
	if err != nil || !partial {
		t.Fatalf("truncation: %v %v", partial, err)
	}
}

func TestLocalLifecycleAndConcurrentSnapshots(t *testing.T) {
	l := NewLocal(nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				_ = l.Snapshot()
			}
		}()
	}
	wg.Wait()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop")
	}
}
