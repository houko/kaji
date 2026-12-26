//go:build !js

// Package resources reports the daemon machine's status (Cindy machineStatus), attributes memory and CPU to the process trees Kaji started for sessions, terminals and scripts (Orca resource manager), and detects host pressure with hysteresis (T3 Code resourceTelemetry).
package resources

import (
	"context"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// DefaultInterval is how often the pressure sampler runs.
	DefaultInterval = 15 * time.Second
	// machineCacheTTL bounds how often an on-demand machine status is recomputed. It is just under the second at which clients ask while they show it live.
	machineCacheTTL = 900 * time.Millisecond
	// powerCacheTTL bounds the battery and input idle readings, which run external commands on macOS.
	powerCacheTTL = 5 * time.Second
	// toolTimeout bounds each external command (pmset, ioreg) and each pressure sample.
	toolTimeout = 5 * time.Second
	// cpuMarkTTL drops the previous CPU reading of processes that were not seen for this long, so a reused PID never inherits it.
	cpuMarkTTL = 2 * time.Minute
)

// Sources is what the monitor reads from the daemon at each sample.
type Sources struct {
	// WorkspaceDirs lists active workspace directories and the folder new worktrees go to, whose volumes are reported beside the home volume.
	WorkspaceDirs func() []string
	// Owners lists the process tree roots to attribute.
	Owners          func() []Owner
	RunningSessions func() int
	// Forget is told about owners whose root process is gone or was replaced; nil ignores them.
	Forget func(Owner)
}

// Options tunes a Monitor.
type Options struct {
	// Interval overrides DefaultInterval.
	Interval time.Duration
	// Thresholds overrides DefaultThresholds when non-nil.
	Thresholds *Thresholds
	// OnPressure receives every sample that finds pressure, and one event with a nil Pressure when it clears.
	OnPressure func(protocol.HostPressureEvent)
}

type cpuMark struct {
	cpu     time.Duration
	elapsed time.Duration
	at      time.Time
}

// Monitor serves machine status and resource snapshots on demand and, while enabled, samples for host pressure.
type Monitor struct {
	src  Sources
	opts Options
	sys  provider
	cpu  cpuBusy

	// sampleMu serializes process sampling, which owns the previous CPU readings.
	sampleMu sync.Mutex
	marks    map[int]cpuMark

	// machineMu serializes machine status refreshes so concurrent callers share one.
	machineMu sync.Mutex
	machine   protocol.MachineStatus
	machineAt time.Time
	// onBattery and idleSeconds are the readings of powerAt.
	onBattery   *bool
	idleSeconds *int64
	powerAt     time.Time
	// load is the last machine status that Load read or took over.
	load protocol.MachineStatus
	// loadCPU has the baseline of Load alone. The one in cpu moves with every reader, so a reading there may cover just the last second.
	loadCPU cpuBusy

	mu       sync.Mutex
	tracker  *pressureTracker
	pressure *protocol.HostPressure
	stop     context.CancelFunc
	done     chan struct{}
}

// New returns a monitor whose pressure sampler is off until SetEnabled.
func New(src Sources, opts Options) *Monitor {
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	th := DefaultThresholds()
	if opts.Thresholds != nil {
		th = *opts.Thresholds
	}
	return &Monitor{src: src, opts: opts, sys: hostProvider{}, marks: map[int]cpuMark{}, tracker: newPressureTracker(th)}
}

// MachineStatus returns the full machine status, recomputed at most about once a second, its battery and input idle readings every few seconds. Only the first CPU reading, or one after a minute without readings, waits a quarter second for a second counter reading.
func (m *Monitor) MachineStatus(ctx context.Context) protocol.MachineStatus {
	m.machineMu.Lock()
	defer m.machineMu.Unlock()
	if !m.machineAt.IsZero() && time.Since(m.machineAt) < machineCacheTTL {
		return m.machine
	}
	st := m.readMachine(ctx)
	if time.Since(m.powerAt) >= powerCacheTTL {
		m.onBattery, m.idleSeconds = readPower(ctx)
		m.powerAt = time.Now()
	}
	st.OnBattery, st.IdleSeconds = m.onBattery, m.idleSeconds
	m.machine, m.machineAt = st, time.Now()
	return st
}

