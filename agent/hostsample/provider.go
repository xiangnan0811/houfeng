package hostsample

import (
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"houfeng/internal/contracts/agentapi"
)

type FilesystemStats struct {
	Blocks uint64
	Bfree  uint64
	Bsize  uint64
	Files  uint64
	Ffree  uint64
}

type cpuCounters struct {
	values [8]uint64
	fields int
}

type snapshot struct {
	observedAt time.Time
	cpu        cpuCounters
	cpuPresent bool
	network    *networkSnapshot
	diskRead   uint64
	diskWrite  uint64
	diskBusyMS uint64
	diskIO     *diskIOSnapshot
}

type networkInterfaceCounters struct {
	name   string
	index  int
	netIn  uint64
	netOut uint64
}

type networkSnapshot struct {
	counters networkInterfaceCounters
	at       time.Time
}

type Provider struct {
	readFile         func(string) ([]byte, error)
	statFS           func(string) (FilesystemStats, error)
	commandOutput    func(string, ...string) ([]byte, error)
	goos             string
	networkInterface string
	logger           *slog.Logger
	now              func() time.Time
	selectInterface  func(string) (string, int, error)
	checkInterface   func(string, int) bool
	networkState     string
	previous         *snapshot
	lastIO           IODiagnostics
}

func New() *Provider {
	return newWithPlatformDeps(runtime.GOOS, os.ReadFile, defaultStatFS, defaultCommandOutput)
}

// NewWithNetworkInterface configures a single accounting interface; empty selects automatically.
func NewWithNetworkInterface(name string, logger *slog.Logger) *Provider {
	p := New()
	p.networkInterface = name
	if logger != nil {
		p.logger = logger
	}
	return p
}

// NewWithDeps builds a procfs collector with injected dependencies for tests.
func NewWithDeps(readFile func(string) ([]byte, error), statFS func(string) (FilesystemStats, error)) *Provider {
	return newWithPlatformDeps("linux", readFile, statFS, defaultCommandOutput)
}

func newWithPlatformDeps(goos string, readFile func(string) ([]byte, error), statFS func(string) (FilesystemStats, error), commandOutput func(string, ...string) ([]byte, error)) *Provider {
	if readFile == nil {
		readFile = os.ReadFile
	}
	if statFS == nil {
		statFS = defaultStatFS
	}
	if commandOutput == nil {
		commandOutput = defaultCommandOutput
	}
	if goos == "" {
		goos = runtime.GOOS
	}
	return &Provider{
		readFile:        readFile,
		statFS:          statFS,
		commandOutput:   commandOutput,
		goos:            goos,
		logger:          slog.Default(),
		now:             time.Now,
		selectInterface: selectNetworkInterface,
		checkInterface: func(name string, index int) bool {
			iface, err := net.InterfaceByName(name)
			return err == nil && iface.Index == index && iface.Flags&net.FlagLoopback == 0
		},
	}
}

func (p *Provider) Collect(observedAt time.Time) (agentapi.HostSamplePayload, error) {
	p.lastIO = IODiagnostics{}
	if p.goos == "darwin" {
		return p.collectDarwin(observedAt)
	}
	sample, err := p.collectProcFS(observedAt)
	if err != nil && p.previous != nil {
		p.previous.diskIO = nil
	}
	return sample, err
}

// LastIODiagnostics returns the optional readings from the most recent Collect
// call without sampling again. Failed collections leave all fields unavailable.
func (p *Provider) LastIODiagnostics() IODiagnostics {
	return p.lastIO
}

