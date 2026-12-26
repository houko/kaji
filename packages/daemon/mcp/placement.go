//go:build !js

package mcp

import (
	"cmp"
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// swarmWorkerMemory is what one worker is expected to need: its harness and the builds and tests it runs.
	swarmWorkerMemory = 1 << 30
	// swarmPainterMemory is the same for a worker that only paints: its harness.
	swarmPainterMemory = 512 << 20
	// swarmMinDisk is the free disk space below which a host gets no more worktrees.
	swarmMinDisk = 2 << 30
)

// painterShare is the part of a core a worker that only paints counts for: it waits for its model and its pointer most of the time.
const painterShare = .25

// room is what workers take of a host: cores and bytes of memory.
type room struct{ cpu, memory float64 }

func (r room) plus(o room) room  { return room{r.cpu + o.cpu, r.memory + o.memory} }
func (r room) minus(o room) room { return room{max(r.cpu-o.cpu, 0), max(r.memory-o.memory, 0)} }

// workerRoom is what a worker with these requests counts for.
func workerRoom(q protocol.WorkRequests, canvas bool) room {
	def := room{1, swarmWorkerMemory}
	if canvas {
		def = room{painterShare, swarmPainterMemory}
	}
	return room{cmp.Or(q.CPU, def.cpu), cmp.Or(q.MemoryGB*(1<<30), def.memory)}
}

// swarmHost is a host that may take workers, with its live load and the workers this swarm already gave it.
type swarmHost struct {
	// id is the host's serverId, "" for this daemon.
	id     string
	name   string
	status protocol.MachineStatus
	labels map[string]string
	taints []string
	// placed is the room of the workers placed there that its CPU and load readings may not show yet, and warming the part of those that already are among its running sessions.
	placed, warming room
	// extra is what the workers among its running sessions asked for beyond the share of a core each session counts for; it is negative when they asked for less.
	extra float64
	// painters is how many of the running sessions count for painterShare only.
	painters int
	// given counts the workers of this swarm placed there in this round.
	given int
	// need is what the task at hand asks for, the default when it is zero, and unfit why the host may not take it. See swarmRound.consider.
	need  room
	unfit string
	// projectID is the host's project for the repository.
	projectID string
	// skip says why the host takes no workers; empty when it does. down is the same without the failures of this swarm, which do not concern a worker that is there already, and offline means that it is not connected.
	skip, down string
	offline    bool
	// closed says why its user does not want work placed there, which a task that names the host may do all the same.
	closed string
}

// load is the share of the host's cores that are taken: the busiest of its CPU reading, its load average and one core for every running session, which may be waiting for its model now and compile a moment later, plus the cores of every worker already placed there that they do not show. A worker counts for what its task asked for.
func (h *swarmHost) load() float64 {
	cores := float64(max(h.status.Cores, 1))
	sessions := float64(h.status.RunningSessions) - float64(min(h.painters, h.status.RunningSessions))*(1-painterShare)
	busy := max(sessions+h.extra, 0) + h.placed.cpu - h.warming.cpu
	if p := h.status.CPUBusyPercent; p != nil {
		busy = max(busy, *p/100*cores+h.placed.cpu)
	}
	if l := h.status.Load1; l != nil {
		busy = max(busy, *l+h.placed.cpu)
	}
	return busy / cores
}

func (h *swarmHost) wants() room {
	return room{cmp.Or(h.need.cpu, 1), cmp.Or(h.need.memory, swarmWorkerMemory)}
}

// take gives the host the worker of the task at hand.
func (h *swarmHost) take() { h.placed = h.placed.plus(h.wants()) }

// without returns the host as it would be once a worker there stopped. warm means that the worker does not show in the readings yet.
func (h *swarmHost) without(w room, canvas, warm bool) *swarmHost {
	c := *h
	share := 1.
	if canvas {
		share, c.painters = painterShare, max(c.painters-1, 0)
	}
	c.status.RunningSessions = max(c.status.RunningSessions-1, 0)
	c.extra -= w.cpu - share
	if warm {
		c.placed, c.warming = c.placed.minus(w), c.warming.minus(w)
		return &c
	}
	if p := c.status.CPUBusyPercent; p != nil {
		c.status.CPUBusyPercent = new(max(*p-100*w.cpu/float64(max(c.status.Cores, 1)), 0))
	}
	if l := c.status.Load1; l != nil {
		c.status.Load1 = new(max(*l-w.cpu, 0))
	}
	if m := c.status.MemoryAvailable; m != nil {
		c.status.MemoryAvailable = new(*m + uint64(w.memory))
	}
	return &c
}

func (h *swarmHost) lowMemory() bool {
	m := h.status.MemoryAvailable
	return m != nil && float64(*m) < h.placed.memory+h.wants().memory
}

// isFull reports whether one more worker does not fit without formatting a reason string.
func (h *swarmHost) isFull() bool {
	if h.lowMemory() {
		return true
	}
	if d, ok := h.status.LowestDiskFree(); ok && d.Free < swarmMinDisk {
		return true
	}
	return false
}

// full says why one more worker does not fit, "" when it does.
func (h *swarmHost) full() string {
	if h.lowMemory() {
		return fmt.Sprintf("low memory (%.1f GB available)", float64(*h.status.MemoryAvailable)/(1<<30))
	}
	if d, ok := h.status.LowestDiskFree(); ok && d.Free < swarmMinDisk {
		return fmt.Sprintf("low disk space (%.1f GB free on %s)", float64(d.Free)/(1<<30), d.Path)
	}
	return ""
}

// usable reports whether the host may take the task at hand, with or without room for it.
func (h *swarmHost) usable() bool { return h.skip == "" && h.unfit == "" }

// room reports whether one more worker fits and leaves the host at or below maxLoad.
func (h *swarmHost) room(maxLoad float64) bool {
	return h.usable() && !h.isFull() && h.load()+h.wants().cpu/float64(max(h.status.Cores, 1)) <= maxLoad+1e-9
}

// placeWithRoom is placeWorker among the hosts with room for one more worker; nil when none has any.
func placeWithRoom(hosts []*swarmHost, maxLoad float64) *swarmHost {
	var best *swarmHost
	var bestLoad float64
	for _, h := range hosts {
		if !h.usable() || h.isFull() {
			continue
		}
		load := h.load()
		if load+h.wants().cpu/float64(max(h.status.Cores, 1)) > maxLoad+1e-9 {
			continue
		}
		if best == nil || load < bestLoad {
			best, bestLoad = h, load
		}
	}
	if best != nil {
		best.take()
	}
	return best
}

// placeWorker gives one worker to the host with the lowest load after the workers already placed, preferring hosts with room for it; ties go to the earlier host, which is this one first. It returns nil when no host takes workers.
func placeWorker(hosts []*swarmHost) *swarmHost {
	var best *swarmHost
	var bestFull bool
	var bestLoad float64
	for _, h := range hosts {
		if !h.usable() {
			continue
		}
		full := h.isFull()
		load := h.load()
		switch {
		case best == nil,
			bestFull && !full,
			bestFull == full && load < bestLoad:
			best, bestFull, bestLoad = h, full, load
		}
	}
	if best != nil {
		best.take()
	}
	return best
}
