package resources

import (
	"bufio"
	"strconv"
	"strings"
	"time"
)

// procInfo is one process as the platform lists it.
type procInfo struct {
	PID     int
	PPID    int
	RSS     uint64 // resident bytes
	CPUTime time.Duration
	Elapsed time.Duration
}

// psArgs lists every process with the columns parsePS reads; RSS is in KiB on both macOS and Linux.
var psArgs = []string{"-A", "-o", "pid=,ppid=,rss=,time=,etime="}

// parsePS parses the output of `ps` run with psArgs. Lines that do not parse are skipped, so one odd process never hides the rest.
func parsePS(out string) []procInfo {
	var procs []procInfo
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		rss, err3 := strconv.ParseUint(f[2], 10, 64)
		cpu, ok1 := parseClock(f[3])
		elapsed, ok2 := parseClock(f[4])
		if err1 != nil || err2 != nil || err3 != nil || !ok1 || !ok2 || pid <= 0 {
			continue
		}
		procs = append(procs, procInfo{PID: pid, PPID: ppid, RSS: rss * 1024, CPUTime: cpu, Elapsed: elapsed})
	}
	return procs
}

// parseClock parses ps time and etime columns: [[dd-]hh:]mm:ss with optional fractional seconds. Minutes may exceed 59 (macOS cputime).
func parseClock(s string) (time.Duration, bool) {
	var days int64
	if d, rest, ok := strings.Cut(s, "-"); ok {
		n, err := strconv.ParseInt(d, 10, 64)
		if err != nil || n < 0 {
			return 0, false
		}
		days, s = n, rest
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	secs, err := strconv.ParseFloat(parts[len(parts)-1], 64)
	if err != nil || secs < 0 {
		return 0, false
	}
	total := secs + float64(days)*86400
	mult := 60.0
	for i := len(parts) - 2; i >= 0; i-- {
		n, err := strconv.ParseInt(parts[i], 10, 64)
		if err != nil || n < 0 {
			return 0, false
		}
		total += float64(n) * mult
		mult *= 60
	}
	return time.Duration(total * float64(time.Second)), true
}

// parseVMStatAvailable reads macOS `vm_stat` output and returns the bytes available without swapping: free, inactive and speculative pages, which the kernel reclaims on demand.
func parseVMStatAvailable(out string) (uint64, bool) {
	pageSize := uint64(4096)
	pages := map[string]uint64{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if i := strings.Index(line, "page size of "); i >= 0 {
			if n, err := strconv.ParseUint(strings.Fields(line[i+len("page size of "):])[0], 10, 64); err == nil && n > 0 {
				pageSize = n
			}
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(val), "."), 10, 64)
		if err != nil {
			continue
		}
		pages[strings.TrimSpace(key)] = n
	}
	free, ok1 := pages["Pages free"]
	inactive, ok2 := pages["Pages inactive"]
	if !ok1 || !ok2 {
		return 0, false
	}
	return (free + inactive + pages["Pages speculative"]) * pageSize, true
}

// parseTopCPUBusy reads `top -l 2 -n 0 -s 1` output on macOS. The first sample covers the time since boot, so the last "CPU usage" line is used; busy is everything but idle.
func parseTopCPUBusy(out string) (float64, bool) {
	busy, found := 0.0, false
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "CPU usage:") {
			continue
		}
		for _, part := range strings.Split(strings.TrimPrefix(line, "CPU usage:"), ",") {
			part = strings.TrimSpace(part)
			if !strings.HasSuffix(part, "idle") {
				continue
			}
			pct := strings.TrimSuffix(strings.Fields(part)[0], "%")
			if idle, err := strconv.ParseFloat(pct, 64); err == nil && idle >= 0 && idle <= 100 {
				busy, found = 100-idle, true
			}
		}
	}
	return busy, found
}

// parsePmsetOnBattery reads `pmset -g batt`: the first line names the power source.
func parsePmsetOnBattery(out string) (bool, bool) {
	switch {
	case strings.Contains(out, "'Battery Power'"):
		return true, true
	case strings.Contains(out, "'AC Power'"), strings.Contains(out, "'UPS Power'"):
		return false, true
	}
	return false, false
}

// parseIoregIdleSeconds reads HIDIdleTime (nanoseconds since the last keyboard or mouse input) from `ioreg -c IOHIDSystem`.
func parseIoregIdleSeconds(out string) (int64, bool) {
	i := strings.Index(out, `"HIDIdleTime" = `)
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(out[i+len(`"HIDIdleTime" = `):])
	if len(f) == 0 {
		return 0, false
	}
	ns, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil || ns < 0 {
		return 0, false
	}
	return ns / int64(time.Second), true
}

// parseMeminfo reads MemTotal and MemAvailable (which counts reclaimable cache) from Linux /proc/meminfo.
func parseMeminfo(out string) (total, available uint64, ok bool) {
	var haveTotal, haveAvail bool
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total, haveTotal = n*1024, true
		case "MemAvailable:":
			available, haveAvail = n*1024, true
		}
	}
	return total, available, haveTotal && haveAvail
}

// cpuTicks is the aggregate CPU time counters of /proc/stat (Linux) or GetSystemTimes (Windows).
type cpuTicks struct {
	idle, total uint64
}

// busyPercentSince returns the share of CPU time that was not idle between two readings.
func (t cpuTicks) busyPercentSince(prev cpuTicks) (float64, bool) {
	if t.total <= prev.total || t.idle < prev.idle {
		return 0, false
	}
	dt := float64(t.total - prev.total)
	return 100 * (dt - float64(t.idle-prev.idle)) / dt, true
}

// parseProcStat reads the aggregate "cpu" line of Linux /proc/stat; idle includes iowait.
func parseProcStat(out string) (cpuTicks, bool) {
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var t cpuTicks
		for i, s := range f[1:] {
			n, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				return cpuTicks{}, false
			}
			// guest and guest_nice (fields 9 and 10) are already counted in user and nice.
			if i >= 8 {
				break
			}
			t.total += n
			if i == 3 || i == 4 {
				t.idle += n
			}
		}
		return t, true
	}
	return cpuTicks{}, false
}

// parseLoadavg reads the one-minute load average from Linux /proc/loadavg.
func parseLoadavg(out string) (float64, bool) {
	f := strings.Fields(out)
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(f[0], 64)
	return v, err == nil && v >= 0
}

// powerSupply is one entry of Linux /sys/class/power_supply.
type powerSupply struct {
	Type   string // "Mains" | "Battery" | "USB" | ...
	Online string // "1" when a mains or USB supply is connected
	Status string // battery "Charging" | "Discharging" | "Full" | ...
}

// onBatteryFromSupplies reports whether the machine runs on battery: a battery is discharging, or batteries exist and no external supply is online. A machine without a battery is never on battery.
func onBatteryFromSupplies(supplies []powerSupply) bool {
	hasBattery, external := false, false
	for _, s := range supplies {
		switch s.Type {
		case "Battery":
			hasBattery = true
			if strings.EqualFold(s.Status, "Discharging") {
				return true
			}
		default:
			if strings.TrimSpace(s.Online) == "1" {
				external = true
			}
		}
	}
	return hasBattery && !external
}
