//go:build linux

package resources

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// cpuSampleWindow is how long readCPUBusy waits between its two /proc/stat readings.
const cpuSampleWindow = 250 * time.Millisecond

func readCPUBusy(ctx context.Context) (float64, bool) {
	first, ok := readProcStat()
	if !ok {
		return 0, false
	}
	select {
	case <-ctx.Done():
		return 0, false
	case <-time.After(cpuSampleWindow):
	}
	second, ok := readProcStat()
	if !ok {
		return 0, false
	}
	return second.busyPercentSince(first)
}

func readProcStat() (cpuTicks, bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTicks{}, false
	}
	return parseProcStat(string(b))
}

func readLoad1() (float64, bool) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, false
	}
	return parseLoadavg(string(b))
}

func readMemory(context.Context) (total, available uint64, ok bool) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	return parseMeminfo(string(b))
}

func readOnBattery(context.Context) (bool, bool) {
	dirs, err := filepath.Glob("/sys/class/power_supply/*")
	if err != nil {
		return false, false
	}
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(b))
	}
	supplies := make([]powerSupply, 0, len(dirs))
	for _, dir := range dirs {
		supplies = append(supplies, powerSupply{Type: read(dir, "type"), Online: read(dir, "online"), Status: read(dir, "status")})
	}
	return onBatteryFromSupplies(supplies), true
}

// readIdleSeconds has no display-server-independent source on Linux: X11 and Wayland each keep their own input idle time, and a headless daemon may run with neither.
func readIdleSeconds(context.Context) (int64, bool) { return 0, false }
