//go:build unix && !ios && !android

package server_test

import (
	"context"
	"encoding/json"
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/resources"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestResourcesSnapshotAttributesTerminalAndEndsIt(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := cl.ResourcesSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var term *protocol.ResourceUsage
	for i, u := range snap.Usage {
		if u.Kind == protocol.ResourceKindTerminal && u.ID == info.ID {
			term = &snap.Usage[i]
		}
	}
	if term == nil {
		t.Fatalf("snapshot usage = %+v, want the terminal", snap.Usage)
	}
	if term.PID <= 0 || term.Processes < 1 || term.MemoryBytes == 0 {
		t.Fatalf("terminal usage = %+v, want its shell's process tree", term)
	}
	if snap.Machine.Cores != runtime.NumCPU() {
		t.Fatalf("machine cores = %d", snap.Machine.Cores)
	}

	stale := *term
	stale.PID++
	if err := cl.EndResource(ctx, stale); err == nil {
		t.Fatal("ending with a PID the terminal does not run must be refused")
	}
	if err := cl.EndResource(ctx, *term); err != nil {
		t.Fatal(err)
	}
	list, err := cl.ListTerminals(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, ti := range list {
		if ti.ID == info.ID {
			t.Fatalf("terminal %s still listed after End", info.ID)
		}
	}
}

func TestMachineStatusAndUnsupportedPeers(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	st, err := cl.MachineStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Cores != runtime.NumCPU() || st.CollectedAt.IsZero() {
		t.Fatalf("machine status = %+v", st)
	}
	if st.MemoryTotal == nil || st.MemoryAvailable == nil || *st.MemoryAvailable > *st.MemoryTotal {
		t.Fatalf("memory = %v / %v, want both read", st.MemoryAvailable, st.MemoryTotal)
	}
	if st.Load1 == nil {
		t.Fatal("unix hosts report a load average")
	}
	if len(st.Disks) == 0 || st.Disks[0].Role != protocol.DiskRoleHome || st.Disks[0].Total == 0 {
		t.Fatalf("disks = %+v, want the home volume first", st.Disks)
	}

	// An older daemon answers a request type it does not know this way; clients show "needs update".
	err = cl.Call(ctx, "machine.status.next.request", nil, nil)
	if !protocol.IsUnsupportedRPCError(err) {
		t.Fatalf("unknown request error = %v, want it recognized as unsupported", err)
	}
}

func TestHostPressureEventFollowsSetting(t *testing.T) {
	// Every machine has less than 101% of its memory available, so this threshold always enters memory pressure.
	th := resources.DefaultThresholds()
	th.MemoryEnter, th.MemoryExit = 1.01, 2
	// A busy or nearly full test host would otherwise raise load, CPU or disk pressure, which outranks memory once severe, so those kinds are made unreachable.
	th.LoadEnter, th.LoadSevere = math.Inf(1), math.Inf(1)
	th.CPUEnter, th.CPUSevere = math.Inf(1), math.Inf(1)
	th.DiskEnter, th.DiskSevere = 0, 0
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", ResourceSampleInterval: 100 * time.Millisecond, ResourceThresholds: &th})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	events := make(chan protocol.HostPressureEvent, 64)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type != protocol.MsgHostPressureEvent {
				return
			}
			var ev protocol.HostPressureEvent
			if json.Unmarshal(sm.Data, &ev) == nil {
				events <- ev
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	waitEvent := func(want func(protocol.HostPressureEvent) bool) protocol.HostPressureEvent {
		t.Helper()
		for {
			select {
			case ev := <-events:
				if want(ev) {
					return ev
				}
			case <-ctx.Done():
				t.Fatal("timed out waiting for host.pressure")
			}
		}
	}
	ev := waitEvent(func(ev protocol.HostPressureEvent) bool { return ev.Pressure != nil })
	if ev.Pressure.Kind != protocol.PressureMemory || ev.Pressure.Since.IsZero() {
		t.Fatalf("pressure = %+v, want memory", ev.Pressure)
	}
	snap, err := cl.ResourcesSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Pressure == nil || snap.Pressure.Kind != protocol.PressureMemory {
		t.Fatalf("snapshot pressure = %+v", snap.Pressure)
	}

	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.HostPressureWarnings {
		t.Fatal("host pressure warnings are on by default")
	}
	cfg.HostPressureWarnings = false
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	waitEvent(func(ev protocol.HostPressureEvent) bool { return ev.Pressure == nil })
	if snap, err = cl.ResourcesSnapshot(ctx); err != nil || snap.Pressure != nil {
		t.Fatalf("snapshot after disabling = %+v, %v", snap.Pressure, err)
	}
}
