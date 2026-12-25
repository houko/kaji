//go:build !js

// Package placement measures how busy this machine is against its caps, and picks the least loaded of several hosts for new work.
package placement

import (
	"math"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// cpuSmoothing is the time constant of the CPU reading: a burst of a few seconds must not turn work away.
	cpuSmoothing = 10 * time.Second
	// cpuMaxGap is how old the previous CPU reading may be to still count.
	cpuMaxGap = time.Minute
	// reopenPercent is how far CPU or memory must fall below its cap before a machine that reached it accepts work again.
	reopenPercent = 10
	// reopenDisk is the same for the free disk space, as a factor of the minimum.
	reopenDisk = 1.2
	// reservationTTL ends a reservation nobody used, for example because the host that asked for it went away.
	reservationTTL = 2 * time.Minute
)

// Reading is what the daemon knows about its machine and its work now. Nil values are unknown and do not limit anything.
type Reading struct {
	Cores         int
	CPUPercent    *float64
	MemoryTotal   uint64
	MemoryPercent *float64
	DiskFree      *uint64

	Running, Workers, Queued int
	Draining                 bool
}

// Gauge turns readings into the load of this machine and keeps the reservations of work that is about to start.
type Gauge struct {
	now func() time.Time

	mu    sync.Mutex
	cpu   float64
	cpuAt time.Time
	// closed holds the caps that were reached and are not clear yet.
	closed   map[string]bool
	reserved map[string]time.Time
}

func NewGauge() *Gauge {
	return &Gauge{now: time.Now, closed: map[string]bool{}, reserved: map[string]time.Time{}}
}

// Load is the machine's load for reading r under the caps cfg.
func (g *Gauge) Load(r Reading, cfg protocol.PlacementConfig) protocol.HostLoad {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.loadLocked(r, cfg)
}

// Reserve keeps room for one session if the machine accepts work. The ID is empty when it does not.
func (g *Gauge) Reserve(r Reading, cfg protocol.PlacementConfig) (id string, load protocol.HostLoad) {
	g.mu.Lock()
	defer g.mu.Unlock()
	load = g.loadLocked(r, cfg)
	if !load.Accepting {
		return "", load
	}
	id = uuid.NewString()
	g.reserved[id] = g.now()
	return id, g.loadLocked(r, cfg)
}

// Release ends a reservation, because its session runs now or never will.
func (g *Gauge) Release(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.reserved, id)
}

func (g *Gauge) loadLocked(r Reading, cfg protocol.PlacementConfig) protocol.HostLoad {
	now := g.now()
	for id, at := range g.reserved {
		if now.Sub(at) > reservationTTL {
			delete(g.reserved, id)
		}
	}
	caps := cfg.Effective(r.Cores, r.MemoryTotal)
	l := protocol.HostLoad{Cores: r.Cores, MemoryPercent: r.MemoryPercent, DiskFree: r.DiskFree, Running: r.Running, Reserved: len(g.reserved), Workers: r.Workers, Queued: r.Queued, Caps: caps, CollectedAt: now.UTC()}
	if r.CPUPercent != nil {
		v := g.smoothCPU(*r.CPUPercent, now)
		l.CPUPercent = &v
	}

	// Queued work counts for the order of hosts, as it runs here next, but not as a session that runs.
	l.Score = float64(l.Running+l.Reserved+l.Queued) / float64(caps.MaxSessions)
	percent := func(reason string, v *float64, limit int) bool {
		if v == nil {
			delete(g.closed, reason)
			return false
		}
		l.Score = max(l.Score, *v/float64(limit))
		return g.close(reason, *v >= float64(limit), *v <= float64(limit-reopenPercent))
	}
	cpu := percent(protocol.PlacementCPU, l.CPUPercent, caps.MaxCPUPercent)
	memory := percent(protocol.PlacementMemory, l.MemoryPercent, caps.MaxMemoryPercent)
	disk := false
	if l.DiskFree != nil {
		least := float64(caps.MinFreeDiskGB) * (1 << 30)
		disk = g.close(protocol.PlacementDisk, float64(*l.DiskFree) < least, float64(*l.DiskFree) >= least*reopenDisk)
	}
	switch {
	case caps.Disabled:
		l.Reason = protocol.PlacementOff
	case r.Draining:
		l.Reason = protocol.PlacementDraining
	case disk:
		l.Reason = protocol.PlacementDisk
	case memory:
		l.Reason = protocol.PlacementMemory
	case cpu:
		l.Reason = protocol.PlacementCPU
	case l.Running+l.Reserved >= caps.MaxSessions:
		l.Reason = protocol.PlacementSessions
	}
	l.Accepting = l.Reason == ""
	return l
}

// close remembers that a cap was reached until it is clear again, and reports whether it holds work back.
func (g *Gauge) close(reason string, reached, clear bool) bool {
	switch {
	case reached:
		g.closed[reason] = true
	case clear:
		delete(g.closed, reason)
	}
	return g.closed[reason]
}

func (g *Gauge) smoothCPU(v float64, now time.Time) float64 {
	gap := now.Sub(g.cpuAt)
	if g.cpuAt.IsZero() || gap > cpuMaxGap {
		g.cpu = v
	} else if gap > 0 {
		g.cpu += (v - g.cpu) * (1 - math.Exp(-float64(gap)/float64(cpuSmoothing)))
	}
	g.cpuAt = now
	return g.cpu
}
