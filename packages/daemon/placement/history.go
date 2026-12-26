//go:build !js

package placement

import (
	"math"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// historyStep is the time between two samples of a host's history, which takes one of the readings that arrive in between.
	historyStep = 10 * time.Second
	// historyLength is how many samples are kept, which is half an hour.
	historyLength = 180
)

// sample is a protocol.FleetSample without pointers, so that a host's history is one small block of memory. An unknown percentage is NaN.
type sample struct {
	at          int64 // Unix seconds
	cpu, memory float64
	running     int
}

// history is a ring of the last samples of a host.
type history struct {
	samples [historyLength]sample
	// end counts the samples ever added, less the ones a clock set back took away. The ring holds the last size of them.
	end, size int
}

// historySlot is the step t belongs to. A host gets one sample for each, so readings every 3 seconds average out to one sample per step.
func historySlot(unix int64) int64 { return unix / int64(historyStep/time.Second) }

func (h *history) last() *sample { return &h.samples[(h.end-1)%historyLength] }

// add keeps the load that arrived at now, unless its step has a sample.
func (h *history) add(l *protocol.HostLoad, now time.Time) {
	at := now.Unix()
	slot := historySlot(at)
	for h.size > 0 {
		last := historySlot(h.last().at)
		if last == slot {
			return
		}
		if last < slot {
			break
		}
		// The clock was set back. Samples from later than now would put the line of a chart out of order.
		h.end, h.size = h.end-1, h.size-1
	}
	h.samples[h.end%historyLength] = sample{at: at, cpu: tenth(l.CPUPercent), memory: tenth(l.MemoryPercent), running: l.Running + l.Reserved}
	h.end, h.size = h.end+1, min(h.size+1, historyLength)
}

// tenth rounds to one decimal, since the digits after it only make the page's answer longer.
func tenth(v *float64) float64 {
	if v == nil {
		return math.NaN()
	}
	return math.Round(*v*10) / 10
}

// since copies the samples after the time from, oldest first.
func (h *history) since(from time.Time) []protocol.FleetSample {
	n := h.size
	for n > 0 && h.samples[(h.end-n)%historyLength].at <= from.Unix() {
		n--
	}
	if n == 0 {
		return nil
	}
	out, values := make([]protocol.FleetSample, n), make([]float64, 0, 2*n)
	known := func(v float64) *float64 {
		if math.IsNaN(v) {
			return nil
		}
		values = append(values, v)
		return &values[len(values)-1]
	}
	for i := range out {
		s := h.samples[(h.end-n+i)%historyLength]
		out[i] = protocol.FleetSample{At: time.Unix(s.at, 0).UTC(), CPUPercent: known(s.cpu), MemoryPercent: known(s.memory), Running: s.running}
	}
	return out
}

// History is the load of a host over the last half hour, oldest first, with no samples from when it did not answer. The caller owns the result. It is not part of Status, which is asked for each time work is placed.
func (p *Placer) History(id string) []protocol.FleetSample {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.readings[id]
	if r == nil || r.history == nil {
		return nil
	}
	return r.history.since(p.now().Add(-historyLength * historyStep))
}

// sampleDue reports whether this step has had no round of questions yet.
func (p *Placer) sampleDue() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked.IsZero() || historySlot(p.asked.Unix()) != historySlot(p.now().Unix())
}