func (p *Provider) collectProcFS(observedAt time.Time) (agentapi.HostSamplePayload, error) {
	loadavgRaw, err := p.readFile("/proc/loadavg")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("read /proc/loadavg: %w", err)
	}
	load1, load5, load15, err := parseLoadAvg(loadavgRaw)
	if err != nil {
		return agentapi.HostSamplePayload{}, err
	}

	meminfoRaw, err := p.readFile("/proc/meminfo")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("read /proc/meminfo: %w", err)
	}
	memUsedPct, memAvailableBytes, memTotalBytes, swapUsedPct, err := parseMemInfo(meminfoRaw)
	if err != nil {
		return agentapi.HostSamplePayload{}, err
	}

	uptimeRaw, err := p.readFile("/proc/uptime")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("read /proc/uptime: %w", err)
	}
	uptimeSeconds, err := parseUptime(uptimeRaw)
	if err != nil {
		return agentapi.HostSamplePayload{}, err
	}

	statRaw, statErr := p.readFile("/proc/stat")
	var cpu cpuCounters
	cpuPresent := false
	if statErr == nil {
		if parsed, parseErr := parseCPUStat(statRaw); parseErr == nil {
			cpu = parsed
			cpuPresent = true
		}
	}

	network := p.readNetworkSnapshot()
	if network == nil && p.previous != nil {
		p.previous.network = nil
	}

	diskRaw, err := p.readFile("/proc/diskstats")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("read /proc/diskstats: %w", err)
	}
	var diskIO *diskIOSnapshot
	if p.goos == "linux" {
		diskIO = &diskIOSnapshot{at: p.now(), devices: make(map[diskIdentity]diskIOCounters)}
	}
	diskRead, diskWrite, diskBusyMS, err := parseDiskStats(diskRaw, diskIO)
	if err != nil {
		return agentapi.HostSamplePayload{}, err
	}

	fsStats, err := p.statFS("/")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("statfs /: %w", err)
	}
	diskUsedPct, inodeUsedPct := deriveUsagePercents(fsStats)

	sample := agentapi.HostSamplePayload{
		ObservedAt:        observedAt,
		Load1:             load1,
		Load5:             load5,
		Load15:            load15,
		MemUsedPct:        memUsedPct,
		MemAvailableBytes: memAvailableBytes,
		MemTotalBytes:     memTotalBytes,
		SwapUsedPct:       swapUsedPct,
		DiskUsedPct:       diskUsedPct,
		DiskTotalBytes:    diskTotalBytes(fsStats),
		InodeUsedPct:      inodeUsedPct,
		UptimeSeconds:     uptimeSeconds,
	}
	networkRatesValid := false
	cpuRatesValid := false

	current := &snapshot{
		observedAt: observedAt,
		cpu:        cpu,
		cpuPresent: cpuPresent,
		network:    network,
		diskRead:   diskRead,
		diskWrite:  diskWrite,
		diskBusyMS: diskBusyMS,
		diskIO:     diskIO,
	}
	if diskIO != nil {
		if p.previous != nil {
			p.lastIO.diskRates(p.previous.diskIO, diskIO)
		}
		if raw, err := p.readFile("/proc/pressure/io"); err == nil {
			p.lastIO.readPressure(raw)
		}
	}
	if p.previous != nil {
		elapsedSeconds := observedAt.Sub(p.previous.observedAt).Seconds()
		if elapsedSeconds > 0 {
			cpuUsage, cpuIowait, cpuSteal, valid := cpuRatesForSnapshot(*p.previous, *current)
			if valid {
				cpuRatesValid = true
				sample.CPUUsagePct = cpuUsage
				sample.CPUIOWaitPct = cpuIowait
				sample.CPUStealPct = cpuSteal
			}
			sample.DiskReadBytesPerSec = rateBytesPerSecond(p.previous.diskRead, current.diskRead, elapsedSeconds)
			sample.DiskWriteBytesPerSec = rateBytesPerSecond(p.previous.diskWrite, current.diskWrite, elapsedSeconds)
			sample.DiskBusyPct = diskBusyPct(*p.previous, *current)
		}
	}
	reason := "selected"
	if p.previous != nil {
		if in, out, valid, invalidReason := networkRatesForSnapshot(p.previous.network, current.network); valid {
			networkRatesValid = true
			sample.NetInBytesPerSec, sample.NetOutBytesPerSec = in, out
		} else if invalidReason != "baseline" {
			reason = invalidReason
		}
	}
	if current.network != nil {
		p.logNetworkState(current.network.counters.name, reason)
	}
	sample.CPURatesValid = new(cpuRatesValid)
	sample.NetworkRatesValid = new(networkRatesValid)

	p.previous = current
	return sample, nil
}

