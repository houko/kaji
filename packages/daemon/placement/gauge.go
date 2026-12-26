//go:build !js

// Package placement measures how busy this machine is against its caps, and picks the least loaded of several hosts for new work.
package placement

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
	"math"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// cpuSmoothing is the time constant of the CPU reading: a burst, such as a short build or test run, must not turn work away.
	cpuSmoothing = 20 * time.Second
	// cpuMaxGap is how old the previous CPU reading may be to still count.
	cpuMaxGap = time.Minute
	// reopenPercent is how far CPU or memory must fall below its cap before a machine that reached it accepts work again.
	reopenPercent = 10
	// reopenShare takes the place of reopenPercent for a cap so low that nothing is that far below it.
	reopenShare = 0.5
	// reopenDisk is the same for the free disk space, as a factor of the minimum.
	reopenDisk = 1.2
	// reservationTTL ends a reservation nobody used, for example because the host that asked for it went away.
	reservationTTL = 2 * time.Minute
)

// Reading is what the daemon knows about its machine and its work now. Nil values are unknown and do not limit anything.
type Reading struct {
	Cores         int
	CPUPercent    *float64
	Load1         *float64
	MemoryTotal   uint64
	MemoryPercent *float64
	DiskFree      *uint64

	Running, Workers, Queued int
	Draining                 bool
	// NoAgents means that no provider is ready, and NoGit that git is missing. Sessions can start with neither.
	NoAgents, NoGit bool
}

type gaugeReservation struct {
	id string
	at time.Time
}

// Gauge turns readings into the load of this machine and keeps the reservations of work that is about to start.
type Gauge struct {
	now func() time.Time

	mu           sync.Mutex
	cpu          float64
	cpuAt        time.Time
	lastCPUGap   time.Duration
	lastCPUAlpha float64
	// closed* tracks which caps were reached and are not clear yet.
	closedCPU    bool
	closedMemory bool
	closedDisk   bool
	// Small reservation counts stay inline without map hashing/allocation; >8 spill to reserved.
	inlineRes [8]gaugeReservation
	inlineN   int
	reserved  map[string]time.Time
	// earliest is a lower bound on timestamps currently in reserved.
	earliest time.Time
	// resPrefix and resSeq generate unique reservation IDs without per-call CSPRNG reads.
	resPrefix [17]byte
	resInit   bool
	resSeq    uint64
	// labels and taints are what every load reports. They are built again only when the config has other ones, and never changed afterwards, as the loads that were handed out share them.
	labels, configured map[string]string
	taints             []string
}

func NewGauge() *Gauge {
	return &Gauge{now: time.Now}
}

func (g *Gauge) nextReservationIDLocked() string {
	if !g.resInit {
		var raw [8]byte
		_, _ = rand.Read(raw[:])
		hex.Encode(g.resPrefix[:16], raw[:])
		g.resPrefix[16] = '-'
		g.resInit = true
	}
	g.resSeq++
	var buf [37]byte
	copy(buf[:17], g.resPrefix[:])
	out := strconv.AppendUint(buf[:17], g.resSeq, 10)
	return string(out)
}

// Load is the machine's load for reading r under the caps cfg.
func (g *Gauge) Load(r Reading, cfg protocol.PlacementConfig) protocol.HostLoad {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.loadLocked(r, cfg, g.now())
}

func (g *Gauge) reservedCountLocked() int {
	if g.reserved != nil {
		return len(g.reserved)
	}
	return g.inlineN
}

// Reserve keeps room for one session if the machine accepts work. The ID is empty when it does not.
func (g *Gauge) Reserve(r Reading, cfg protocol.PlacementConfig) (id string, load protocol.HostLoad) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	load = g.loadLocked(r, cfg, now)
	if !load.Accepting {
		return "", load
	}
	id = g.nextReservationIDLocked()
	if g.reserved != nil {
		g.reserved[id] = now
	} else if g.inlineN < len(g.inlineRes) {
		g.inlineRes[g.inlineN] = gaugeReservation{id: id, at: now}
		g.inlineN++
	} else {
		g.reserved = make(map[string]time.Time, 16)
		for i := 0; i < g.inlineN; i++ {
			g.reserved[g.inlineRes[i].id] = g.inlineRes[i].at
			g.inlineRes[i] = gaugeReservation{}
		}
		g.inlineN = 0
		g.reserved[id] = now
	}
	if g.earliest.IsZero() || now.Before(g.earliest) {
		g.earliest = now
	}
	load.Reserved = g.reservedCountLocked()
	if n := *load.Slots; n > 0 {
		load.Slots = new(n - 1)
	}
	sessionScore := float64(load.Running+load.Reserved+load.Queued) / float64(load.Caps.MaxSessions)
	if sessionScore > load.Score {
		load.Score = sessionScore
	}
	if load.Running+load.Reserved >= load.Caps.MaxSessions {
		load.Reason = protocol.PlacementSessions
		load.Accepting, load.Slots = false, new(0)
	}
	return id, load
}

