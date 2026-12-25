//go:build !js

package placement

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// Interval is how often the hosts are asked for their load.
	Interval = 3 * time.Second
	// maxAge is how old a host's load may be for work to go there.
	maxAge = 10 * time.Second
	// switchMargin is how much less loaded another host must be to take over from the host that gets new work, so that two similar hosts do not alternate.
	switchMargin = 0.15
	// askTimeout bounds one request for a host's load.
	askTimeout = 5 * time.Second
)

// Host is a host that new work can go to.
type Host struct {
	// ID is empty for this daemon.
	ID, ServerID, Name string
	Online             bool
}

// Source lists the hosts, this daemon first, and reads their load.
type Source interface {
	Hosts() []Host
	Load(ctx context.Context, id string) (protocol.HostLoad, error)
}

type reading struct {
	load protocol.HostLoad
	// at is when the load arrived, by this machine's clock. Zero means it never did.
	at       time.Time
	outdated bool
	asking   bool
}

// Placer keeps the load of every host and the host that gets the next work.
type Placer struct {
	src Source
	now func() time.Time

	// refreshing is held during a round of questions.
	refreshing sync.Mutex

	mu       sync.Mutex
	hosts    []Host
	readings map[string]*reading
	next     string
	chosen   bool
	asked    time.Time
}

func NewPlacer(src Source) *Placer {
	return &Placer{src: src, now: time.Now, readings: map[string]*reading{}}
}

// Run keeps the load of all hosts fresh until ctx ends. A daemon without other hosts is only measured when someone asks.
func (p *Placer) Run(ctx context.Context) {
	t := time.NewTicker(Interval)
	defer t.Stop()
	for {
		if len(p.src.Hosts()) > 1 {
			p.Refresh(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Refresh asks every host in reach for its load and then chooses again, once all answers are in: choosing earlier would favor the host that answers first. A host that still owes an answer is not asked twice, and one that is slow does not hold up the others for longer than an Interval.
func (p *Placer) Refresh(ctx context.Context) {
	p.refreshing.Lock()
	defer p.refreshing.Unlock()
	p.refresh(ctx)
}

func (p *Placer) refresh(ctx context.Context) {
	hosts := p.src.Hosts()
	p.mu.Lock()
	p.hosts, p.asked = hosts, p.now()
	known := map[string]bool{}
	var wg sync.WaitGroup
	for _, h := range hosts {
		known[h.ID] = true
		r := p.readings[h.ID]
		if r == nil {
			r = &reading{}
			p.readings[h.ID] = r
		}
		if !h.Online {
			r.at = time.Time{}
			continue
		}
		if r.asking {
			continue
		}
		r.asking = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), askTimeout)
			defer cancel()
			load, err := p.src.Load(actx, h.ID)
			p.mu.Lock()
			defer p.mu.Unlock()
			r.asking, r.outdated = false, protocol.IsUnsupportedRPCError(err)
			if err == nil {
				r.load, r.at = load, p.now()
			}
		}()
	}
	for id := range p.readings {
		if !known[id] {
			delete(p.readings, id)
		}
	}
	p.mu.Unlock()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	case <-time.After(Interval):
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.chooseLocked()
}

// reasonLocked says why host h gets no work, or "".
func (p *Placer) reasonLocked(h Host) string {
	r := p.readings[h.ID]
	switch {
	case !h.Online:
		return protocol.PlacementOffline
	case r != nil && r.outdated:
		return protocol.PlacementOutdated
	case r == nil || r.at.IsZero() || p.now().Sub(r.at) > maxAge:
		return protocol.PlacementNoAnswer
	}
	return r.load.Reason
}

// orderLocked lists the hosts that accept work, the least loaded first and this daemon before an equal one.
func (p *Placer) orderLocked() []Host {
	var out []Host
	for _, h := range p.hosts {
		if p.reasonLocked(h) == "" {
			out = append(out, h)
		}
	}
	slices.SortStableFunc(out, func(a, b Host) int {
		return cmp.Compare(p.readings[a.ID].load.Score, p.readings[b.ID].load.Score)
	})
	return out
}

// chooseLocked keeps the current choice until it takes no more work or another host is clearly less loaded.
func (p *Placer) chooseLocked() {
	order := p.orderLocked()
	if len(order) == 0 {
		p.chosen = false
		return
	}
	stays := p.chosen && slices.ContainsFunc(order, func(h Host) bool { return h.ID == p.next }) &&
		p.readings[p.next].load.Score-p.readings[order[0].ID].load.Score <= switchMargin
	if !stays {
		p.next, p.chosen = order[0].ID, true
	}
}

// fresh refreshes unless that was just done, and waits for a round that is under way.
func (p *Placer) fresh(ctx context.Context) {
	p.refreshing.Lock()
	defer p.refreshing.Unlock()
	p.mu.Lock()
	old := p.now().Sub(p.asked) >= Interval
	p.mu.Unlock()
	if old {
		p.refresh(ctx)
	}
}

// Order lists the hosts in the order in which new work should try them, starting with the one that is next.
func (p *Placer) Order(ctx context.Context) []Host {
	p.fresh(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.chooseLocked()
	order := p.orderLocked()
	if i := slices.IndexFunc(order, func(h Host) bool { return h.ID == p.next }); i > 0 {
		next := order[i]
		order = slices.Insert(slices.Delete(order, i, i+1), 0, next)
	}
	return order
}

// Note replaces what is known about a host with the load it just answered with, so that work placed right after counts what was placed before.
func (p *Placer) Note(id string, load protocol.HostLoad) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.readings[id]; r != nil {
		r.load, r.at = load, p.now()
		p.chooseLocked()
	}
}

// Status lists all hosts with their load.
func (p *Placer) Status(ctx context.Context) protocol.PlacementStatus {
	p.fresh(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.chooseLocked()
	st := protocol.PlacementStatus{Hosts: make([]protocol.PlacementHost, 0, len(p.hosts))}
	for _, h := range p.hosts {
		out := protocol.PlacementHost{ID: h.ID, ServerID: h.ServerID, Name: h.Name, Reason: p.reasonLocked(h), Next: p.chosen && p.next == h.ID}
		if r := p.readings[h.ID]; r != nil && !r.at.IsZero() {
			load := r.load
			out.Load = &load
		}
		st.Hosts = append(st.Hosts, out)
	}
	return st
}
