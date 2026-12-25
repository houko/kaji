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

// swarmHost is a host that may take workers, with its live load and the workers this swarm already gave it.
type swarmHost struct {
	// id is the host's serverId, "" for this daemon.
	id     string
	name   string
	status protocol.MachineStatus
	// placed counts the workers placed there that its CPU and load readings may not show yet, and warming how many of them already are among its running sessions.
	placed, warming int
	// given counts the workers of this swarm placed there in this round.
	given int
	// cost is the share of a core one worker counts for, 0 for a whole one, and painters how many of the running sessions count for that little.
	cost     float64
	painters int
	// memory is what one worker needs there.
	memory uint64
	// projectID is the host's project for the repository.
	projectID string
	// skip says why the host takes no workers; empty when it does.
	skip string
}

// load is the share of the host's cores that are taken: the busiest of its CPU reading, its load average and one core for every running session, which may be waiting for its model now and compile a moment later, plus one core for every worker already placed there that they do not show. Painters count less, see cost.
func (h *swarmHost) load() float64 {
	cores := float64(max(h.status.Cores, 1))
	placed := float64(h.placed) * h.share()
	busy := float64(h.status.RunningSessions) - float64(min(h.painters, h.status.RunningSessions))*(1-h.share()) + float64(h.placed-h.warming)*h.share()
	if p := h.status.CPUBusyPercent; p != nil {
		busy = max(busy, *p/100*cores+placed)
	}
	if l := h.status.Load1; l != nil {
		busy = max(busy, *l+placed)
	}
	return busy / cores
}

func (h *swarmHost) share() float64 { return cmp.Or(h.cost, 1) }

// isFull reports whether one more worker does not fit without formatting a reason string.
func (h *swarmHost) isFull() bool {
	if m := h.status.MemoryAvailable; m != nil && *m < uint64(h.placed+1)*cmp.Or(h.memory, swarmWorkerMemory) {
		return true
	}
	if d, ok := h.status.LowestDiskFree(); ok && d.Free < swarmMinDisk {
		return true
	}
	return false
}

// full says why one more worker does not fit, "" when it does.
func (h *swarmHost) full() string {
	if m := h.status.MemoryAvailable; m != nil && *m < uint64(h.placed+1)*cmp.Or(h.memory, swarmWorkerMemory) {
		return fmt.Sprintf("low memory (%.1f GB available)", float64(*m)/(1<<30))
	}
	if d, ok := h.status.LowestDiskFree(); ok && d.Free < swarmMinDisk {
		return fmt.Sprintf("low disk space (%.1f GB free on %s)", float64(d.Free)/(1<<30), d.Path)
	}
	return ""
}

// room reports whether one more worker fits and leaves the host at or below maxLoad.
func (h *swarmHost) room(maxLoad float64) bool {
	return h.skip == "" && !h.isFull() && h.load()+h.share()/float64(max(h.status.Cores, 1)) <= maxLoad+1e-9
}

// placeWithRoom is placeWorker among the hosts with room for one more worker; nil when none has any.
func placeWithRoom(hosts []*swarmHost, maxLoad float64) *swarmHost {
	var best *swarmHost
	var bestLoad float64
	for _, h := range hosts {
		if h.skip != "" || h.isFull() {
			continue
		}
		load := h.load()
		if load+h.share()/float64(max(h.status.Cores, 1)) > maxLoad+1e-9 {
			continue
		}
		if best == nil || load < bestLoad {
			best, bestLoad = h, load
		}
	}
	if best != nil {
		best.placed++
	}
	return best
}

// placeWorker gives one worker to the host with the lowest load after the workers already placed, preferring hosts with room for it; ties go to the earlier host, which is this one first. It returns nil when no host takes workers.
func placeWorker(hosts []*swarmHost) *swarmHost {
	var best *swarmHost
	var bestFull bool
	var bestLoad float64
	for _, h := range hosts {
		if h.skip != "" {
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
		best.placed++
	}
	return best
}