// Release ends a reservation, because its session runs now or never will.
func (g *Gauge) Release(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reserved != nil {
		delete(g.reserved, id)
		if len(g.reserved) == 0 {
			g.earliest = time.Time{}
		}
		return
	}
	for i := 0; i < g.inlineN; i++ {
		if g.inlineRes[i].id == id {
			g.inlineN--
			g.inlineRes[i] = g.inlineRes[g.inlineN]
			g.inlineRes[g.inlineN] = gaugeReservation{}
			if g.inlineN == 0 {
				g.earliest = time.Time{}
			}
			return
		}
	}
}

func (g *Gauge) pruneExpiredLocked(now time.Time) {
	if g.reserved != nil {
		if len(g.reserved) == 0 || now.Sub(g.earliest) <= reservationTTL {
			return
		}
		var nextEarliest time.Time
		for id, at := range g.reserved {
			if now.Sub(at) > reservationTTL {
				delete(g.reserved, id)
			} else if nextEarliest.IsZero() || at.Before(nextEarliest) {
				nextEarliest = at
			}
		}
		g.earliest = nextEarliest
		return
	}
	if g.inlineN == 0 || now.Sub(g.earliest) <= reservationTTL {
		return
	}
	var nextEarliest time.Time
	w := 0
	for i := 0; i < g.inlineN; i++ {
		res := g.inlineRes[i]
		if now.Sub(res.at) > reservationTTL {
			continue
		}
		g.inlineRes[w] = res
		w++
		if nextEarliest.IsZero() || res.at.Before(nextEarliest) {
			nextEarliest = res.at
		}
	}
	for i := w; i < g.inlineN; i++ {
		g.inlineRes[i] = gaugeReservation{}
	}
	g.inlineN = w
	g.earliest = nextEarliest
}

// hostLabelsLocked is the labels every host has with the configured ones on top, and the taints, both apart from the config's own memory.
func (g *Gauge) hostLabelsLocked(cfg protocol.PlacementConfig) (map[string]string, []string) {
	if g.labels == nil || ((len(g.configured) != 0 || len(cfg.Labels) != 0) && !maps.Equal(g.configured, cfg.Labels)) {
		g.configured = maps.Clone(cfg.Labels)
		g.labels = map[string]string{protocol.HostLabelOS: runtime.GOOS, protocol.HostLabelArch: runtime.GOARCH}
		maps.Copy(g.labels, cfg.Labels)
	}
	if (len(g.taints) != 0 || len(cfg.Taints) != 0) && !slices.Equal(g.taints, cfg.Taints) {
		g.taints = slices.Clone(cfg.Taints)
	}
	return g.labels, g.taints
}

