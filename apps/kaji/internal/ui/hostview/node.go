package hostview

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Reading is a live number of a machine with its last minute, and from where on it stands out.
type Reading struct {
	// Values are the readings, oldest first.
	Values []float64
	// Top is the value that fills a chart. Warn and Danger are shares of it.
	Top, Warn, Danger float64
}

// Share is the last value as a share of Top, negative without a reading.
func (r Reading) Share() float64 {
	if len(r.Values) == 0 || r.Top <= 0 {
		return -1
	}
	return r.Values[len(r.Values)-1] / r.Top
}

// CPU is how busy the processors are, in percent.
func CPU(n state.Node) Reading { return Reading{Values: n.CPU, Top: 100, Warn: .75, Danger: .9} }

// Memory is how much of the memory is used, in percent.
func Memory(n state.Node) Reading { return Reading{Values: n.Memory, Top: 100, Warn: .85, Danger: .95} }

// Load is the load average of a minute. One per core is a machine with nothing to spare, the top of the chart.
func Load(n state.Node) Reading {
	r := Reading{Values: n.Load, Top: 1, Warn: 1, Danger: 1.5}
	if n.Machine != nil {
		r.Top = float64(max(n.Machine.Cores, 1))
	}
	return r
}

// Level is how much a reading stands out.
type Level uint8

const (
	Fine Level = iota
	High
	Critical
)

// Level compares the last value with Warn and Danger. No reading stands out.
func (r Reading) Level() Level {
	switch s := r.Share(); {
	case s < 0:
		return Fine
	case s >= r.Danger:
		return Critical
	case s >= r.Warn:
		return High
	}
	return Fine
}

// Metric is one live number of a machine, as every layout shows it.
type Metric struct {
	ID    string
	Label func(*core.Scope) string
	Read  func(state.Node) Reading
	Text  func(float64) string
	// Short is the note under a narrow number, and Long the one with room.
	Short, Long func(*core.Scope, state.Node) string
}

// Last is the newest value in words, "" before the first.
func (m Metric) Last(n state.Node) string {
	v := m.Read(n).Values
	if len(v) == 0 {
		return ""
	}
	return m.Text(v[len(v)-1])
}

// Metrics are the live numbers of a machine.
var Metrics = []Metric{
	{ID: "cpu", Label: locales.NodeCPU, Read: CPU, Text: Percent, Short: cores, Long: cores},
	{ID: "memory", Label: locales.NodeMemory, Read: Memory, Text: Percent, Short: func(_ *core.Scope, n state.Node) string {
		if m := n.Machine; m != nil && m.MemoryTotal != nil {
			return state.FormatBytes(*m.MemoryTotal)
		}
		return ""
	}, Long: func(cx *core.Scope, n state.Node) string {
		m := n.Machine
		if m == nil || m.MemoryTotal == nil || m.MemoryAvailable == nil {
			return ""
		}
		return locales.NodeMemoryOf(cx, state.FormatBytes(*m.MemoryTotal-min(*m.MemoryAvailable, *m.MemoryTotal)), state.FormatBytes(*m.MemoryTotal))
	}},
	{ID: "load", Label: locales.NodeLoad, Read: Load, Text: func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }, Short: minute, Long: minute},
}

func cores(cx *core.Scope, n state.Node) string {
	if n.Machine == nil || n.Machine.Cores <= 0 {
		return ""
	}
	return locales.NodeCores(cx, n.Machine.Cores)
}

func minute(cx *core.Scope, _ state.Node) string { return locales.NodeLoadMinute(cx) }

// Sessions counts the sessions of a daemon and how many of them run, "" while it has not told.
func Sessions(cx *core.Scope, n state.Node) string {
	st := n.Status
	switch {
	case st == nil:
		return ""
	case st.RunningSessions > 0:
		return locales.NodeSessions(cx, st.Sessions) + " · " + locales.NodeRunning(cx, strconv.Itoa(st.RunningSessions))
	}
	return locales.NodeSessions(cx, st.Sessions)
}

// DiskFree is the space left on the fullest disk, "" while it is not known.
func DiskFree(cx *core.Scope, n state.Node) string {
	if n.Machine != nil {
		if d, ok := n.Machine.LowestDiskFree(); ok {
			return locales.MachineDisk(cx, state.FormatBytes(d.Free))
		}
	}
	return ""
}