func (p *Provider) collectDarwin(observedAt time.Time) (agentapi.HostSamplePayload, error) {
	loadavgRaw, err := p.commandOutput("sysctl", "-n", "vm.loadavg")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("darwin sysctl vm.loadavg: %w", err)
	}
	load1, load5, load15, err := parseDarwinLoadAvg(loadavgRaw)
	if err != nil {
		return agentapi.HostSamplePayload{}, err
	}

	memsizeRaw, err := p.commandOutput("sysctl", "-n", "hw.memsize")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("darwin sysctl hw.memsize: %w", err)
	}
	memTotalBytes, err := parseDarwinMemSize(memsizeRaw)
	if err != nil {
		return agentapi.HostSamplePayload{}, err
	}

	vmStatRaw, err := p.commandOutput("vm_stat")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("darwin vm_stat: %w", err)
	}
	memUsedPct, memAvailableBytes, err := parseDarwinVMStat(vmStatRaw, memTotalBytes)
	if err != nil {
		return agentapi.HostSamplePayload{}, err
	}

	swapRaw, err := p.commandOutput("sysctl", "-n", "vm.swapusage")
	swapUsedPct := 0.0
	if err == nil {
		swapUsedPct, err = parseDarwinSwapUsage(swapRaw)
		if err != nil {
			return agentapi.HostSamplePayload{}, err
		}
	}

	bootTimeRaw, err := p.commandOutput("sysctl", "-n", "kern.boottime")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("darwin sysctl kern.boottime: %w", err)
	}
	uptimeSeconds, err := parseDarwinUptime(bootTimeRaw, observedAt)
	if err != nil {
		return agentapi.HostSamplePayload{}, err
	}

	fsStats, err := p.statFS("/")
	if err != nil {
		return agentapi.HostSamplePayload{}, fmt.Errorf("statfs /: %w", err)
	}
	diskUsedPct, inodeUsedPct := deriveUsagePercents(fsStats)

	return agentapi.HostSamplePayload{
		ObservedAt:        observedAt,
		Load1:             load1,
		Load5:             load5,
		Load15:            load15,
		MemUsedPct:        memUsedPct,
		MemAvailableBytes: memAvailableBytes,
		MemTotalBytes:     int64(memTotalBytes),
		SwapUsedPct:       swapUsedPct,
		DiskUsedPct:       diskUsedPct,
		DiskTotalBytes:    diskTotalBytes(fsStats),
		InodeUsedPct:      inodeUsedPct,
		NetworkRatesValid: new(false),
		CPURatesValid:     new(false),
		UptimeSeconds:     uptimeSeconds,
	}, nil
}

func defaultCommandOutput(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).Output()
}

func defaultStatFS(path string) (FilesystemStats, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return FilesystemStats{}, err
	}
	return FilesystemStats{
		Blocks: stat.Blocks,
		Bfree:  stat.Bfree,
		Bsize:  uint64(stat.Bsize),
		Files:  stat.Files,
		Ffree:  stat.Ffree,
	}, nil
}

func parseLoadAvg(raw []byte) (float64, float64, float64, error) {
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return 0, 0, 0, fmt.Errorf("parse /proc/loadavg: insufficient fields")
	}
	load1, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("parse load1: %w", err)
	}
	load5, err := strconv.ParseFloat(fields[1], 64)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("parse load5: %w", err)
	}
	load15, err := strconv.ParseFloat(fields[2], 64)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("parse load15: %w", err)
	}
	return load1, load5, load15, nil
}

func parseDarwinLoadAvg(raw []byte) (float64, float64, float64, error) {
	normalized := strings.NewReplacer("{", " ", "}", " ").Replace(string(raw))
	fields := strings.Fields(normalized)
	if len(fields) < 3 {
		return 0, 0, 0, fmt.Errorf("parse darwin loadavg: insufficient fields")
	}
	load1, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("parse darwin load1: %w", err)
	}
	load5, err := strconv.ParseFloat(fields[1], 64)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("parse darwin load5: %w", err)
	}
	load15, err := strconv.ParseFloat(fields[2], 64)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("parse darwin load15: %w", err)
	}
	return load1, load5, load15, nil
}

func parseDarwinMemSize(raw []byte) (uint64, error) {
	value, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse darwin hw.memsize: %w", err)
	}
	if value == 0 {
		return 0, fmt.Errorf("parse darwin hw.memsize: zero value")
	}
	return value, nil
}

func parseDarwinVMStat(raw []byte, memTotalBytes uint64) (float64, int64, error) {
	pageSize, counts, err := parseDarwinVMStatCounts(raw)
	if err != nil {
		return 0, 0, err
	}
	availablePages := counts["Pages free"] + counts["Pages inactive"] + counts["Pages speculative"]
	memAvailableBytes := availablePages * pageSize
	if memAvailableBytes > memTotalBytes {
		memAvailableBytes = memTotalBytes
	}
	memUsedPct := float64(memTotalBytes-memAvailableBytes) / float64(memTotalBytes) * 100
	return memUsedPct, int64(memAvailableBytes), nil
}

