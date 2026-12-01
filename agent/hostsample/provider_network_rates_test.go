package hostsample

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"
)

func TestNetworkSamplingUsesSelectedInterfaceAndCounterClock(t *testing.T) {
	files := map[string]string{
		"/proc/loadavg": "1 2 3 1/1 1\n", "/proc/meminfo": "MemTotal: 1000 kB\nMemAvailable: 500 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n",
		"/proc/uptime": "10 0\n", "/proc/stat": "cpu 100 0 50 800 20 0 0 10\n", "/proc/diskstats": "8 0 sda 0 0 100 0 0 0 200 0 0 100 0\n",
	}
	read := func(path string) ([]byte, error) {
		if v, ok := files[path]; ok {
			return []byte(v), nil
		}
		return nil, errors.New("absent")
	}
	p := NewWithDeps(read, func(string) (FilesystemStats, error) {
		return FilesystemStats{Blocks: 1000, Bfree: 500, Bsize: 4096, Files: 100, Ffree: 50}, nil
	})
	p.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	index := 2
	p.selectInterface = func(string) (string, int, error) { return "eth0", index, nil }
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p.checkInterface = func(string, int) bool { return true }
	p.now = func() time.Time { return now }
	observed := now
	collect := func(in, out uint64, extra string, advance time.Duration) (int64, int64, bool) {
		t.Helper()
		now = now.Add(advance)
		files["/proc/net/dev"] = fmt.Sprintf("eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0\n%s", in, out, extra)
		s, err := p.Collect(observed)
		if err != nil {
			t.Fatal(err)
		}
		return s.NetInBytesPerSec, s.NetOutBytesPerSec, *s.NetworkRatesValid
	}
	if _, _, valid := collect(1000, 500, "veth0: 0 0 0 0 0 0 0 0 0\n", 0); valid {
		t.Fatal("first sample valid")
	}
	in, out, valid := collect(751000, 150500, "veth0: 300000000 0 0 0 0 0 0 0 300000000\n", 15*time.Second)
	if !valid || in != 50000 || out != 10000 {
		t.Fatalf("uplink rates %d/%d valid=%v", in, out, valid)
	}
	in, out, valid = collect(751000, 150500, "new-device: broken counters\n", 15*time.Second)
	if !valid || in != 0 || out != 0 {
		t.Fatalf("stable zero %d/%d valid=%v", in, out, valid)
	}
	if _, _, valid = collect(1, 1, "", time.Second); valid {
		t.Fatal("counter reset valid")
	}
	if _, _, valid = collect(11, 11, "", time.Second); !valid {
		t.Fatal("reset baseline did not recover")
	}
	index++
	if _, _, valid = collect(21, 21, "", time.Second); valid {
		t.Fatal("replaced interface valid")
	}
	delete(files, "/proc/net/dev")
	now = now.Add(time.Second)
	s, err := p.Collect(observed)
	if err != nil || *s.NetworkRatesValid || s.Load1 != 1 {
		t.Fatalf("network read failure lost host sample: %+v %v", s, err)
	}
	if _, _, valid = collect(31, 31, "", time.Second); valid {
		t.Fatal("missing counter gap bridged")
	}
	if _, _, valid = collect(41, 41, "", 0); valid {
		t.Fatal("zero interval valid")
	}
	if _, _, valid = collect(math.MaxUint64, math.MaxUint64, "", time.Nanosecond); valid {
		t.Fatal("overflow valid")
	}
	p.networkInterface = "eth0"
	p.selectInterface = func(name string) (string, int, error) {
		if name != "eth0" {
			t.Fatalf("override=%q", name)
		}
		return "", 0, errors.New("explicit interface unavailable")
	}
	if _, _, valid = collect(51, 51, "", time.Second); valid {
		t.Fatal("disappeared explicit interface valid")
	}
	p.selectInterface = func(string) (string, int, error) { return "eth0", index, nil }
	if _, _, valid = collect(61, 61, "", time.Second); valid {
		t.Fatal("disappeared interface gap bridged")
	}
}

func TestNetworkSelectionDiagnosticsOnlyOnTransitions(t *testing.T) {
	var logs bytes.Buffer
	p := &Provider{logger: slog.New(slog.NewTextHandler(&logs, nil)), networkInterface: "eth0"}
	p.logNetworkState("eth0", "selected")
	p.logNetworkState("eth0", "selected")
	p.logNetworkState("eth0", "counter reset")
	p.logNetworkState("eth0", "counter reset")
	if strings.Count(logs.String(), "host network accounting") != 2 || !strings.Contains(logs.String(), "source=explicit") {
		t.Fatalf("logs: %s", logs.String())
	}
}
