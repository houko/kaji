//go:build !js

package placement

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (f *fakeSource) answer(id string, load protocol.HostLoad, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads[id], f.errs[id] = load, err
}

// watch refreshes p every Interval for d.
func watch(t *testing.T, p *Placer, c *clock, d time.Duration) {
	t.Helper()
	for end := c.t.Add(d); c.t.Before(end); c.t = c.t.Add(Interval) {
		p.Refresh(t.Context())
	}
}

func TestHistoryKeepsOneSamplePerStepForHalfAnHour(t *testing.T) {
	c := &clock{time.Unix(100_000, 0)}
	f, p := newFake(c, "", "a")
	f.answer("a", protocol.HostLoad{CPUPercent: ptr(12.345), Running: 3, Reserved: 2}, nil)
	if h := p.History("a"); h != nil {
		t.Errorf("a host nobody asked yet has %v", h)
	}
	watch(t, p, c, time.Minute)
	h := p.History("a")
	if len(h) != 6 {
		t.Fatalf("%d samples after a minute, want 6", len(h))
	}
	if s := h[0]; !s.At.Equal(time.Unix(100_000, 0)) || s.CPUPercent == nil || *s.CPUPercent != 12.3 || s.MemoryPercent != nil || s.Running != 5 {
		t.Errorf("sample %+v", s)
	}

	watch(t, p, c, 2*time.Hour)
	h = p.History("a")
	if len(h) < historyLength-1 || len(h) > historyLength {
		t.Errorf("%d samples after two hours, want about %d", len(h), historyLength)
	}
	for i := 1; i < len(h); i++ {
		if gap := h[i].At.Sub(h[i-1].At); gap < historyStep-Interval || gap > historyStep+Interval {
			t.Fatalf("%v between samples %d and %d", gap, i-1, i)
		}
	}
	if age := c.t.Sub(h[0].At); age > historyLength*historyStep {
		t.Errorf("the oldest sample is %v old", age)
	}
}

func TestHistoryHasAGapWhileAHostDoesNotAnswer(t *testing.T) {
	c := &clock{time.Unix(100_000, 0)}
	f, p := newFake(c, "", "a")
	watch(t, p, c, time.Minute)
	f.answer("a", protocol.HostLoad{}, errors.New("no answer"))
	watch(t, p, c, time.Minute)
	f.hosts[1].Online = false
	watch(t, p, c, time.Minute)
	if h := p.History("a"); len(h) != 6 {
		t.Errorf("a host that is away has %d samples, want the 6 from before", len(h))
	}
	f.hosts[1].Online = true
	f.answer("a", protocol.HostLoad{}, nil)
	watch(t, p, c, time.Minute)
	h := p.History("a")
	gaps := 0
	for i := 1; i < len(h); i++ {
		if h[i].At.Sub(h[i-1].At) > 2*time.Minute-historyStep {
			gaps++
		}
	}
	if gaps != 1 || len(h) < 12 {
		t.Errorf("%d gaps in %d samples, want 1", gaps, len(h))
	}
	if own := p.History(""); len(own) < 24 {
		t.Errorf("the other host has only %d samples", len(own))
	}

	f.answer("a", protocol.HostLoad{}, errors.New("no answer"))
	watch(t, p, c, 31*time.Minute)
	if h := p.History("a"); len(h) != 0 {
		t.Errorf("%d samples are older than half an hour", len(h))
	}
}

func TestHistoryEndsWhenAHostLeavesTheList(t *testing.T) {
	c := &clock{time.Unix(100_000, 0)}
	f, p := newFake(c, "", "a")
	watch(t, p, c, time.Minute)
	all := f.hosts
	f.hosts = all[:1]
	p.Refresh(t.Context())
	if h := p.History("a"); h != nil {
		t.Errorf("a removed host keeps %d samples", len(h))
	}
	f.hosts = all
	c.t = c.t.Add(Interval)
	p.Refresh(t.Context())
	if h := p.History("a"); len(h) != 1 {
		t.Errorf("a host that was added again starts with %d samples", len(h))
	}
}

func TestHistoryIsACopy(t *testing.T) {
	c := &clock{time.Unix(100_000, 0)}
	f, p := newFake(c, "")
	cpu := 10.0
	f.answer("", protocol.HostLoad{CPUPercent: &cpu, MemoryPercent: ptr(20.0)}, nil)
	watch(t, p, c, time.Minute)
	first := p.History("")
	cpu = 99
	// Long enough to write every place of the ring again.
	watch(t, p, c, time.Hour)
	for i, s := range first {
		if *s.CPUPercent != 10 || *s.MemoryPercent != 20 || s.At.After(time.Unix(100_060, 0)) {
			t.Fatalf("sample %d changed to %+v", i, s)
		}
	}
	h := p.History("")
	*h[0].CPUPercent, h[1].Running = -1, -1
	if again := p.History(""); *again[0].CPUPercent != 99 || again[1].Running != 0 {
		t.Errorf("a reader changed the history: %+v", again[:2])
	}
}

func TestHistoryStaysInOrderWhenTheClockIsSetBack(t *testing.T) {
	c := &clock{time.Unix(100_000, 0)}
	_, p := newFake(c, "")
	watch(t, p, c, 5*time.Minute)
	c.t = c.t.Add(-2 * time.Minute)
	watch(t, p, c, time.Minute)
	h := p.History("")
	for i := 1; i < len(h); i++ {
		if !h[i].At.After(h[i-1].At) {
			t.Fatalf("sample %d at %v follows %v", i, h[i].At, h[i-1].At)
		}
	}
	if len(h) < 23 || len(h) > 25 {
		t.Errorf("%d samples over four minutes", len(h))
	}
}

func TestRunMeasuresALoneDaemonOncePerStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		_, p := newFake(&clock{}, "")
		p.now = time.Now
		go p.Run(ctx)
		synctest.Wait()
		if h := p.History(""); h != nil {
			t.Errorf("measured while the daemon starts: %v", h)
		}
		time.Sleep(5*time.Minute + time.Second)
		synctest.Wait()
		p.mu.Lock()
		rounds := p.gen
		p.mu.Unlock()
		if n := len(p.History("")); n < 29 || n > 31 || rounds != uint64(n) {
			t.Errorf("%d samples from %d rounds in five minutes, want about 30 of each", n, rounds)
		}
		cancel()
		synctest.Wait()
	})
}

func TestGaugeReopensBelowALowCap(t *testing.T) {
	g := NewGauge()
	for i, s := range []struct {
		memory float64
		want   bool
	}{{9, false}, {5, false}, {4, true}, {7, true}, {8, false}} {
		r := idle()
		r.MemoryPercent = &s.memory
		if got := g.Load(r, protocol.PlacementConfig{MaxMemoryPercent: 8}).Accepting; got != s.want {
			t.Errorf("step %d at %v%%: accepting %v, want %v", i, s.memory, got, s.want)
		}
	}
}