// Percent is v, a number of percent, without decimals.
func Percent(v float64) string { return usageview.FormatPercent(math.Round(v)) }

// PhaseWords says what a daemon is doing.
func PhaseWords(cx *core.Scope, p state.NodePhase) string {
	switch p {
	case state.NodeActive:
		return locales.NodeActive(cx)
	case state.NodeDraining:
		return locales.NodeDraining(cx)
	case state.NodeUpdating:
		return locales.NodeUpdating(cx)
	case state.NodeFailed:
		return locales.NodeFailed(cx)
	case state.NodeOffline:
		return locales.HomeHostOffline(cx)
	}
	return locales.NodeChecking(cx)
}

// PhaseColor goes with PhaseWords, which it only underlines.
func PhaseColor(cx *core.Scope, p state.NodePhase) core.Color {
	switch p {
	case state.NodeActive:
		return theme.StatusSuccess(cx.Dark())
	case state.NodeDraining, state.NodeUpdating:
		return theme.StatusWarning(cx.Dark())
	case state.NodeFailed:
		return theme.StatusDanger(cx.Dark())
	}
	return ui.ColorsOf(cx).Muted()
}

// About is the daemon's version and uptime, and whether it is too old to say more.
func About(cx *core.Scope, n state.Node) string {
	var parts [3]string
	count := 0
	if n.Version != "" {
		if n.Version[0] == 'v' {
			parts[count] = n.Version
		} else {
			parts[count] = "v" + n.Version
		}
		count++
	}
	if n.Status != nil {
		parts[count] = locales.NodeUptime(cx, usageview.FormatDuration(cx, time.Duration(n.Status.UptimeSec)*time.Second))
		count++
	}
	if n.NeedsUpdate {
		parts[count] = locales.MachineNeedsUpdate(cx)
		count++
	}
	switch count {
	case 0:
		return ""
	case 1:
		return parts[0]
	case 2:
		return parts[0] + " · " + parts[1]
	default:
		return parts[0] + " · " + parts[1] + " · " + parts[2]
	}
}

// FreeSlots says how many more sessions fit now, and nothing for a daemon that does not tell.
func FreeSlots(cx *core.Scope, l protocol.HostLoad) string {
	if l.Slots == nil {
		return ""
	}
	return locales.PlacementSlots(cx, strconv.Itoa(*l.Slots))
}

// PlacementWords says whether a daemon gets tasks that are placed automatically, or what holds them back.
func PlacementWords(cx *core.Scope, p protocol.PlacementHost) string {
	var caps protocol.PlacementConfig
	if p.Load != nil {
		caps = p.Load.Caps
	}
	switch p.Reason {
	case "":
		if p.Next {
			return locales.PlacementNext(cx)
		}
		return locales.PlacementReady(cx)
	case state.NodeNotLinked:
		return locales.PlacementNotLinked(cx)
	case protocol.PlacementOutdated:
		return locales.PlacementOutdated(cx)
	case protocol.PlacementOff:
		return locales.PlacementOff(cx)
	case protocol.PlacementDraining:
		return locales.PlacementRestarting(cx)
	case protocol.PlacementNoAgents:
		return locales.PlacementNoAgents(cx)
	case protocol.PlacementNoGit:
		return locales.PlacementNoGit(cx)
	case protocol.PlacementSessions:
		return locales.PlacementFull(cx, strconv.Itoa(caps.MaxSessions))
	case protocol.PlacementCPU:
		return locales.PlacementCPU(cx, Percent(float64(caps.MaxCPUPercent)))
	case protocol.PlacementMemory:
		return locales.PlacementMemory(cx, Percent(float64(caps.MaxMemoryPercent)))
	case protocol.PlacementDisk:
		return locales.PlacementDisk(cx, state.FormatBytes(uint64(caps.MinFreeDiskGB)<<30))
	case protocol.PlacementTaint:
		return locales.PlacementTainted(cx, strings.Join(caps.Taints, ", "))
	case protocol.PlacementLabels:
		return locales.PlacementNoLabel(cx)
	}
	return locales.PlacementSilent(cx)
}