func parseDarwinVMStatCounts(raw []byte) (uint64, map[string]uint64, error) {
	counts := map[string]uint64{}
	var pageSize uint64
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.Contains(line, "page size of") {
			fields := strings.Fields(line)
			for i, field := range fields {
				if field == "of" && i+1 < len(fields) {
					value, err := strconv.ParseUint(fields[i+1], 10, 64)
					if err != nil {
						return 0, nil, fmt.Errorf("parse darwin vm_stat page size: %w", err)
					}
					pageSize = value
					break
				}
			}
			continue
		}
		name, valueText, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		valueText = strings.TrimSpace(strings.TrimSuffix(valueText, "."))
		value, err := strconv.ParseUint(valueText, 10, 64)
		if err != nil {
			continue
		}
		counts[strings.Trim(name, `"`)] = value
	}
	if pageSize == 0 {
		return 0, nil, fmt.Errorf("parse darwin vm_stat: page size missing")
	}
	return pageSize, counts, nil
}

func parseDarwinSwapUsage(raw []byte) (float64, error) {
	normalized := strings.NewReplacer("=", " ", "M", " ", "G", " ").Replace(string(raw))
	fields := strings.Fields(normalized)
	var total, used float64
	for i := 0; i+1 < len(fields); i++ {
		switch fields[i] {
		case "total":
			value, err := strconv.ParseFloat(fields[i+1], 64)
			if err != nil {
				return 0, fmt.Errorf("parse darwin swap total: %w", err)
			}
			total = value
		case "used":
			value, err := strconv.ParseFloat(fields[i+1], 64)
			if err != nil {
				return 0, fmt.Errorf("parse darwin swap used: %w", err)
			}
			used = value
		}
	}
	if total == 0 {
		return 0, nil
	}
	return used / total * 100, nil
}

func parseDarwinUptime(raw []byte, observedAt time.Time) (int64, error) {
	normalized := strings.NewReplacer("{", " ", "}", " ", "=", " ", ",", " ").Replace(string(raw))
	fields := strings.Fields(normalized)
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] != "sec" {
			continue
		}
		bootUnix, err := strconv.ParseInt(fields[i+1], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse darwin boottime sec: %w", err)
		}
		uptimeSeconds := observedAt.Unix() - bootUnix
		if uptimeSeconds < 0 {
			return 0, nil
		}
		return uptimeSeconds, nil
	}
	return 0, fmt.Errorf("parse darwin boottime: sec missing")
}

func parseMemInfo(raw []byte) (float64, int64, int64, float64, error) {
	values := map[string]uint64{}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return 0, 0, 0, 0, fmt.Errorf("parse %s: %w", key, err)
		}
		values[key] = value
	}
	memTotal := values["MemTotal"]
	memAvailable := values["MemAvailable"]
	if memTotal == 0 {
		return 0, 0, 0, 0, fmt.Errorf("parse /proc/meminfo: MemTotal missing")
	}
	memUsedPct := float64(memTotal-memAvailable) / float64(memTotal) * 100
	memAvailableBytes := int64(memAvailable * 1024)
	memTotalBytes := int64(memTotal * 1024)

	swapTotal := values["SwapTotal"]
	swapFree := values["SwapFree"]
	swapUsedPct := 0.0
	if swapTotal > 0 {
		swapUsedPct = float64(swapTotal-swapFree) / float64(swapTotal) * 100
	}
	return memUsedPct, memAvailableBytes, memTotalBytes, swapUsedPct, nil
}

func parseUptime(raw []byte) (int64, error) {
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0, fmt.Errorf("parse /proc/uptime: insufficient fields")
	}
	seconds, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, fmt.Errorf("parse uptime: %w", err)
	}
	return int64(seconds), nil
}

