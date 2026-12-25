package resources

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func machineWith(availFrac float64, diskFree uint64, load float64) protocol.MachineStatus {
	total := uint64(16 * gib)
	avail := uint64(float64(total) * availFrac)
	return protocol.MachineStatus{
		Cores:           4,
		Load1:           &load,
		MemoryTotal:     &total,
		MemoryAvailable: &avail,
		Disks:           []protocol.DiskStatus{{Role: protocol.DiskRoleHome, Free: diskFree, Total: 500 * gib}},
	}
}

func TestPressureMemoryHysteresis(t *testing.T) {
	tr := newPressureTracker(DefaultThresholds())
	t0 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	usage := []protocol.ResourceUsage{
		{Kind: protocol.ResourceKindSession, ID: "small", MemoryBytes: 1 * gib},
		{Kind: protocol.ResourceKindSession, ID: "big", MemoryBytes: 6 * gib},
		{Kind: protocol.ResourceKindTerminal, ID: "mid", MemoryBytes: 2 * gib},
		{Kind: protocol.ResourceKindScript, ID: "tiny", MemoryBytes: 1},
		{Kind: protocol.ResourceKindScript, ID: "idle"},
	}
	if p := tr.observe(t0, machineWith(0.12, 100*gib, 1), usage); p != nil {
		t.Fatalf("12%% available is above the enter threshold: %+v", p)
	}
	p := tr.observe(t0.Add(15*time.Second), machineWith(0.08, 100*gib, 1), usage)
	if p == nil || p.Kind != protocol.PressureMemory || p.Severity != protocol.PressureWarning || !p.Since.Equal(t0.Add(15*time.Second)) {
		t.Fatalf("pressure = %+v, want a memory warning", p)
	}
	if len(p.Heaviest) != 3 || p.Heaviest[0].ID != "big" || p.Heaviest[1].ID != "mid" || p.Heaviest[2].ID != "small" {
		t.Fatalf("heaviest = %+v", p.Heaviest)
	}
	// Between the enter and exit thresholds the episode continues with its original start.
	p = tr.observe(t0.Add(30*time.Second), machineWith(0.13, 100*gib, 1), usage)
	if p == nil || !p.Since.Equal(t0.Add(15*time.Second)) {
		t.Fatalf("pressure inside the hysteresis band = %+v", p)
	}
	p = tr.observe(t0.Add(45*time.Second), machineWith(0.03, 100*gib, 1), usage)
	if p == nil || p.Severity != protocol.PressureSevere || p.SevereSince == nil || !p.SevereSince.Equal(t0.Add(45*time.Second)) {
		t.Fatalf("pressure = %+v, want severe since the third sample", p)
	}
	p = tr.observe(t0.Add(60*time.Second), machineWith(0.04, 100*gib, 1), usage)
	if p == nil || !p.SevereSince.Equal(t0.Add(45*time.Second)) {
		t.Fatalf("severeSince must stay while severe: %+v", p)
	}
	if p = tr.observe(t0.Add(75*time.Second), machineWith(0.20, 100*gib, 1), usage); p != nil {
		t.Fatalf("20%% available clears the episode: %+v", p)
	}
	p = tr.observe(t0.Add(90*time.Second), machineWith(0.05+0.04, 100*gib, 1), usage)
	if p == nil || !p.Since.Equal(t0.Add(90*time.Second)) {
		t.Fatalf("a new episode starts fresh: %+v", p)
	}
}

func TestPressureCPUNeedsConsecutiveSamples(t *testing.T) {
	tr := newPressureTracker(DefaultThresholds())
	t0 := time.Now()
	usage := []protocol.ResourceUsage{{Kind: protocol.ResourceKindSession, ID: "busy", CPUPercent: 350}, {Kind: protocol.ResourceKindSession, ID: "quiet", CPUPercent: 5}}
	if p := tr.observe(t0, machineWith(0.5, 100*gib, 8), usage); p != nil {
		t.Fatalf("one overloaded sample must not raise CPU pressure: %+v", p)
	}
	if p := tr.observe(t0.Add(time.Second), machineWith(0.5, 100*gib, 2), usage); p != nil {
		t.Fatalf("a normal sample resets the streak: %+v", p)
	}
	tr.observe(t0.Add(2*time.Second), machineWith(0.5, 100*gib, 8), usage)
	p := tr.observe(t0.Add(3*time.Second), machineWith(0.5, 100*gib, 8), usage)
	if p == nil || p.Kind != protocol.PressureCPU || p.Heaviest[0].ID != "busy" {
		t.Fatalf("pressure = %+v, want CPU pressure naming the busy session", p)
	}
	if p = tr.observe(t0.Add(4*time.Second), machineWith(0.5, 100*gib, 5), usage); p == nil {
		t.Fatal("load 1.25 per core is inside the hysteresis band")
	}
	if p = tr.observe(t0.Add(5*time.Second), machineWith(0.5, 100*gib, 3), usage); p != nil {
		t.Fatalf("load 0.75 per core clears CPU pressure: %+v", p)
	}
}

func TestPressureWindowsUsesBusyPercent(t *testing.T) {
	tr := newPressureTracker(DefaultThresholds())
	m := machineWith(0.5, 100*gib, 0)
	m.Load1 = nil
	busy := 97.0
	m.CPUBusyPercent = &busy
	tr.observe(time.Now(), m, nil)
	if p := tr.observe(time.Now(), m, nil); p == nil || p.Kind != protocol.PressureCPU {
		t.Fatalf("97%% busy twice = %+v, want CPU pressure", p)
	}
}

func TestPressurePicksOneNotice(t *testing.T) {
	tr := newPressureTracker(DefaultThresholds())
	t0 := time.Now()
	p := tr.observe(t0, machineWith(0.08, 3*gib, 1), nil)
	if p == nil || p.Kind != protocol.PressureDisk || len(p.Heaviest) != 0 {
		t.Fatalf("disk and memory warnings = %+v, want the disk notice without attribution", p)
	}
	p = tr.observe(t0.Add(time.Second), machineWith(0.02, 3*gib, 1), nil)
	if p == nil || p.Kind != protocol.PressureMemory || p.Severity != protocol.PressureSevere {
		t.Fatalf("severe memory beats a disk warning: %+v", p)
	}
	if p = tr.observe(t0.Add(2*time.Second), protocol.MachineStatus{Cores: 4}, nil); p != nil {
		t.Fatalf("a sample without readings clears every kind: %+v", p)
	}
}

func TestPressureObserveReturnsIndependentSnapshots(t *testing.T) {
	tr := newPressureTracker(DefaultThresholds())
	t0 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	usage := []protocol.ResourceUsage{
		{Kind: protocol.ResourceKindSession, ID: "big", MemoryBytes: 6 * gib},
		{Kind: protocol.ResourceKindTerminal, ID: "mid", MemoryBytes: 2 * gib},
	}
	p1 := tr.observe(t0, machineWith(0.02, 100*gib, 1), usage)
	if p1 == nil || len(p1.Heaviest) != 2 || p1.SevereSince == nil {
		t.Fatalf("p1 = %+v", p1)
	}
	p1.Heaviest[0].ID = "MUTATED"
	*p1.SevereSince = t0.Add(time.Hour)
	p2 := tr.observe(t0.Add(15*time.Second), machineWith(0.02, 100*gib, 1), usage)
	if p2 == nil || p2.Heaviest[0].ID != "big" || !p2.SevereSince.Equal(t0) {
		t.Fatalf("p2 affected by p1 mutation: %+v", p2)
	}
}
