//go:build !js

package mcp

import (
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// swarmWorkerMemory is what one worker is expected to need: its harness and the builds and tests it runs.
	swarmWorkerMemory = 1 << 30
	// swarmMinDisk is the free disk space below which a host gets no more worktrees.
	swarmMinDisk = 2 << 30
)

// swarmHost is a host that may take workers, with its live load and the workers this swarm already gave it.
type swarmHost struct {
	// id is the host's serverId, "" for this daemon.
	id     string
	name   string
	status protocol.MachineStatus
	placed int
	// projectID is the host's project for the repository.
	projectID string
	// skip says why the host takes no workers; empty when it does.
	skip string
}

// load is the share of the host's cores that are taken: the busiest of its CPU reading, its load average and one core for every running agent, which may be waiting for its model now and compile a moment later, plus one core for every worker already placed there.
func (h *swarmHost) load() float64 {
	cores := float64(max(h.status.Cores, 1))
	busy := float64(h.status.RunningAgents)
	if p := h.status.CPUBusyPercent; p != nil {
		busy = max(busy, *p/100*cores)
	}
	if l := h.status.Load1; l != nil {
		busy = max(busy, *l)
	}
	return (busy + float64(h.placed)) / cores
}

// full says why one more worker does not fit, "" when it does.
func (h *swarmHost) full() string {
	if m := h.status.MemoryAvailable; m != nil && *m < uint64(h.placed+1)*swarmWorkerMemory {
		return fmt.Sprintf("low memory (%.1f GB available)", float64(*m)/(1<<30))
	}
	if d, ok := h.status.LowestDiskFree(); ok && d.Free < swarmMinDisk {
		return fmt.Sprintf("low disk space (%.1f GB free on %s)", float64(d.Free)/(1<<30), d.Path)
	}
	return ""
}

// placeWorker gives one worker to the host with the lowest load after the workers already placed, preferring hosts with room for it; ties go to the earlier host, which is this one first. It returns nil when no host takes workers.
func placeWorker(hosts []*swarmHost) *swarmHost {
	var best *swarmHost
	for _, h := range hosts {
		if h.skip != "" {
			continue
		}
		switch {
		case best == nil,
			best.full() != "" && h.full() == "",
			(best.full() == "") == (h.full() == "") && h.load() < best.load():
			best = h
		}
	}
	if best != nil {
		best.placed++
	}
	return best
}