func parseCPUStat(raw []byte) (cpuCounters, error) {
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 || fields[0] != "cpu" {
			continue
		}
		var counters cpuCounters
		counters.fields = len(fields) - 1
		if counters.fields > len(counters.values) {
			counters.fields = len(counters.values)
		}
		for index, field := range fields[1:] {
			value, parseErr := strconv.ParseUint(field, 10, 64)
			if parseErr != nil {
				return cpuCounters{}, fmt.Errorf("parse cpu field %d: %w", index+1, parseErr)
			}
			if index < len(counters.values) {
				counters.values[index] = value
			}
		}
		if _, ok := sumCPUCounterValues(counters); !ok {
			return cpuCounters{}, fmt.Errorf("parse /proc/stat: cpu counters overflow")
		}
		return counters, nil
	}
	return cpuCounters{}, fmt.Errorf("parse /proc/stat: cpu line missing")
}

func parseNetDev(raw []byte, selected string) (networkInterfaceCounters, error) {
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) != selected {
			continue
		}
		fields := strings.Fields(parts[1])
		if len(fields) < 9 {
			return networkInterfaceCounters{}, fmt.Errorf("selected interface counters malformed")
		}
		recv, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return networkInterfaceCounters{}, fmt.Errorf("selected interface counters malformed")
		}
		transmit, err := strconv.ParseUint(fields[8], 10, 64)
		if err != nil {
			return networkInterfaceCounters{}, fmt.Errorf("selected interface counters malformed")
		}
		return networkInterfaceCounters{name: selected, netIn: recv, netOut: transmit}, nil
	}
	return networkInterfaceCounters{}, fmt.Errorf("selected interface counters absent")
}

func (p *Provider) logNetworkState(name, reason string) {
	source := "auto"
	if p.networkInterface != "" {
		source = "explicit"
	}
	state := source + "|" + name + "|" + reason
	if state == p.networkState {
		return
	}
	p.networkState = state
	p.logger.Info("host network accounting", "source", source, "interface", name, "reason", reason)
}

func (p *Provider) readNetworkSnapshot() *networkSnapshot {
	name, index, err := p.selectInterface(p.networkInterface)
	if err != nil {
		p.logNetworkState(p.networkInterface, err.Error())
		return nil
	}
	raw, err := p.readFile("/proc/net/dev")
	at := p.now()
	if err != nil {
		p.logNetworkState(name, "counters unavailable")
		return nil
	}
	counters, err := parseNetDev(raw, name)
	if err != nil {
		p.logNetworkState(name, err.Error())
		return nil
	}
	if !p.checkInterface(name, index) {
		p.logNetworkState(name, "interface changed or disappeared")
		return nil
	}
	counters.index = index
	return &networkSnapshot{counters: counters, at: at}
}

func parseDiskStats(raw []byte, diskIO *diskIOSnapshot) (uint64, uint64, uint64, error) {
	var totalRead, totalWrite, totalBusy uint64
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || skipDiskDevice(fields[2]) {
			continue
		}
		if diskIO != nil {
			diskIO.addDevice(fields)
		}
		if len(fields) < 14 {
			continue
		}
		device := fields[2]
		readSectors, err := strconv.ParseUint(fields[5], 10, 64)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("parse read sectors for %s: %w", device, err)
		}
		writeSectors, err := strconv.ParseUint(fields[9], 10, 64)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("parse write sectors for %s: %w", device, err)
		}
		busyMS, err := strconv.ParseUint(fields[12], 10, 64)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("parse io busy ms for %s: %w", device, err)
		}
		totalRead += readSectors * 512
		totalWrite += writeSectors * 512
		totalBusy += busyMS
	}
	return totalRead, totalWrite, totalBusy, nil
}

func skipDiskDevice(device string) bool {
	if strings.HasPrefix(device, "loop") || strings.HasPrefix(device, "ram") || strings.HasPrefix(device, "fd") || strings.HasPrefix(device, "dm-") || strings.HasPrefix(device, "md") {
		return true
	}
	if isPartitionDevice(device) {
		return true
	}
	return false
}

func isPartitionDevice(device string) bool {
	if strings.HasPrefix(device, "nvme") || strings.HasPrefix(device, "mmcblk") {
		if index := strings.LastIndex(device, "p"); index != -1 && index < len(device)-1 {
			return hasOnlyDigits(device[index+1:])
		}
		return false
	}
	for _, prefix := range []string{"sd", "hd", "vd", "xvd"} {
		if strings.HasPrefix(device, prefix) {
			return hasTrailingDigits(device)
		}
	}
	return false
}

