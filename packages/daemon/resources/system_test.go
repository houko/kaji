//go:build !js

package resources

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
)

// fakeProvider serves scripted process listings and CPU counters in order, repeating the last one.
type fakeProvider struct {
	listings [][]procInfo
	times    []cpu.TimesStat
	nList    int
	nTimes   int
}

func (f *fakeProvider) processes(context.Context) ([]procInfo, error) {
	l := f.listings[min(f.nList, len(f.listings)-1)]
	f.nList++
	return l, nil
}

func (f *fakeProvider) cpuTimes(context.Context) (cpu.TimesStat, error) {
	t := f.times[min(f.nTimes, len(f.times)-1)]
	f.nTimes++
	return t, nil
}

func TestCPUReadingBusyPercent(t *testing.T) {
	at := time.Now()
	a := newCPUReading(cpu.TimesStat{User: 100, System: 100, Idle: 700, Iowait: 100}, at)
	b := newCPUReading(cpu.TimesStat{User: 200, System: 200, Idle: 800, Iowait: 100}, at)
	if busy, ok := b.busyPercentSince(a); !ok || busy < 66.6 || busy > 66.7 {
		t.Fatalf("busy = %v %v, want 66.7", busy, ok)
	}
	if _, ok := a.busyPercentSince(b); ok {
		t.Fatal("counters going backwards must not produce a value")
	}
	// Linux counts guest time inside user time as well, so it must not be added twice.
	g1 := newCPUReading(cpu.TimesStat{User: 100, Idle: 100, Guest: 50}, at)
	g2 := newCPUReading(cpu.TimesStat{User: 200, Idle: 200, Guest: 100}, at)
	if busy, ok := g2.busyPercentSince(g1); !ok || busy != 50 {
		t.Fatalf("busy with guest time = %v %v, want 50", busy, ok)
	}
}

func TestCPUBusyKeepsBaselineAtLeastMinWindowOld(t *testing.T) {
	f := &fakeProvider{times: []cpu.TimesStat{
		{User: 10, Idle: 90},  // first reading
		{User: 20, Idle: 100}, // a quarter second later: 50% busy
		{User: 40, Idle: 100}, // immediately after: compared with the first reading
		{User: 60, Idle: 100}, // a second later: compared with the second reading
	}}
	var c cpuBusy
	ctx := context.Background()

	start := time.Now()
	if busy, ok := c.read(ctx, f); !ok || busy != 50 {
		t.Fatalf("first reading = %v %v, want 50 over the sample window", busy, ok)
	}
	if waited := time.Since(start); waited < cpuSampleWindow {
		t.Fatalf("first reading returned after %v, want a %v sample window", waited, cpuSampleWindow)
	}

	start = time.Now()
	if busy, ok := c.read(ctx, f); !ok || busy != 75 {
		t.Fatalf("second reading = %v %v, want 75 against the first baseline", busy, ok)
	}
	if waited := time.Since(start); waited >= cpuSampleWindow {
		t.Fatalf("reading with a baseline blocked for %v", waited)
	}

	// Age the newer baseline past the minimum window: it becomes the comparison point.
	c.newer.at = c.newer.at.Add(-cpuMinWindow)
	if busy, ok := c.read(ctx, f); !ok || busy != 100 {
		t.Fatalf("third reading = %v %v, want 100 against the second reading", busy, ok)
	}
}

func TestCPUBusyResamplesAfterStaleBaseline(t *testing.T) {
	f := &fakeProvider{times: []cpu.TimesStat{
		{User: 10, Idle: 90},
		{User: 20, Idle: 100},
		{User: 1000, Idle: 1000}, // long after: the old baseline would average hours of history
		{User: 1000, Idle: 1010}, // a quarter second later: idle
	}}
	var c cpuBusy
	ctx := context.Background()
	if _, ok := c.read(ctx, f); !ok {
		t.Fatal("first reading failed")
	}
	c.older.at = c.older.at.Add(-2 * cpuMaxWindow)
	c.newer.at = c.newer.at.Add(-2 * cpuMaxWindow)
	if busy, ok := c.read(ctx, f); !ok || busy != 0 {
		t.Fatalf("reading after a stale baseline = %v %v, want 0 from a fresh sample window", busy, ok)
	}
}

