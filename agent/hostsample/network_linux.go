//go:build linux

package hostsample

import (
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

var errAutomaticRouting = errors.New("automatic default route unavailable or ambiguous; set HOUFENG_AGENT_NETWORK_INTERFACE for advanced routing")

type netlinkAttribute struct {
	kind  uint16
	value []byte
}

func netlinkAttributes(data []byte) ([]netlinkAttribute, error) {
	var attrs []netlinkAttribute
	for len(data) >= 4 {
		n := int(binary.NativeEndian.Uint16(data))
		if n < 4 || n > len(data) {
			return nil, errAutomaticRouting
		}
		attrs = append(attrs, netlinkAttribute{binary.NativeEndian.Uint16(data[2:]) & 0x3fff, data[4:n]})
		aligned := (n + 3) &^ 3
		if aligned > len(data) {
			return nil, errAutomaticRouting
		}
		data = data[aligned:]
	}
	if len(data) != 0 {
		return nil, errAutomaticRouting
	}
	return attrs, nil
}

func netlinkDump(kind, family int) ([]syscall.NetlinkMessage, error) {
	raw, err := syscall.NetlinkRIB(kind, family)
	if err != nil {
		return nil, errAutomaticRouting
	}
	messages, err := syscall.ParseNetlinkMessage(raw)
	if err != nil {
		return nil, errAutomaticRouting
	}
	for _, msg := range messages {
		if msg.Header.Flags&unix.NLM_F_DUMP_INTR != 0 {
			return nil, errAutomaticRouting
		}
	}
	return messages, nil
}

func standardRoutingRules(family int) ([]uint32, error) {
	messages, err := netlinkDump(unix.RTM_GETRULE, family)
	if err != nil {
		return nil, err
	}
	return validateRoutingRules(messages, family)
}

func validateRoutingRules(messages []syscall.NetlinkMessage, family int) ([]uint32, error) {
	var local, main, defaultTable bool
	for _, msg := range messages {
		if msg.Header.Type != unix.RTM_NEWRULE {
			continue
		}
		if len(msg.Data) < 12 {
			return nil, errAutomaticRouting
		}
		if int(msg.Data[0]) != family {
			continue
		}
		attrs, err := netlinkAttributes(msg.Data[12:])
		if err != nil {
			return nil, err
		}
		priority, table := uint32(0), uint32(msg.Data[4])
		for _, attr := range attrs {
			switch attr.kind {
			case unix.FRA_PRIORITY, unix.FRA_TABLE:
				if len(attr.value) != 4 {
					return nil, errAutomaticRouting
				}
				if attr.kind == unix.FRA_PRIORITY {
					priority = binary.NativeEndian.Uint32(attr.value)
				} else {
					table = binary.NativeEndian.Uint32(attr.value)
				}
			case unix.FRA_SUPPRESS_PREFIXLEN, unix.FRA_SUPPRESS_IFGROUP:
				if len(attr.value) != 4 || binary.NativeEndian.Uint32(attr.value) != ^uint32(0) {
					return nil, errAutomaticRouting
				}
			case unix.FRA_PROTOCOL, unix.FRA_PAD:
			default:
				return nil, errAutomaticRouting
			}
		}
		if msg.Data[1] != 0 || msg.Data[2] != 0 || msg.Data[3] != 0 || msg.Data[7] != unix.FR_ACT_TO_TBL || binary.NativeEndian.Uint32(msg.Data[8:12]) != 0 {
			return nil, errAutomaticRouting
		}
		switch {
		case priority == 0 && table == unix.RT_TABLE_LOCAL:
			local = true
		case priority == 32766 && table == unix.RT_TABLE_MAIN:
			main = true
		case priority == 32767 && table == unix.RT_TABLE_DEFAULT:
			defaultTable = true
		default:
			return nil, errAutomaticRouting
		}
	}
	var tables []uint32
	if local {
		tables = append(tables, unix.RT_TABLE_LOCAL)
	}
	if main {
		tables = append(tables, unix.RT_TABLE_MAIN)
	}
	if defaultTable {
		tables = append(tables, unix.RT_TABLE_DEFAULT)
	}
	return tables, nil
}

type routeChoice struct {
	index     int
	metric    uint32
	found     bool
	ambiguous bool
}

func defaultRoute(messages []syscall.NetlinkMessage, family int, tables []uint32) (routeChoice, error) {
	for _, table := range tables {
		choice, err := defaultRouteInTable(messages, family, table)
		if err != nil || choice.found {
			return choice, err
		}
	}
	return routeChoice{}, nil
}

func defaultRouteInTable(messages []syscall.NetlinkMessage, family int, lookupTable uint32) (routeChoice, error) {
	var best routeChoice
	for _, msg := range messages {
		if msg.Header.Type != unix.RTM_NEWROUTE {
			continue
		}
		if len(msg.Data) < 12 {
			return best, errAutomaticRouting
		}
		if int(msg.Data[0]) != family || msg.Data[1] != 0 {
			continue
		}
		attrs, err := netlinkAttributes(msg.Data[12:])
		if err != nil {
			return best, err
		}
		table, metric, index := uint32(msg.Data[4]), uint32(0), uint32(0)
		multipath := false
		for _, attr := range attrs {
			switch attr.kind {
			case unix.RTA_TABLE, unix.RTA_PRIORITY, unix.RTA_OIF:
				if len(attr.value) != 4 {
					return best, errAutomaticRouting
				}
				v := binary.NativeEndian.Uint32(attr.value)
				switch attr.kind {
				case unix.RTA_TABLE:
					table = v
				case unix.RTA_PRIORITY:
					metric = v
				case unix.RTA_OIF:
					index = v
				}
			case unix.RTA_MULTIPATH, 30: // RTA_NH_ID
				multipath = true
			}
		}
		if table != lookupTable {
			continue
		}
		if msg.Data[2] != 0 || msg.Data[3] != 0 {
			return best, errAutomaticRouting
		}
		unsafe := multipath || msg.Data[7] != unix.RTN_UNICAST || index == 0
		if !best.found || metric < best.metric {
			best = routeChoice{index: int(index), metric: metric, found: true, ambiguous: unsafe}
		} else if metric == best.metric {
			best.ambiguous = true
		}
	}
	return best, nil
}

func interfaceKind(index int) (string, error) {
	messages, err := netlinkDump(unix.RTM_GETLINK, unix.AF_UNSPEC)
	if err != nil {
		return "", err
	}
	for _, msg := range messages {
		if msg.Header.Type != unix.RTM_NEWLINK || len(msg.Data) < 16 || int(int32(binary.NativeEndian.Uint32(msg.Data[4:8]))) != index {
			continue
		}
		attrs, err := netlinkAttributes(msg.Data[16:])
		if err != nil {
			return "", err
		}
		for _, attr := range attrs {
			if attr.kind != unix.IFLA_LINKINFO {
				continue
			}
			info, err := netlinkAttributes(attr.value)
			if err != nil {
				return "", err
			}
			for _, item := range info {
				if item.kind == unix.IFLA_INFO_KIND {
					return strings.TrimRight(string(item.value), "\x00"), nil
				}
			}
		}
		return "", nil
	}
	return "", errAutomaticRouting
}

func selectNetworkInterface(override string) (string, int, error) {
	if override != "" {
		iface, err := net.InterfaceByName(override)
		if err != nil || iface.Flags&net.FlagLoopback != 0 {
			return "", 0, errors.New("explicit interface unavailable")
		}
		return iface.Name, iface.Index, nil
	}
	messages, err := netlinkDump(unix.RTM_GETROUTE, unix.AF_UNSPEC)
	if err != nil {
		return "", 0, errAutomaticRouting
	}
	v4Tables, err := standardRoutingRules(unix.AF_INET)
	if err != nil {
		return "", 0, err
	}
	v6Tables, err := standardRoutingRules(unix.AF_INET6)
	if err != nil {
		return "", 0, err
	}
	v4, err := defaultRoute(messages, unix.AF_INET, v4Tables)
	if err != nil {
		return "", 0, err
	}
	v6, err := defaultRoute(messages, unix.AF_INET6, v6Tables)
	if err != nil {
		return "", 0, err
	}
	index, err := combineDefaultRoutes(v4, v6)
	if err != nil {
		return "", 0, err
	}
	iface, err := net.InterfaceByIndex(index)
	if err != nil || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
		return "", 0, errAutomaticRouting
	}
	kind, err := interfaceKind(index)
	if err != nil || kind == "veth" {
		return "", 0, errAutomaticRouting
	}
	return iface.Name, iface.Index, nil
}

func combineDefaultRoutes(v4, v6 routeChoice) (int, error) {
	if (!v4.found && !v6.found) || v4.ambiguous || v6.ambiguous || (v4.found && v6.found && v4.index != v6.index) {
		return 0, errAutomaticRouting
	}
	if v4.found {
		return v4.index, nil
	}
	return v6.index, nil
}
