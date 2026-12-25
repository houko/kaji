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
	seenGen  uint64
	outdated bool
	asking   bool
}

type scoredHost struct {
	host  Host
	score float64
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
	gen      uint64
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
	p.gen++
	gen := p.gen
	var wg sync.WaitGroup
	asked := 0
	for _, h := range hosts {
		r := p.readings[h.ID]
		if r == nil {
			r = &reading{}
			p.readings[h.ID] = r
		}
		r.seenGen = gen
		if !h.Online {
			r.at = time.Time{}
			continue
		}
		if r.asking {
			continue
		}
		r.asking = true
		asked++
		wg.Add(1)
		go func(id string, r *reading) {
			defer wg.Done()
			actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), askTimeout)
			defer cancel()
			load, err := p.src.Load(actx, id)
			p.mu.Lock()
			defer p.mu.Unlock()
			r.asking, r.outdated = false, protocol.IsUnsupportedRPCError(err)
			if err == nil {
				r.load, r.at = load, p.now()
			}
		}(h.ID, r)
	}
	if len(p.readings) > len(hosts) {
		for id, r := range p.readings {
			if r.seenGen != gen {
				delete(p.readings, id)
			}
		}
	}
	p.mu.Unlock()
	if asked > 0 {
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		timer := time.NewTimer(Interval)
		select {
		case <-done:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.chooseLocked(p.now())
}

// reasonLocked says why host h gets no work, or "".
func reasonFor(h Host, r *reading, now time.Time) string {
	switch {
	case !h.Online:
		return protocol.PlacementOffline
	case r != nil && r.outdated:
		return protocol.PlacementOutdated
	case r == nil || r.at.IsZero() || now.Sub(r.at) > maxAge:
		return protocol.PlacementNoAnswer
	}
	return r.load.Reason
}

// chooseLocked keeps the current choice until it takes no more work or another host is clearly less loaded.
func (p *Placer) chooseLocked(now time.Time) {
	var (
		bestID    string
		bestScore float64
		foundBest bool
		nextValid bool
		nextScore float64
	)
	for _, h := range p.hosts {
		r := p.readings[h.ID]
		if reasonFor(h, r, now) != "" {
			continue
		}
		score := r.load.Score
		if !foundBest || score < bestScore {
			bestID, bestScore, foundBest = h.ID, score, true
		}
		if p.chosen && h.ID == p.next {
			nextValid, nextScore = true, score
		}
	}
	if !foundBest {
		p.chosen = false
		return
	}
	if !nextValid || nextScore-bestScore > switchMargin {
		p.next, p.chosen = bestID, true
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
	now := p.now()

	var stackBuf [32]scoredHost
	var scored []scoredHost
	if len(p.hosts) <= len(stackBuf) {
		scored = stackBuf[:0]
	} else {
		scored = make([]scoredHost, 0, len(p.hosts))
	}

	var (
		bestID    string
		bestScore float64
		nextValid bool
		nextScore float64
	)
	for _, h := range p.hosts {
		r := p.readings[h.ID]
		if reasonFor(h, r, now) != "" {
			continue
		}
		score := r.load.Score
		if len(scored) == 0 || score < bestScore {
			bestID, bestScore = h.ID, score
		}
		if p.chosen && h.ID == p.next {
			nextValid, nextScore = true, score
		}
		scored = append(scored, scoredHost{host: h, score: score})
	}
	if len(scored) == 0 {
		p.chosen = false
		return nil
	}
	if !nextValid || nextScore-bestScore > switchMargin {
		p.next, p.chosen = bestID, true
	}
	slices.SortStableFunc(scored, func(a, b scoredHost) int {
		return cmp.Compare(a.score, b.score)
	})

	out := make([]Host, len(scored))
	nextIdx := -1
	for i, s := range scored {
		if s.host.ID == p.next {
			nextIdx = i
			break
		}
	}
	if nextIdx > 0 {
		out[0] = scored[nextIdx].host
		for i := 0; i < nextIdx; i++ {
			out[i+1] = scored[i].host
		}
		for i := nextIdx + 1; i < len(scored); i++ {
			out[i] = scored[i].host
		}
	} else {
		for i, s := range scored {
			out[i] = s.host
		}
	}
	return out
}

// Note replaces what is known about a host with the load it just answered with, so that work placed right after counts what was placed before.
func (p *Placer) Note(id string, load protocol.HostLoad) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.readings[id]; r != nil {
		now := p.now()
		r.load, r.at = load, now
		p.chooseLocked(now)
	}
}

// Status lists all hosts with their load.
func (p *Placer) Status(ctx context.Context) protocol.PlacementStatus {
	p.fresh(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.chooseLocked(now)
	st := protocol.PlacementStatus{Hosts: make([]protocol.PlacementHost, 0, len(p.hosts))}
	for _, h := range p.hosts {
		r := p.readings[h.ID]
		out := protocol.PlacementHost{ID: h.ID, ServerID: h.ServerID, Name: h.Name, Reason: reasonFor(h, r, now), Next: p.chosen && p.next == h.ID}
		if r != nil && !r.at.IsZero() {
			load := r.load
			out.Load = &load
		}
		st.Hosts = append(st.Hosts, out)
	}
	return st
}
