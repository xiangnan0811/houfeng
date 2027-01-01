package hostsample

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestCollectWithIODiagnostics(t *testing.T) {
	files := map[string]string{
		"/proc/loadavg":     "1 2 3 1/1 1\n",
		"/proc/meminfo":     "MemTotal: 1000 kB\nMemAvailable: 500 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n",
		"/proc/uptime":      "100 0\n",
		"/proc/stat":        "cpu 100 0 50 800 20 0 0 10\n",
		"/proc/diskstats":   "8 0 sda 10 0 100 20 30 0 200 40 2 100 500\n259 0 nvme0n1 1 0 0 2 3 0 0 4 0 0 100\n",
		"/proc/pressure/io": "some avg10=0.00 avg60=5.00 avg300=4.00 total=1200\nfull avg10=0.00 avg60=2.00 avg300=3.00 total=800\n",
	}
	reads := 0
	read := func(path string) ([]byte, error) {
		if path == "/proc/diskstats" {
			reads++
		}
		if value, ok := files[path]; ok {
			return []byte(value), nil
		}
		return nil, errors.New("unavailable")
	}
	now := time.Unix(100, 0)
	p := NewWithDeps(read, func(string) (FilesystemStats, error) { return FilesystemStats{Blocks: 100, Bfree: 40}, nil })
	p.now = func() time.Time { return now }
	p.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	p.selectInterface = func(string) (string, int, error) { return "", 0, errors.New("absent") }
	observed := now
	collect := func() IODiagnostics {
		t.Helper()
		observed = observed.Add(30 * time.Second)
		reads = 0
		sample, err := p.Collect(observed)
		d := p.LastIODiagnostics()
		if err != nil || reads != 1 || sample.Load1 != 1 || sample.UptimeSeconds != 100 || !sample.ObservedAt.Equal(observed) {
			t.Fatalf("primary sample=%+v disk reads=%d err=%v", sample, reads, err)
		}
		return d
	}
	first := collect()
	var fields map[string]float64
	encoded := mustIOJSON(t, first)
	if err := json.Unmarshal([]byte(encoded), &fields); err != nil || !reflect.DeepEqual(fields, map[string]float64{"io_psi_some_pct": 0, "io_psi_full_pct": 0}) {
		t.Fatalf("first diagnostics = %s, err=%v", encoded, err)
	}
	now = now.Add(1500 * time.Millisecond)
	files["/proc/diskstats"] = "259 0 nvme0n1 2 0 0 32 3 0 0 4 0 0 1100\n8 0 sda 12 0 101 30 31 0 201 60 9 101 2500\n8 1 sda1 1 0 0 100 1 0 0 100 0 0 100\n259 1 nvme0n1p1 1 0 0 1 1 0 0 1 1 1 1\n"
	files["/proc/pressure/io"] = "full avg10=1.25 total=42\nsome avg60=10 avg10=7.5 total=100\n"
	want := IODiagnostics{new(15.0), new(2.0), new(7.5), new(1.25)}
	if got := collect(); !reflect.DeepEqual(got, want) {
		t.Fatalf("two disks = %s", mustIOJSON(t, got))
	}
	delete(files, "/proc/pressure/io")
	now = now.Add(time.Second)
	if got := collect(); !reflect.DeepEqual(got, IODiagnostics{DiskQueueDepth: new(0.0)}) {
		t.Fatalf("idle = %s", mustIOJSON(t, got))
	}
	delete(files, "/proc/diskstats")
	if _, err := p.Collect(observed); err == nil || p.LastIODiagnostics() != (IODiagnostics{}) {
		t.Fatal("missing diskstats should return an error and clear diagnostics")
	}
	files["/proc/diskstats"] = "259 0 nvme0n1 4 0 0 32 3 0 0 4 0 0 1100\n8 0 sda 12 0 101 30 31 0 201 60 9 101 2500\n"
	now = now.Add(time.Second)
	if got := collect(); got != (IODiagnostics{}) {
		t.Fatalf("bridged diskstats outage: %s", mustIOJSON(t, got))
	}
}

func mustIOJSON(t *testing.T, d IODiagnostics) string {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDiskDiagnosticIntervals(t *testing.T) {
	const base = "8 0 sda 1 0 0 1 1 0 0 1 0 0 1\n"
	const second = "8 16 sdb 1 0 0 1 1 0 0 1 0 0 1\n"
	const next = "8 0 sda 2 0 0 4 1 0 0 1 0 0 1001\n"
	for _, tc := range []struct {
		name, before, after string
		elapsed             time.Duration
		await, depth        *float64
	}{
		{"zero cost", base, "8 0 sda 2 0 0 1 1 0 0 1 0 0 1", time.Second, new(0.0), new(0.0)},
		{"in flight", base, "8 0 sda 1 0 0 1 1 0 0 1 1 0 501", time.Second, nil, new(0.5)},
		{"new disk", base, next + second, time.Second, nil, nil},
		{"removed disk", base + second, next, time.Second, nil, nil},
		{"replaced disk", base, "8 16 sda 2 0 0 4 1 0 0 1 0 0 1001", time.Second, nil, nil},
		{"one reset masked by growth", base + second, next + "8 16 sdb 0 0 0 0 0 0 0 0 0 0 0", time.Second, nil, nil},
		{"bad read time", base, "8 0 sda 2 0 0 ? 1 0 0 1 0 0 1001", time.Second, nil, new(1.0)},
		{"bad weighted time", base, "8 0 sda 2 0 0 4 1 0 0 1 0 0 ?", time.Second, new(3.0), nil},
		{"invalid baseline", "8 0 sda 1 0 0 ? 1 0 0 1 0 0 1", next, time.Second, nil, new(1.0)},
		{"zero interval", base, next, 0, nil, nil},
		{"clock reversal", base, next, -time.Second, nil, nil},
		{"overflow", base, fmt.Sprintf("8 0 sda %d 0 0 4 4 0 0 1 0 0 1001", uint64(math.MaxUint64)), time.Second, nil, new(1.0)},
		{"no eligible disks", "", "", time.Second, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshotAt := func(raw string, offset time.Duration) *diskIOSnapshot {
				s := &diskIOSnapshot{at: time.Unix(100, 0).Add(offset), devices: make(map[diskIdentity]diskIOCounters)}
				if _, _, _, err := parseDiskStats([]byte(raw), s); err != nil {
					t.Fatal(err)
				}
				return s
			}
			var d IODiagnostics
			d.diskRates(snapshotAt(tc.before, 0), snapshotAt(tc.after, tc.elapsed))
			want := IODiagnostics{DiskAwaitMS: tc.await, DiskQueueDepth: tc.depth}
			if !reflect.DeepEqual(d, want) {
				t.Fatalf("got %s want %s", mustIOJSON(t, d), mustIOJSON(t, want))
			}
		})
	}
}

func TestIODiagnosticsPartialPressure(t *testing.T) {
	for _, bad := range []string{"-1", "101", "NaN", "+Inf", "broken", ""} {
		var d IODiagnostics
		d.readPressure([]byte("some avg10=" + bad + " avg60=4\nfull avg10=0.00"))
		if d.IOPSISomePct != nil || d.IOPSIFullPct == nil || *d.IOPSIFullPct != 0 {
			t.Errorf("bad some %q: %s", bad, mustIOJSON(t, d))
		}
	}
	var d IODiagnostics
	d.readPressure([]byte("some avg10=100.00 total=4\n"))
	if d.IOPSISomePct == nil || *d.IOPSISomePct != 100 || d.IOPSIFullPct != nil {
		t.Errorf("missing full: %s", mustIOJSON(t, d))
	}
}
