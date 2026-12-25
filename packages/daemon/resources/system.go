//go:build !js

package resources

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
)

const (
	// cpuMinWindow is the shortest span a CPU busy reading covers once a baseline exists, so back-to-back readings are not dominated by tick granularity.
	cpuMinWindow = time.Second
	// cpuMaxWindow is the oldest baseline a CPU busy reading may use; an older one would average minutes of history into "now", so a fresh pair of readings is taken instead.
	cpuMaxWindow = time.Minute
	// cpuSampleWindow is how long a reading without a usable baseline waits between its two counter readings.
	cpuSampleWindow = 250 * time.Millisecond
)

// errNoCPUTimes reports a platform that returned no aggregate CPU counters.
var errNoCPUTimes = errors.New("resources: no aggregate CPU times")

// provider reads the process table and the aggregate CPU counters; tests substitute fake listings.
type provider interface {
	processes(ctx context.Context) ([]procInfo, error)
	cpuTimes(ctx context.Context) (cpu.TimesStat, error)
}

// hostProvider reads the machine the daemon runs on.
type hostProvider struct{}

func (hostProvider) processes(ctx context.Context) ([]procInfo, error) { return listProcesses(ctx) }

func (hostProvider) processesForOwners(ctx context.Context, owners []Owner) ([]procInfo, error) {
	return listProcessesForOwners(ctx, owners)
}

func (hostProvider) cpuTimes(ctx context.Context) (cpu.TimesStat, error) {
	times, err := cpu.TimesWithContext(ctx, false)
	if err != nil {
		return cpu.TimesStat{}, err
	}
	if len(times) == 0 {
		return cpu.TimesStat{}, errNoCPUTimes
	}
	return times[0], nil
}

type cpuReading struct {
	idle, total float64 // seconds
	at          time.Time
}

func newCPUReading(t cpu.TimesStat, at time.Time) cpuReading {
	// Linux already counts guest time in user and nice; on other systems both are zero.
	total := t.Total() - t.Guest - t.GuestNice
	return cpuReading{idle: t.Idle + t.Iowait, total: total, at: at}
}

// busyPercentSince returns the share of CPU time that was not idle between two readings.
func (r cpuReading) busyPercentSince(prev cpuReading) (float64, bool) {
	if r.total <= prev.total || r.idle < prev.idle {
		return 0, false
	}
	dt := r.total - prev.total
	busy := 100 * (dt - (r.idle - prev.idle)) / dt
	return min(100, max(0, busy)), true
}

// cpuBusy turns cumulative CPU counters into a busy percent without blocking: each reading is compared with a baseline at least cpuMinWindow old, kept from earlier readings. Only when no baseline from the last cpuMaxWindow exists does a reading wait cpuSampleWindow for a second counter reading.
type cpuBusy struct {
	mu sync.Mutex
	// older is the baseline readings compare against; newer becomes the baseline once it is cpuMinWindow old.
	older, newer cpuReading
}

func (c *cpuBusy) read(ctx context.Context, sys provider) (float64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, err := sys.cpuTimes(ctx)
	if err != nil {
		return 0, false
	}
	now := newCPUReading(t, time.Now())
	if c.newer.at.IsZero() || now.at.Sub(c.newer.at) > cpuMaxWindow {
		select {
		case <-ctx.Done():
			return 0, false
		case <-time.After(cpuSampleWindow):
		}
		t, err := sys.cpuTimes(ctx)
		if err != nil {
			return 0, false
		}
		c.older, c.newer = now, newCPUReading(t, time.Now())
		return c.newer.busyPercentSince(c.older)
	}
	if now.at.Sub(c.newer.at) >= cpuMinWindow {
		c.older, c.newer = c.newer, now
	}
	return now.busyPercentSince(c.older)
}

// readLoad1 reads the one-minute load average. Windows keeps none: gopsutil emulates one there with a background sampler that reads zero for its first minute, so the pressure rule uses CPU busy instead.
func readLoad1(ctx context.Context) (float64, bool) {
	if runtime.GOOS == "windows" {
		return 0, false
	}
	avg, err := load.AvgWithContext(ctx)
	if err != nil || avg.Load1 < 0 {
		return 0, false
	}
	return avg.Load1, true
}

// readMemory returns total physical memory and the bytes available without swapping, which counts reclaimable cache (free plus inactive pages on macOS, MemAvailable on Linux, the standby list on Windows).
func readMemory(ctx context.Context) (total, available uint64, ok bool) {
	vm, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil || vm.Total == 0 {
		return 0, 0, false
	}
	return vm.Total, min(vm.Available, vm.Total), true
}
