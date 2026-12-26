//go:build !js

package mcp

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func machine(cores int, cpu, load float64, sessions int, memGB uint64) protocol.MachineStatus {
	mem := memGB << 30
	return protocol.MachineStatus{Cores: cores, CPUBusyPercent: &cpu, Load1: &load, RunningSessions: sessions, MemoryAvailable: &mem}
}

func TestPlaceWorkerFollowsLoad(t *testing.T) {
	place := func(n int, hosts ...*swarmHost) string {
		var got []string
		for range n {
			h := placeWorker(hosts)
			if h == nil {
				return "none"
			}
			got = append(got, h.name)
		}
		return strings.Join(got, " ")
	}
	host := func(name string, st protocol.MachineStatus) *swarmHost { return &swarmHost{name: name, status: st} }
	skipped := &swarmHost{name: "off", skip: "not connected"}

	for name, c := range map[string]struct{ got, want string }{
		"the idle host takes work until it is as loaded":   {place(4, host("busy", machine(4, 75, 1, 0, 32)), host("idle", machine(4, 0, 0, 0, 32))), "idle idle idle busy"},
		"the load average counts when the CPU is quiet":    {place(1, host("queued", machine(4, 5, 8, 0, 32)), host("calm", machine(4, 50, 2, 0, 32))), "calm"},
		"running sessions count although they are waiting": {place(1, host("sessions", machine(8, 0, 0, 6, 32)), host("calm", machine(8, 25, 2, 0, 32))), "calm"},
		"bigger hosts take more":                           {place(3, host("small", machine(2, 0, 0, 0, 32)), host("big", machine(16, 0, 0, 0, 32))), "small big big"},
		"ties stay here":                                   {place(1, host("local", machine(8, 0, 0, 0, 32)), host("far", machine(8, 0, 0, 0, 32))), "local"},
		"memory runs out after two":                        {place(3, host("busy", machine(8, 90, 7, 0, 32)), host("tight", machine(8, 0, 0, 0, 2))), "tight tight busy"},
		"without room anywhere the least loaded has it":    {place(1, host("a", machine(8, 90, 7, 0, 0)), host("b", machine(8, 0, 0, 0, 0))), "b"},
		"a skipped host takes nothing":                     {place(1, skipped), "none"},
	} {
		if c.got != c.want {
			t.Errorf("%s: placed on %q, want %q", name, c.got, c.want)
		}
	}
	full := host("disk", protocol.MachineStatus{Cores: 4, Disks: []protocol.DiskStatus{{Path: "/", Free: 1 << 30, Total: 100 << 30}}})
	if !strings.Contains(full.full(), "disk") {
		t.Errorf("a host with a full disk has room: %q", full.full())
	}
}

func TestPlaceWithRoomStopsAtTheCap(t *testing.T) {
	quiet := &swarmHost{name: "quiet", status: machine(8, 25, 0, 0, 32)}
	busy := &swarmHost{name: "busy", status: machine(8, 80, 0, 0, 32)}
	tight := &swarmHost{name: "tight", status: machine(8, 0, 0, 0, 1)}
	var got []string
	for h := placeWithRoom([]*swarmHost{quiet, busy, tight}, .75); h != nil; h = placeWithRoom([]*swarmHost{quiet, busy, tight}, .75) {
		got = append(got, h.name)
	}
	// 2 of 8 cores are busy and 6 may be; the tight host has memory for one worker.
	if want := "tight quiet quiet quiet quiet"; strings.Join(got, " ") != want {
		t.Fatalf("placed on %q, want %q", got, want)
	}
}

func TestRequestsTakeTheirRoom(t *testing.T) {
	place := func(h *swarmHost, q protocol.WorkRequests, canvas bool) (n int) {
		h.need = workerRoom(q, canvas)
		for placeWithRoom([]*swarmHost{h}, 1) != nil {
			n++
		}
		return n
	}
	fresh := func(memGB uint64) *swarmHost { return &swarmHost{name: "h", status: machine(8, 0, 0, 0, memGB)} }
	for name, c := range map[string]struct{ got, want int }{
		"one core and one GB by default":       {place(fresh(64), protocol.WorkRequests{}, false), 8},
		"cores":                                {place(fresh(64), protocol.WorkRequests{CPU: 3}, false), 2},
		"less than a core":                     {place(fresh(64), protocol.WorkRequests{CPU: .5}, false), 16},
		"memory":                               {place(fresh(10), protocol.WorkRequests{MemoryGB: 4}, false), 2},
		"painters need little":                 {place(fresh(2), protocol.WorkRequests{}, true), 4},
		"more than the host has never fits":    {place(fresh(64), protocol.WorkRequests{CPU: 9}, false), 0},
		"a painter may ask for more, like all": {place(fresh(64), protocol.WorkRequests{CPU: 4}, true), 2},
		"what one task leaves is for a smaller": {func() int {
			h := fresh(64)
			place(h, protocol.WorkRequests{CPU: 5}, false)
			return place(h, protocol.WorkRequests{}, false)
		}(), 3},
	} {
		if c.got != c.want {
			t.Errorf("%s: %d workers, want %d", name, c.got, c.want)
		}
	}

	// A worker that asked for four cores and waits for its model keeps them.
	h := &swarmHost{status: machine(8, 0, 0, 1, 64), extra: 3}
	if got := h.load(); got != .5 {
		t.Errorf("load with a large idle worker: %v", got)
	}
	// Once it is gone, its room is free, whether the readings showed it or not.
	if got := h.without(room{4, 1 << 30}, false, false).load(); got != 0 {
		t.Errorf("load after it left: %v", got)
	}
	h = &swarmHost{status: machine(8, 50, 4, 1, 64), extra: 3}
	if got := h.without(room{4, 1 << 30}, false, false); got.load() != 0 || *got.status.MemoryAvailable != 65<<30 || *h.status.CPUBusyPercent != 50 {
		t.Errorf("after a busy worker left: %+v", got)
	}
	warm := room{4, 1 << 30}
	h = &swarmHost{status: machine(8, 0, 0, 1, 64), extra: 3, placed: warm, warming: warm}
	if got := h.without(warm, false, true); got.load() != 0 || got.placed != (room{}) {
		t.Errorf("after a warming worker left: %+v", got)
	}
}