// Load is MachineStatus without the battery and input idle readings, cheap enough to be asked every few seconds for good. Its CPU reading covers the time since the previous Load, whoever else read the machine in between.
func (m *Monitor) Load(ctx context.Context) protocol.MachineStatus {
	m.machineMu.Lock()
	defer m.machineMu.Unlock()
	if m.machine.CollectedAt.After(m.load.CollectedAt) {
		m.load = m.machine
	}
	if time.Since(m.load.CollectedAt) >= machineCacheTTL {
		m.load = m.readMachine(ctx)
	}
	st := m.load
	if v, ok := m.loadCPU.read(ctx, m.sys); ok {
		st.CPUBusyPercent = &v
	}
	return st
}

// readMachine reads every field but those of readPower, which run external commands on macOS: the sampler and clients that ask every second must stay cheap. The CPU reading is a counter read, so the sampler also keeps its baseline fresh.
func (m *Monitor) readMachine(ctx context.Context) protocol.MachineStatus {
	st := protocol.MachineStatus{Cores: runtime.NumCPU(), CollectedAt: time.Now().UTC()}
	if v, ok := readLoad1(ctx); ok {
		st.Load1 = &v
	}
	if v, ok := m.cpu.read(ctx, m.sys); ok {
		st.CPUBusyPercent = &v
	}
	if total, avail, ok := readMemory(ctx); ok {
		st.MemoryTotal, st.MemoryAvailable = &total, &avail
	}
	st.Disks = m.readDisks()
	if m.src.RunningSessions != nil {
		st.RunningSessions = m.src.RunningSessions()
	}
	return st
}

type powerValues struct {
	onBattery   bool
	idleSeconds int64
}

// readPower reads whether the machine runs on battery and how long nobody used it, nil where that is unknown.
func readPower(ctx context.Context) (onBattery *bool, idleSeconds *int64) {
	if readPowerConcurrent() {
		var (
			wg      sync.WaitGroup
			idleVal int64
			idleOK  bool
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			idleVal, idleOK = readIdleSeconds(ctx)
		}()
		battVal, battOK := readOnBattery(ctx)
		wg.Wait()
		if !battOK && !idleOK {
			return nil, nil
		}
		vals := &powerValues{onBattery: battVal, idleSeconds: idleVal}
		if battOK {
			onBattery = &vals.onBattery
		}
		if idleOK {
			idleSeconds = &vals.idleSeconds
		}
		return onBattery, idleSeconds
	}
	battVal, battOK := readOnBattery(ctx)
	idleVal, idleOK := readIdleSeconds(ctx)
	if !battOK && !idleOK {
		return nil, nil
	}
	vals := &powerValues{onBattery: battVal, idleSeconds: idleVal}
	if battOK {
		onBattery = &vals.onBattery
	}
	if idleOK {
		idleSeconds = &vals.idleSeconds
	}
	return onBattery, idleSeconds
}

// readDisks reports the home volume and every other volume holding an active workspace, each once.
func (m *Monitor) readDisks() []protocol.DiskStatus {
	var disks []protocol.DiskStatus
	seen := map[string]bool{}
	add := func(role, path string) {
		id, err := volumeID(path)
		if err != nil || seen[id] {
			return
		}
		free, total, err := DiskUsage(path)
		if err != nil {
			return
		}
		seen[id] = true
		disks = append(disks, protocol.DiskStatus{Role: role, Path: path, Free: free, Total: total})
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(protocol.DiskRoleHome, home)
	}
	if m.src.WorkspaceDirs != nil {
		for _, dir := range m.src.WorkspaceDirs() {
			add(protocol.DiskRoleWorkspaces, dir)
		}
	}
	return disks
}

