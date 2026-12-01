//go:build linux

package hostsample

import (
	"encoding/binary"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func routeFixture(family byte, index, metric uint32, multipath bool) syscall.NetlinkMessage {
	data := make([]byte, 12)
	data[0], data[4], data[7] = family, unix.RT_TABLE_MAIN, unix.RTN_UNICAST
	attr := func(kind uint16, v uint32) {
		b := make([]byte, 8)
		binary.NativeEndian.PutUint16(b, 8)
		binary.NativeEndian.PutUint16(b[2:], kind)
		binary.NativeEndian.PutUint32(b[4:], v)
		data = append(data, b...)
	}
	attr(unix.RTA_OIF, index)
	attr(unix.RTA_PRIORITY, metric)
	if multipath {
		attr(unix.RTA_MULTIPATH, 1)
	}
	return syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: unix.RTM_NEWROUTE}, Data: data}
}

func ruleFixture(family byte, table byte, priority uint32) syscall.NetlinkMessage {
	data := make([]byte, 20)
	data[0], data[4], data[7] = family, table, unix.FR_ACT_TO_TBL
	binary.NativeEndian.PutUint16(data[12:], 8)
	binary.NativeEndian.PutUint16(data[14:], unix.FRA_PRIORITY)
	binary.NativeEndian.PutUint32(data[16:], priority)
	return syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: unix.RTM_NEWRULE}, Data: data}
}

func routeInTable(family byte, table byte, index, metric uint32) syscall.NetlinkMessage {
	route := routeFixture(family, index, metric, false)
	route.Data[4] = table
	return route
}

func TestEffectiveStockRoutingRules(t *testing.T) {
	local4 := ruleFixture(unix.AF_INET, unix.RT_TABLE_LOCAL, 0)
	main4 := ruleFixture(unix.AF_INET, unix.RT_TABLE_MAIN, 32766)
	default4 := ruleFixture(unix.AF_INET, unix.RT_TABLE_DEFAULT, 32767)
	main6 := ruleFixture(unix.AF_INET6, unix.RT_TABLE_MAIN, 32766)
	for _, tc := range []struct {
		name      string
		rules     []syscall.NetlinkMessage
		routes    []syscall.NetlinkMessage
		v4Index   int
		v4Found   bool
		wantError bool
		combined  int
	}{
		{
			name:    "missing main rule uses default and conflicts with ipv6",
			rules:   []syscall.NetlinkMessage{default4, main6, local4},
			routes:  []syscall.NetlinkMessage{routeInTable(unix.AF_INET, unix.RT_TABLE_MAIN, 3, 1), routeInTable(unix.AF_INET, unix.RT_TABLE_DEFAULT, 2, 100), routeInTable(unix.AF_INET6, unix.RT_TABLE_MAIN, 3, 100)},
			v4Index: 2, v4Found: true, wantError: true,
		},
		{
			name:    "missing main route falls back to default and conflicts with ipv6",
			rules:   []syscall.NetlinkMessage{default4, main6, main4, local4},
			routes:  []syscall.NetlinkMessage{routeInTable(unix.AF_INET, unix.RT_TABLE_DEFAULT, 2, 100), routeInTable(unix.AF_INET6, unix.RT_TABLE_MAIN, 3, 100)},
			v4Index: 2, v4Found: true, wantError: true,
		},
		{
			name:    "main takes priority over lower metric default",
			rules:   []syscall.NetlinkMessage{default4, main6, main4, local4},
			routes:  []syscall.NetlinkMessage{routeInTable(unix.AF_INET, unix.RT_TABLE_DEFAULT, 2, 1), routeInTable(unix.AF_INET, unix.RT_TABLE_MAIN, 3, 100), routeInTable(unix.AF_INET6, unix.RT_TABLE_MAIN, 3, 100)},
			v4Index: 3, v4Found: true, combined: 3,
		},
		{
			name:     "absent default rule ignores default table",
			rules:    []syscall.NetlinkMessage{main4, main6},
			routes:   []syscall.NetlinkMessage{routeInTable(unix.AF_INET, unix.RT_TABLE_DEFAULT, 2, 1), routeInTable(unix.AF_INET6, unix.RT_TABLE_MAIN, 3, 100)},
			combined: 3,
		},
		{
			name:    "local rule precedes main",
			rules:   []syscall.NetlinkMessage{main4, local4, main6},
			routes:  []syscall.NetlinkMessage{routeInTable(unix.AF_INET, unix.RT_TABLE_LOCAL, 2, 100), routeInTable(unix.AF_INET, unix.RT_TABLE_MAIN, 3, 1), routeInTable(unix.AF_INET6, unix.RT_TABLE_MAIN, 3, 100)},
			v4Index: 2, v4Found: true, wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v4Tables, err := validateRoutingRules(tc.rules, unix.AF_INET)
			if err != nil {
				t.Fatal(err)
			}
			v6Tables, err := validateRoutingRules(tc.rules, unix.AF_INET6)
			if err != nil {
				t.Fatal(err)
			}
			v4, err := defaultRoute(tc.routes, unix.AF_INET, v4Tables)
			if err != nil || v4.found != tc.v4Found || v4.index != tc.v4Index {
				t.Fatalf("IPv4 choice=%+v error=%v", v4, err)
			}
			v6, err := defaultRoute(tc.routes, unix.AF_INET6, v6Tables)
			if err != nil {
				t.Fatal(err)
			}
			index, err := combineDefaultRoutes(v4, v6)
			if (err != nil) != tc.wantError || index != tc.combined {
				t.Fatalf("combined index=%d error=%v", index, err)
			}
		})
	}
}