func (g *Gauge) loadLocked(r Reading, cfg protocol.PlacementConfig, now time.Time) protocol.HostLoad {
	g.pruneExpiredLocked(now)
	caps := cfg.Effective(r.Cores, r.MemoryTotal)
	caps.Labels, caps.Taints = g.hostLabelsLocked(cfg)
	l := protocol.HostLoad{
		Cores:         r.Cores,
		Load1:         r.Load1,
		MemoryPercent: r.MemoryPercent,
		DiskFree:      r.DiskFree,
		Running:       r.Running,
		Reserved:      g.reservedCountLocked(),
		Workers:       r.Workers,
		Queued:        r.Queued,
		Caps:          caps,
		CollectedAt:   now.UTC(),
	}
	if r.CPUPercent != nil {
		v := g.smoothCPU(*r.CPUPercent, now)
		l.CPUPercent = &v
	}

	// Queued work counts for the order of hosts, as it runs here next, but not as a session that runs.
	l.Score = float64(l.Running+l.Reserved+l.Queued) / float64(caps.MaxSessions)

	cpu := false
	if l.CPUPercent == nil {
		g.closedCPU = false
	} else {
		v := *l.CPUPercent
		limit := float64(caps.MaxCPUPercent)
		if s := v / limit; s > l.Score {
			l.Score = s
		}
		// A smoothed reading only approaches 100, so it is rounded for a cap of 100 to be reached.
		cpu = updateClosed(&g.closedCPU, math.Round(v) >= limit, v <= reopenAt(limit))
	}

	memory := false
	if l.MemoryPercent == nil {
		g.closedMemory = false
	} else {
		v := *l.MemoryPercent
		limit := float64(caps.MaxMemoryPercent)
		if s := v / limit; s > l.Score {
			l.Score = s
		}
		memory = updateClosed(&g.closedMemory, v >= limit, v <= reopenAt(limit))
	}

	disk := false
	if l.DiskFree != nil {
		least := float64(caps.MinFreeDiskGB) * (1 << 30)
		free := float64(*l.DiskFree)
		disk = updateClosed(&g.closedDisk, free < least, free >= least*reopenDisk)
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
	case r.NoGit:
		l.Reason = protocol.PlacementNoGit
	case r.NoAgents:
		l.Reason = protocol.PlacementNoAgents
	case l.Running+l.Reserved >= caps.MaxSessions:
		l.Reason = protocol.PlacementSessions
	}
	l.Accepting = l.Reason == ""
	// Processes that queue for the cores, or for the disk a full swap keeps busy, slow new work down even where the cores look partly idle. That puts the host behind others but does not close it, as the average stays high for a while after a burst.
	queue := l.LoadPerCore()
	if queue > 1 {
		l.Score = max(l.Score, queue)
	}
	l.Slots = new(0)
	if l.Accepting && queue <= 1 {
		l.Slots = new(freeSlots(&l, r.MemoryTotal))
	}
	return l
}

// freeSlots is how many more sessions fit between what the whole machine uses now, whoever uses it, and its caps. Sessions at work are part of the readings, while reserved ones are not yet.
func freeSlots(l *protocol.HostLoad, memoryTotal uint64) int {
	reserved := float64(l.Reserved)
	free := float64(l.Caps.MaxSessions - l.Running - l.Reserved)
	if l.CPUPercent != nil && l.Cores > 0 {
		cores := float64(l.Cores) * (float64(l.Caps.MaxCPUPercent) - *l.CPUPercent) / 100
		free = min(free, cores/l.Caps.SessionCores-reserved)
	}
	if l.MemoryPercent != nil && memoryTotal > 0 {
		gb := float64(memoryTotal) / (1 << 30) * (float64(l.Caps.MaxMemoryPercent) - *l.MemoryPercent) / 100
		free = min(free, gb/l.Caps.SessionMemoryGB-reserved)
	}
	if l.DiskFree != nil {
		gb := float64(*l.DiskFree)/(1<<30) - float64(l.Caps.MinFreeDiskGB)
		free = min(free, gb/l.Caps.SessionDiskGB-reserved)
	}
	return int(max(free, 0))
}

// reopenAt is the reading at which a machine that reached limit accepts work again.
func reopenAt(limit float64) float64 { return max(limit-reopenPercent, limit*reopenShare) }

// updateClosed remembers that a cap was reached until it is clear again, and reports whether it holds work back.
func updateClosed(closed *bool, reached, clear bool) bool {
	if reached {
		*closed = true
	} else if clear {
		*closed = false
	}
	return *closed
}

func (g *Gauge) smoothCPU(v float64, now time.Time) float64 {
	gap := now.Sub(g.cpuAt)
	if g.cpuAt.IsZero() || gap > cpuMaxGap {
		g.cpu = v
	} else if gap > 0 {
		alpha := g.lastCPUAlpha
		if gap != g.lastCPUGap {
			alpha = 1 - math.Exp(-float64(gap)/float64(cpuSmoothing))
			g.lastCPUGap = gap
			g.lastCPUAlpha = alpha
		}
		g.cpu += (v - g.cpu) * alpha
	}
	g.cpuAt = now
	return g.cpu
}