// Usage samples every owner's process tree now.
func (m *Monitor) Usage(ctx context.Context) ([]protocol.ResourceUsage, error) {
	var owners []Owner
	if m.src.Owners != nil {
		owners = m.src.Owners()
	}
	m.sampleMu.Lock()
	defer m.sampleMu.Unlock()
	var (
		procs []procInfo
		err   error
	)
	if tp, ok := m.sys.(interface {
		processesForOwners(context.Context, []Owner) ([]procInfo, error)
	}); ok {
		procs, err = tp.processesForOwners(ctx, owners)
	} else {
		procs, err = m.sys.processes(ctx)
	}
	if err != nil {
		return nil, err
	}
	now := time.Now()
	res := attribute(procs, owners, now, func(p procInfo) float64 { return m.cpuPercent(p, now) })
	for _, p := range procs {
		m.marks[p.PID] = cpuMark{cpu: p.CPUTime, elapsed: p.Elapsed, at: now}
	}
	for pid, mk := range m.marks {
		if now.Sub(mk.at) > cpuMarkTTL {
			delete(m.marks, pid)
		}
	}
	if m.src.Forget != nil {
		for _, o := range res.gone {
			m.src.Forget(o)
		}
	}
	if res.usage == nil {
		res.usage = []protocol.ResourceUsage{}
	}
	return res.usage, nil
}

// cpuPercent is the process's CPU since the previous sample, in percent of one core; a process seen for the first time reports its lifetime average.
func (m *Monitor) cpuPercent(p procInfo, now time.Time) float64 {
	if mk, ok := m.marks[p.PID]; ok && p.CPUTime >= mk.cpu && p.Elapsed >= mk.elapsed {
		if wall := now.Sub(mk.at); wall > 0 {
			return 100 * float64(p.CPUTime-mk.cpu) / float64(wall)
		}
	}
	if p.Elapsed <= 0 {
		return 0
	}
	return 100 * float64(p.CPUTime) / float64(p.Elapsed)
}

// Snapshot returns the machine status, every owner's usage and the current pressure notice.
func (m *Monitor) Snapshot(ctx context.Context) (protocol.ResourcesSnapshot, error) {
	usage, err := m.Usage(ctx)
	if err != nil {
		return protocol.ResourcesSnapshot{}, err
	}
	return protocol.ResourcesSnapshot{
		Machine:     m.MachineStatus(ctx),
		Usage:       usage,
		Pressure:    m.Pressure(),
		CollectedAt: time.Now().UTC(),
	}, nil
}

// Pressure returns the latest pressure notice, nil when the host is fine or the sampler is off.
func (m *Monitor) Pressure() *protocol.HostPressure {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pressure
}

// SetEnabled starts or stops the pressure sampler. Stopping clears an active notice.
func (m *Monitor) SetEnabled(on bool) {
	m.mu.Lock()
	running := m.stop != nil
	if on == running {
		m.mu.Unlock()
		return
	}
	if on {
		ctx, cancel := context.WithCancel(context.Background())
		m.stop, m.done = cancel, make(chan struct{})
		go m.loop(ctx, m.done)
		m.mu.Unlock()
		return
	}
	stop, done := m.stop, m.done
	m.stop, m.done = nil, nil
	m.mu.Unlock()
	stop()
	<-done
	m.mu.Lock()
	cleared := m.pressure != nil
	m.pressure = nil
	m.tracker = newPressureTracker(m.tracker.th)
	m.mu.Unlock()
	if cleared && m.opts.OnPressure != nil {
		m.opts.OnPressure(protocol.HostPressureEvent{})
	}
}

// Close stops the sampler.
func (m *Monitor) Close() { m.SetEnabled(false) }

func (m *Monitor) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	t := time.NewTicker(m.opts.Interval)
	defer t.Stop()
	for {
		m.sample(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Monitor) sample(ctx context.Context) {
	sctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	machine := m.readMachine(sctx)
	usage, err := m.Usage(sctx)
	if err != nil || ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	prev := m.pressure
	next := m.tracker.observe(time.Now(), machine, usage)
	m.pressure = next
	m.mu.Unlock()
	if m.opts.OnPressure != nil && (next != nil || prev != nil) {
		m.opts.OnPressure(protocol.HostPressureEvent{Pressure: next})
	}
}