func TestConditionalDefaultsRequireOverride(t *testing.T) {
	for _, tc := range []struct {
		name   string
		family byte
		field  int
	}{
		{"ipv6 source prefix", unix.AF_INET6, 2},
		{"ipv4 source prefix", unix.AF_INET, 2},
		{"ipv4 TOS", unix.AF_INET, 3},
		{"ipv6 TOS", unix.AF_INET6, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unconditional := routeInTable(tc.family, unix.RT_TABLE_MAIN, 2, 100)
			conditional := routeInTable(tc.family, unix.RT_TABLE_MAIN, 3, 200)
			if tc.field == 2 {
				addressBytes := 4
				conditional.Data[2] = 24
				if tc.family == unix.AF_INET6 {
					addressBytes = 16
					conditional.Data[2] = 64
				}
				source := make([]byte, 4+addressBytes)
				binary.NativeEndian.PutUint16(source, uint16(len(source)))
				binary.NativeEndian.PutUint16(source[2:], unix.RTA_SRC)
				source[4] = 0x20
				conditional.Data = append(conditional.Data, source...)
			} else {
				conditional.Data[3] = 0x10
			}
			for _, routes := range [][]syscall.NetlinkMessage{{unconditional, conditional}, {conditional, unconditional}} {
				if _, err := defaultRoute(routes, int(tc.family), []uint32{unix.RT_TABLE_MAIN}); err == nil {
					t.Fatal("conditional default with less preferred metric accepted")
				}
			}
		})
	}
}

