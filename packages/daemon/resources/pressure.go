package resources

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const gib = 1 << 30

// Thresholds tunes when host pressure starts, turns severe and ends. Enter and exit differ so a value hovering at one threshold does not make the notice flicker.
type Thresholds struct {
	// Memory thresholds are available / total memory.
	MemoryEnter, MemoryExit, MemorySevere float64
	// Disk thresholds are free bytes on the fullest watched volume.
	DiskEnter, DiskExit, DiskSevere uint64
	// Load thresholds are the one-minute load average per core.
	LoadEnter, LoadExit, LoadSevere float64
	// CPU thresholds are busy percent, used where the platform keeps no load average (Windows).
	CPUEnter, CPUExit, CPUSevere float64
	// CPUEnterSamples is how many consecutive samples must exceed the CPU enter threshold, so a short build spike is not reported.
	CPUEnterSamples int
}

// DefaultThresholds are the production thresholds.
func DefaultThresholds() Thresholds {
	return Thresholds{
		MemoryEnter: 0.10, MemoryExit: 0.15, MemorySevere: 0.05,
		DiskEnter: 5 * gib, DiskExit: 8 * gib, DiskSevere: 1 * gib,
		LoadEnter: 1.5, LoadExit: 1.0, LoadSevere: 3.0,
		CPUEnter: 95, CPUExit: 80, CPUSevere: 99,
		CPUEnterSamples: 2,
	}
}

// pressureKinds is the preference order when several kinds are active at one severity.
var pressureKinds = [3]string{protocol.PressureDisk, protocol.PressureMemory, protocol.PressureCPU}

// heaviestLimit is how many process trees the notice names.
const heaviestLimit = 3

type kindState struct {
	active      bool
	since       time.Time
	severeSince *time.Time
	streak      int
}

// pressureTracker applies hysteresis per pressure kind across samples.
type pressureTracker struct {
	th    Thresholds
	kinds [3]kindState
}

func newPressureTracker(th Thresholds) *pressureTracker {
	return &pressureTracker{th: th}
}

// reading is one kind's verdict on a sample; a kind without data exits.
type reading struct {
	enter, exit, severe bool
}

func (t *pressureTracker) read(kind string, m protocol.MachineStatus) reading {
	th := t.th
	switch kind {
	case protocol.PressureMemory:
		if m.MemoryTotal == nil || m.MemoryAvailable == nil || *m.MemoryTotal == 0 {
			return reading{exit: true}
		}
		frac := float64(*m.MemoryAvailable) / float64(*m.MemoryTotal)
		return reading{enter: frac < th.MemoryEnter, exit: frac > th.MemoryExit, severe: frac < th.MemorySevere}
	case protocol.PressureDisk:
		d, ok := m.LowestDiskFree()
		if !ok {
			return reading{exit: true}
		}
		return reading{enter: d.Free < th.DiskEnter, exit: d.Free > th.DiskExit, severe: d.Free < th.DiskSevere}
	case protocol.PressureCPU:
		if m.Load1 != nil && m.Cores > 0 {
			per := *m.Load1 / float64(m.Cores)
			return reading{enter: per >= th.LoadEnter, exit: per < th.LoadExit, severe: per >= th.LoadSevere}
		}
		if m.CPUBusyPercent != nil {
			busy := *m.CPUBusyPercent
			return reading{enter: busy >= th.CPUEnter, exit: busy < th.CPUExit, severe: busy >= th.CPUSevere}
		}
	}
	return reading{exit: true}
}

type pressureBundle struct {
	pressure protocol.HostPressure
	severeAt time.Time
	heaviest [heaviestLimit]protocol.ResourceUsage
}

// observe folds one sample into every kind and returns the single notice to show, or nil when the host is fine.
func (t *pressureTracker) observe(now time.Time, m protocol.MachineStatus, usage []protocol.ResourceUsage) *protocol.HostPressure {
	pickIdx := -1
	for i, kind := range pressureKinds {
		st := &t.kinds[i]
		r := t.read(kind, m)
		if !st.active {
			if !r.enter {
				st.streak = 0
				continue
			}
			st.streak++
			need := 1
			if kind == protocol.PressureCPU {
				need = max(1, t.th.CPUEnterSamples)
			}
			if st.streak < need {
				continue
			}
			st.active, st.since = true, now
		} else if r.exit {
			*st = kindState{}
			continue
		}
		switch {
		case r.severe && st.severeSince == nil:
			at := now
			st.severeSince = &at
		case !r.severe:
			st.severeSince = nil
		}
		if pickIdx < 0 || (st.severeSince != nil && t.kinds[pickIdx].severeSince == nil) {
			pickIdx = i
		}
	}
	if pickIdx < 0 {
		return nil
	}
	pick := pressureKinds[pickIdx]
	st := &t.kinds[pickIdx]
	bundle := new(pressureBundle)
	bundle.pressure.Kind = pick
	bundle.pressure.Severity = protocol.PressureWarning
	bundle.pressure.Since = st.since
	bundle.pressure.Heaviest = fillHeaviest(pick, usage, &bundle.heaviest)
	if st.severeSince != nil {
		bundle.severeAt = *st.severeSince
		bundle.pressure.Severity = protocol.PressureSevere
		bundle.pressure.SevereSince = &bundle.severeAt
	}
	return &bundle.pressure
}

var emptyHeaviest = []protocol.ResourceUsage{}

// fillHeaviest writes the heaviest process trees into dst and returns the populated sub-slice.
// Disk use is not attributed to processes (returns nil).
func fillHeaviest(kind string, usage []protocol.ResourceUsage, dst *[heaviestLimit]protocol.ResourceUsage) []protocol.ResourceUsage {
	switch kind {
	case protocol.PressureMemory:
		var weights [heaviestLimit]uint64
		count := 0
		for i := range usage {
			w := usage[i].MemoryBytes
			if w == 0 || (count == heaviestLimit && w <= weights[heaviestLimit-1]) {
				continue
			}
			pos := count
			if pos == heaviestLimit {
				pos = heaviestLimit - 1
			} else {
				count++
			}
			for pos > 0 && w > weights[pos-1] {
				dst[pos] = dst[pos-1]
				weights[pos] = weights[pos-1]
				pos--
			}
			dst[pos] = usage[i]
			weights[pos] = w
		}
		if count == 0 {
			return emptyHeaviest
		}
		return dst[:count:count]
	case protocol.PressureCPU:
		var weights [heaviestLimit]float64
		count := 0
		for i := range usage {
			w := usage[i].CPUPercent
			if w <= 0 || (count == heaviestLimit && w <= weights[heaviestLimit-1]) {
				continue
			}
			pos := count
			if pos == heaviestLimit {
				pos = heaviestLimit - 1
			} else {
				count++
			}
			for pos > 0 && w > weights[pos-1] {
				dst[pos] = dst[pos-1]
				weights[pos] = weights[pos-1]
				pos--
			}
			dst[pos] = usage[i]
			weights[pos] = w
		}
		if count == 0 {
			return emptyHeaviest
		}
		return dst[:count:count]
	default:
		return nil
	}
}

// heaviest returns the process trees using the most of the scarce resource. Disk use is not attributed to processes.
func heaviest(kind string, usage []protocol.ResourceUsage) []protocol.ResourceUsage {
	var top [heaviestLimit]protocol.ResourceUsage
	res := fillHeaviest(kind, usage, &top)
	if len(res) == 0 {
		return res
	}
	out := make([]protocol.ResourceUsage, len(res))
	copy(out, res)
	return out
}