func TestLoadCoversTheTimeSinceThePreviousLoad(t *testing.T) {
	f := &fakeProvider{times: []cpu.TimesStat{{Idle: 100}}}
	m := New(Sources{}, Options{})
	m.sys = f
	ctx := context.Background()
	m.Load(ctx)
	age := func(at *time.Time) { *at = at.Add(-2 * time.Second) }
	set := func(user, idle float64) {
		f.times, f.nTimes = []cpu.TimesStat{{User: user, Idle: idle}}, 0
		age(&m.cpu.newer.at)
		age(&m.loadCPU.newer.at)
		age(&m.machineAt)
	}
	// Ninety idle seconds of CPU time, which someone else reads, and then ten busy ones.
	set(0, 190)
	m.MachineStatus(ctx)
	set(10, 190)
	if st := m.MachineStatus(ctx); st.CPUBusyPercent == nil || *st.CPUBusyPercent != 100 {
		t.Fatalf("the shared reading = %v, want only the busy part", st.CPUBusyPercent)
	}
	if st := m.Load(ctx); st.CPUBusyPercent == nil || *st.CPUBusyPercent != 10 {
		t.Fatalf("load = %v, want 10%% over the whole time", *st.CPUBusyPercent)
	}
}

func TestMonitorUsageUsesDeltaSinceLastSample(t *testing.T) {
	owner := Owner{Kind: "session", ID: "a1", PID: 100}
	gone := Owner{Kind: "script", ID: "web", WorkspaceID: "ws", PID: 300}
	f := &fakeProvider{listings: [][]procInfo{
		{
			{PID: 100, PPID: 1, RSS: 1000, CPUTime: 10 * time.Second, Elapsed: 100 * time.Second},
			{PID: 101, PPID: 100, RSS: 500, CPUTime: 0, Elapsed: 50 * time.Second},
		},
		{
			{PID: 100, PPID: 1, RSS: 2000, CPUTime: 10 * time.Second, Elapsed: 200 * time.Second},
			{PID: 101, PPID: 100, RSS: 500, CPUTime: 0, Elapsed: 150 * time.Second},
		},
	}}
	var forgotten []Owner
	m := New(Sources{Owners: func() []Owner { return []Owner{owner, gone} }, Forget: func(o Owner) { forgotten = append(forgotten, o) }}, Options{})
	m.sys = f

	usage, err := m.Usage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(usage) != 1 || usage[0].Processes != 2 || usage[0].MemoryBytes != 1500 {
		t.Fatalf("first usage = %+v, want both processes of the session tree", usage)
	}
	if pct := usage[0].CPUPercent; pct < 9.99 || pct > 10.01 {
		t.Fatalf("first CPU = %v, want the 10%% lifetime average of a process seen for the first time", pct)
	}
	if len(forgotten) != 1 || forgotten[0].ID != "web" {
		t.Fatalf("forgotten = %+v, want the script whose process is gone", forgotten)
	}

	usage, err = m.Usage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if usage[0].CPUPercent != 0 || usage[0].MemoryBytes != 2500 {
		t.Fatalf("second usage = %+v, want no CPU since the previous sample and the new memory", usage[0])
	}
}

// TestHostProviderReadsThisMachine checks the gopsutil readings against the test process itself.
func TestHostProviderReadsThisMachine(t *testing.T) {
	ctx := context.Background()
	procs, err := hostProvider{}.processes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var self *procInfo
	for i := range procs {
		if procs[i].PID == os.Getpid() {
			self = &procs[i]
		}
	}
	if self == nil {
		t.Fatalf("listing of %d processes misses the test process %d", len(procs), os.Getpid())
	}
	if self.PPID != os.Getppid() || self.RSS == 0 || self.Elapsed <= 0 || self.Elapsed > time.Hour {
		t.Fatalf("test process = %+v, want parent %d, resident memory and a recent start", *self, os.Getppid())
	}
	if _, err := (hostProvider{}).cpuTimes(ctx); err != nil {
		t.Fatalf("cpu times: %v", err)
	}
	if total, avail, ok := readMemory(ctx); !ok || avail == 0 || avail > total {
		t.Fatalf("memory = %d of %d %v", avail, total, ok)
	}
	if _, ok := readLoad1(ctx); ok != (runtime.GOOS != "windows") {
		t.Fatalf("load average available = %v on %s", ok, runtime.GOOS)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if free, total, err := DiskUsage(home); err != nil || total == 0 || free > total {
		t.Fatalf("disk usage = %d of %d, %v", free, total, err)
	}
}