func TestDefaultRouteSelection(t *testing.T) {
	for _, tc := range []struct {
		name             string
		routes           []syscall.NetlinkMessage
		family           int
		index            int
		found, ambiguous bool
	}{
		{"ipv4 best metric", []syscall.NetlinkMessage{routeFixture(unix.AF_INET, 2, 100, false), routeFixture(unix.AF_INET, 3, 200, false)}, unix.AF_INET, 2, true, false},
		{"ipv6 only", []syscall.NetlinkMessage{routeFixture(unix.AF_INET6, 4, 100, false)}, unix.AF_INET6, 4, true, false},
		{"missing", []syscall.NetlinkMessage{routeFixture(unix.AF_INET6, 4, 100, false)}, unix.AF_INET, 0, false, false},
		{"equal best", []syscall.NetlinkMessage{routeFixture(unix.AF_INET, 2, 100, false), routeFixture(unix.AF_INET, 3, 100, false)}, unix.AF_INET, 2, true, true},
		{"multipath", []syscall.NetlinkMessage{routeFixture(unix.AF_INET, 2, 100, true)}, unix.AF_INET, 2, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := defaultRoute(tc.routes, tc.family, []uint32{unix.RT_TABLE_MAIN})
			if err != nil || got.index != tc.index || got.found != tc.found || got.ambiguous != tc.ambiguous {
				t.Fatalf("choice=%+v error=%v", got, err)
			}
		})
	}
}

func TestExplicitLoopbackAndAbsentInterfaceUnavailable(t *testing.T) {
	for _, name := range []string{"lo", "houfeng-nonexistent"} {
		if _, _, err := selectNetworkInterface(name); err == nil {
			t.Fatalf("selected %s", name)
		}
	}
}

func TestCombineDefaultRouteFamilies(t *testing.T) {
	for _, tc := range []struct {
		v4, v6      routeChoice
		index       int
		unavailable bool
	}{
		{routeChoice{found: true, index: 2}, routeChoice{found: true, index: 2}, 2, false},
		{routeChoice{}, routeChoice{found: true, index: 3}, 3, false},
		{routeChoice{found: true, index: 2}, routeChoice{found: true, index: 3}, 0, true},
		{routeChoice{}, routeChoice{}, 0, true},
	} {
		index, err := combineDefaultRoutes(tc.v4, tc.v6)
		if index != tc.index || (err != nil) != tc.unavailable {
			t.Fatalf("v4=%+v v6=%+v got %d, %v", tc.v4, tc.v6, index, err)
		}
	}
}

func TestPolicyRoutingRequiresOverride(t *testing.T) {
	data := make([]byte, 20)
	data[0], data[4], data[7] = unix.AF_INET, unix.RT_TABLE_MAIN, unix.FR_ACT_TO_TBL
	binary.NativeEndian.PutUint16(data[12:], 8)
	binary.NativeEndian.PutUint16(data[14:], unix.FRA_PRIORITY)
	binary.NativeEndian.PutUint32(data[16:], 32766)
	rule := syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: unix.RTM_NEWRULE}, Data: data}
	if _, err := validateRoutingRules([]syscall.NetlinkMessage{rule}, unix.AF_INET); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []uint16{unix.FRA_SUPPRESS_PREFIXLEN, unix.FRA_SUPPRESS_IFGROUP} {
		suppressor := make([]byte, 8)
		binary.NativeEndian.PutUint16(suppressor, 8)
		binary.NativeEndian.PutUint16(suppressor[2:], kind)
		binary.NativeEndian.PutUint32(suppressor[4:], ^uint32(0))
		withSuppressor := rule
		withSuppressor.Data = append(append([]byte(nil), data...), suppressor...)
		if _, err := validateRoutingRules([]syscall.NetlinkMessage{withSuppressor}, unix.AF_INET); err != nil {
			t.Fatalf("unset suppressor %d rejected: %v", kind, err)
		}
		binary.NativeEndian.PutUint32(withSuppressor.Data[24:], 0)
		if _, err := validateRoutingRules([]syscall.NetlinkMessage{withSuppressor}, unix.AF_INET); err == nil {
			t.Fatalf("active suppressor %d accepted", kind)
		}
	}
	binary.NativeEndian.PutUint32(data[16:], 1000)
	if _, err := validateRoutingRules([]syscall.NetlinkMessage{rule}, unix.AF_INET); err == nil {
		t.Fatal("policy routing accepted")
	}
	if tables, err := validateRoutingRules(nil, unix.AF_INET); err != nil || len(tables) != 0 {
		t.Fatalf("absent rules: tables=%v error=%v", tables, err)
	}
}