func hasTrailingDigits(value string) bool {
	start := len(value)
	for start > 0 {
		ch := value[start-1]
		if ch < '0' || ch > '9' {
			break
		}
		start--
	}
	return start < len(value)
}

func hasOnlyDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func deriveUsagePercents(stats FilesystemStats) (float64, float64) {
	diskUsedPct := 0.0
	if stats.Blocks > 0 {
		diskUsedPct = float64(stats.Blocks-stats.Bfree) / float64(stats.Blocks) * 100
	}
	inodeUsedPct := 0.0
	if stats.Files > 0 {
		inodeUsedPct = float64(stats.Files-stats.Ffree) / float64(stats.Files) * 100
	}
	return diskUsedPct, inodeUsedPct
}

func diskTotalBytes(stats FilesystemStats) int64 {
	if stats.Blocks == 0 || stats.Bsize == 0 {
		return 0
	}
	return int64(stats.Blocks * stats.Bsize)
}

func sumCPUCounterValues(counters cpuCounters) (uint64, bool) {
	var total uint64
	for _, value := range counters.values {
		if value > ^uint64(0)-total {
			return 0, false
		}
		total += value
	}
	return total, true
}

func cpuRatesForSnapshot(previous, current snapshot) (usage, iowait, steal float64, valid bool) {
	if !previous.cpuPresent ||
		!current.cpuPresent ||
		previous.cpu.fields != current.cpu.fields ||
		previous.observedAt.IsZero() ||
		current.observedAt.IsZero() ||
		!current.observedAt.After(previous.observedAt) {
		return 0, 0, 0, false
	}
	if _, ok := sumCPUCounterValues(previous.cpu); !ok {
		return 0, 0, 0, false
	}
	if _, ok := sumCPUCounterValues(current.cpu); !ok {
		return 0, 0, 0, false
	}

	var deltas [8]uint64
	for index := range deltas {
		if current.cpu.values[index] < previous.cpu.values[index] {
			return 0, 0, 0, false
		}
		deltas[index] = current.cpu.values[index] - previous.cpu.values[index]
	}

	var deltaTotal uint64
	for _, delta := range deltas {
		if delta > ^uint64(0)-deltaTotal {
			return 0, 0, 0, false
		}
		deltaTotal += delta
	}
	if deltaTotal == 0 {
		return 0, 0, 0, false
	}

	var busy uint64
	for index, delta := range deltas {
		if index == 3 || index == 4 {
			continue
		}
		if delta > ^uint64(0)-busy {
			return 0, 0, 0, false
		}
		busy += delta
	}
	return float64(busy) / float64(deltaTotal) * 100,
		float64(deltas[4]) / float64(deltaTotal) * 100,
		float64(deltas[7]) / float64(deltaTotal) * 100,
		true
}

func rateBytesPerSecond(previous, current uint64, elapsedSeconds float64) int64 {
	if elapsedSeconds <= 0 || current < previous {
		return 0
	}
	return int64(float64(current-previous) / elapsedSeconds)
}

func networkRatesForSnapshot(previous, current *networkSnapshot) (int64, int64, bool, string) {
	if previous == nil || current == nil {
		return 0, 0, false, "baseline"
	}
	if previous.counters.name != current.counters.name || previous.counters.index != current.counters.index {
		return 0, 0, false, "interface changed"
	}
	if current.counters.netIn < previous.counters.netIn || current.counters.netOut < previous.counters.netOut {
		return 0, 0, false, "counter reset"
	}
	elapsed := current.at.Sub(previous.at).Seconds()
	if elapsed <= 0 {
		return 0, 0, false, "invalid counter interval"
	}
	in := float64(current.counters.netIn-previous.counters.netIn) / elapsed
	out := float64(current.counters.netOut-previous.counters.netOut) / elapsed
	if in >= float64(math.MaxInt64) || out >= float64(math.MaxInt64) {
		return 0, 0, false, "counter rate overflow"
	}
	return int64(in), int64(out), true, ""
}

func diskBusyPct(previous, current snapshot) float64 {
	elapsedMillis := current.observedAt.Sub(previous.observedAt).Milliseconds()
	if elapsedMillis <= 0 || current.diskBusyMS < previous.diskBusyMS {
		return 0
	}
	pct := float64(current.diskBusyMS-previous.diskBusyMS) / float64(elapsedMillis) * 100
	if pct > 100 {
		return 100
	}
	return pct
}
