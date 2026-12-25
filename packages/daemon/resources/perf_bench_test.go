//go:build !js

package resources

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeSyntheticProcs(n, numOwners int) ([]procInfo, []Owner, time.Time) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	procs := make([]procInfo, 0, n)
	procs = append(procs, procInfo{PID: 1, PPID: 0, RSS: 16 << 20, CPUTime: 100 * time.Second, Elapsed: 48 * time.Hour})
	for i := 2; i <= n; i++ {
		ppid := 1
		if i > numOwners+10 {
			// Distribute children across earlier processes to form realistic multi-level trees.
			ppid = 2 + (i % (i / 2))
		}
		procs = append(procs, procInfo{
			PID:     i,
			PPID:    ppid,
			RSS:     uint64((i%64)+1) << 20,
			CPUTime: time.Duration(i%1000) * time.Millisecond,
			Elapsed: time.Duration(n-i+10) * time.Second,
		})
	}
	owners := make([]Owner, 0, numOwners)
	for i := range numOwners {
		pid := 2 + i
		owners = append(owners, Owner{
			Kind:        protocol.ResourceKindSession,
			ID:          fmt.Sprintf("session-%d", i),
			Name:        fmt.Sprintf("Session %d", i),
			WorkspaceID: fmt.Sprintf("ws-%d", i%5),
			PID:         pid,
			StartedAt:   now.Add(-procs[pid-1].Elapsed),
		})
	}
	return procs, owners, now
}

func BenchmarkAttribute_500Procs(b *testing.B) {
	procs, owners, now := makeSyntheticProcs(500, 15)
	cpuFn := func(p procInfo) float64 { return float64(p.CPUTime) / float64(p.Elapsed) * 100 }
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res := attribute(procs, owners, now, cpuFn)
		if len(res.usage) == 0 {
			b.Fatal("empty usage")
		}
	}
}

func BenchmarkAttribute_2000Procs(b *testing.B) {
	procs, owners, now := makeSyntheticProcs(2000, 30)
	cpuFn := func(p procInfo) float64 { return float64(p.CPUTime) / float64(p.Elapsed) * 100 }
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res := attribute(procs, owners, now, cpuFn)
		if len(res.usage) == 0 {
			b.Fatal("empty usage")
		}
	}
}

func BenchmarkHostListProcesses(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		procs, err := hostProvider{}.processes(ctx)
		if err != nil || len(procs) == 0 {
			b.Fatalf("processes failed: %d, %v", len(procs), err)
		}
	}
}

func BenchmarkMonitorUsage_HostWithOwners(b *testing.B) {
	ctx := context.Background()
	owners := []Owner{
		{Kind: protocol.ResourceKindSession, ID: "self", Name: "test", PID: os.Getpid()},
		{Kind: protocol.ResourceKindTerminal, ID: "parent", Name: "parent", PID: os.Getppid()},
	}
	m := New(Sources{Owners: func() []Owner { return owners }}, Options{})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		u, err := m.Usage(ctx)
		if err != nil || len(u) == 0 {
			b.Fatalf("Usage failed: %d, %v", len(u), err)
		}
	}
}

func BenchmarkMonitorUsage_HostIdle(b *testing.B) {
	ctx := context.Background()
	m := New(Sources{Owners: func() []Owner { return nil }}, Options{})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := m.Usage(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReadPower_Host(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = readPower(ctx)
	}
}

func BenchmarkParseIoregIdleSeconds(b *testing.B) {
	// Realistic ~25KB ioreg -c IOHIDSystem -d 4 output
	var sb strings.Builder
	sb.WriteString("+-o Root  <class IORegistryEntry>\n")
	for range 200 {
		sb.WriteString("    |     \"HIDPointerAcceleration\" = 45056\n")
		sb.WriteString("    |     \"HIDParameters\" = {\"HIDClickTime\"=500000000,\"HIDKeyRepeat\"=33333333}\n")
	}
	sb.WriteString("    |     \"HIDIdleTime\" = 123456789012\n")
	for range 300 {
		sb.WriteString("    |     \"IOPropertyMatch\" = {\"ProductID\"=1234,\"VendorID\"=1452}\n")
	}
	sample := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		sec, ok := parseIoregIdleSeconds(sample)
		if !ok || sec != 123 {
			b.Fatalf("got %d %v", sec, ok)
		}
	}
}

func BenchmarkPressureObserve(b *testing.B) {
	tr := newPressureTracker(DefaultThresholds())
	total := uint64(32 << 30)
	avail := uint64(1 << 30) // triggers memory pressure
	load1 := 4.0
	m := protocol.MachineStatus{
		Cores:           8,
		MemoryTotal:     &total,
		MemoryAvailable: &avail,
		Load1:           &load1,
	}
	usage := make([]protocol.ResourceUsage, 50)
	for i := range usage {
		usage[i] = protocol.ResourceUsage{
			Kind:        protocol.ResourceKindSession,
			ID:          fmt.Sprintf("a-%d", i),
			MemoryBytes: uint64((50-i)*100) << 20,
			CPUPercent:  float64(i * 3),
		}
	}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p := tr.observe(now, m, usage)
		if p == nil || len(p.Heaviest) != heaviestLimit {
			b.Fatalf("unexpected pressure: %+v", p)
		}
	}
}

func TestListProcessesForOwnersMatchesFull(t *testing.T) {
	ctx := context.Background()
	owners := []Owner{
		{Kind: protocol.ResourceKindSession, ID: "self", PID: os.Getpid()},
		{Kind: protocol.ResourceKindScript, ID: "gone", PID: 99999999},
	}
	targeted, err := hostProvider{}.processesForOwners(ctx, owners)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	res := attribute(targeted, owners, now, func(p procInfo) float64 { return 0 })
	if len(res.usage) != 1 || res.usage[0].ID != "self" || res.usage[0].MemoryBytes == 0 {
		t.Fatalf("unexpected targeted usage: %+v", res.usage)
	}
	if len(res.gone) != 1 || res.gone[0].ID != "gone" {
		t.Fatalf("unexpected gone: %+v", res.gone)
	}
	onBatt, okBatt := readOnBattery(ctx)
	_ = onBatt
	if !okBatt {
		t.Log("battery status unknown on this host")
	}
	if idle, okIdle := readIdleSeconds(ctx); okIdle && idle < 0 {
		t.Fatalf("negative idle seconds: %d", idle)
	}
}
