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
	at time.Time
	// known means that load was read once. It outlives at when the host goes offline, as labels and taints hardly change.
	known    bool
	seenGen  uint64
	outdated bool
	asking   bool
	// history is nil until the host has answered once.
	history *history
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

	mu               sync.Mutex
	hosts            []Host
	hostReadings     []*reading // aligned 1:1 with hosts to avoid per-host map lookups
	readings         map[string]*reading
	gen              uint64
	next             string
	chosen           bool
	asked            time.Time
	refreshingActive bool
}

func NewPlacer(src Source) *Placer {
	return &Placer{src: src, now: time.Now, readings: map[string]*reading{}}
}

// Run keeps the load of all hosts fresh until ctx ends. A daemon without other hosts has nothing to choose from and is only measured for its history, but not while it still starts.
func (p *Placer) Run(ctx context.Context) {
	t := time.NewTicker(Interval)
	defer t.Stop()
	for starting := true; ; starting = false {
		if len(p.src.Hosts()) > 1 || !starting && p.sampleDue() {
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
	type askItem struct {
		id string
		r  *reading
	}
	hosts := p.src.Hosts()
	var askBuf [32]askItem
	toAsk := askBuf[:0]
	if len(hosts) > len(askBuf) {
		toAsk = make([]askItem, 0, len(hosts))
	}

	p.mu.Lock()
	p.refreshingActive = true
	p.hosts, p.asked = hosts, p.now()
	p.gen++
	gen := p.gen
	if cap(p.hostReadings) < len(hosts) {
		p.hostReadings = make([]*reading, len(hosts))
	} else {
		p.hostReadings = p.hostReadings[:len(hosts)]
	}
	for i, h := range hosts {
		r := p.readings[h.ID]
		if r == nil {
			r = &reading{}
			p.readings[h.ID] = r
		}
		p.hostReadings[i] = r
		r.seenGen = gen
		if !h.Online {
			r.at = time.Time{}
			continue
		}
		if r.asking {
			continue
		}
		r.asking = true
		toAsk = append(toAsk, askItem{id: h.ID, r: r})
	}
	if len(p.readings) > len(hosts) {
		for id, r := range p.readings {
			if r.seenGen != gen {
				delete(p.readings, id)
			}
		}
	}
	p.mu.Unlock()

	if len(toAsk) > 0 {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), askTimeout)
		var wg sync.WaitGroup
		wg.Add(len(toAsk))
		for _, item := range toAsk {
			go func(id string, r *reading) {
				defer wg.Done()
				load, err := p.src.Load(actx, id)
				p.mu.Lock()
				defer p.mu.Unlock()
				r.asking, r.outdated = false, protocol.IsUnsupportedRPCError(err)
				if err == nil {
					r.load, r.at, r.known = load, p.now(), true
					if r.history == nil {
						r.history = &history{}
					}
					r.history.add(&r.load, r.at)
				}
			}(item.id, item.r)
		}
		done := make(chan struct{})
		go func() {
			wg.Wait()
			cancel()
			close(done)
		}()
		select {
		case <-done:
		case <-ctx.Done():
		default:
			timer := time.NewTimer(Interval)
			select {
			case <-done:
				timer.Stop()
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
	}
	p.mu.Lock()
	p.refreshingActive = false
	p.chooseLocked(p.now())
	p.mu.Unlock()
}

// anyWork is work without rules. Taints keep it off a host.
var anyWork protocol.HostRules

// reasonFor says why host h gets no work with these rules, or "".
func reasonFor(h Host, r *reading, now time.Time, rules protocol.HostRules) string {
	switch {
	case !h.Online:
		return protocol.PlacementOffline
	case r != nil && r.outdated:
		return protocol.PlacementOutdated
	case r == nil || r.at.IsZero() || now.Sub(r.at) > maxAge:
		return protocol.PlacementNoAnswer
	}
	return cmp.Or(mismatch(r, rules), r.load.Reason)
}

// mismatch says whether the host of r lacks a label or has a taint that keeps this work off it for good.
func mismatch(r *reading, rules protocol.HostRules) string {
	if len(rules.NodeSelector) == 0 && len(r.load.Caps.Taints) == 0 {
		return ""
	}
	reason, _ := rules.Mismatch(r.load.Caps.Labels, r.load.Caps.Taints)
	return reason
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
	for i, h := range p.hosts {
		r := p.hostReadings[i]
		if reasonFor(h, r, now, anyWork) != "" {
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
	old := p.asked.IsZero() || p.now().Sub(p.asked) >= Interval
	p.mu.Unlock()
	if old {
		p.refresh(ctx)
	}
}

// lockFresh acquires p.mu after ensuring readings are fresh, skipping p.refreshing on the common fresh path.
func (p *Placer) lockFresh(ctx context.Context) time.Time {
	p.mu.Lock()
	now := p.now()
	if !p.refreshingActive && !p.asked.IsZero() && now.Sub(p.asked) < Interval {
		return now
	}
	p.mu.Unlock()
	p.fresh(ctx)
	p.mu.Lock()
	return p.now()
}

// Order lists the hosts that new work with these rules may go to, in the order in which it should try them, starting with the one that is next.
func (p *Placer) Order(ctx context.Context, rules protocol.HostRules) []Host {
	now := p.lockFresh(ctx)
	defer p.mu.Unlock()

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
	for i, h := range p.hosts {
		r := p.hostReadings[i]
		if reasonFor(h, r, now, rules) != "" {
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
	// Work with rules sees only some of the hosts, so what it finds best says nothing about the next work without rules.
	plain := len(rules.NodeSelector) == 0 && len(rules.Tolerations) == 0
	if len(scored) == 0 {
		if plain {
			p.chosen = false
		}
		return nil
	}
	first := p.next
	if !nextValid || nextScore-bestScore > switchMargin {
		first = bestID
	}
	if plain {
		p.next, p.chosen = first, true
	}
	if len(scored) <= 32 {
		for i := 1; i < len(scored); i++ {
			cur := scored[i]
			j := i - 1
			for j >= 0 && cur.score < scored[j].score {
				scored[j+1] = scored[j]
				j--
			}
			scored[j+1] = cur
		}
	} else {
		slices.SortStableFunc(scored, func(a, b scoredHost) int {
			return cmp.Compare(a.score, b.score)
		})
	}

	out := make([]Host, len(scored))
	nextIdx := -1
	for i, s := range scored {
		if s.host.ID == first {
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
		r.load, r.at, r.known = load, now, true
		p.chooseLocked(now)
	}
}

// Status lists all hosts with their load, and why they get no work that has no rules.
func (p *Placer) Status(ctx context.Context) protocol.PlacementStatus {
	return p.status(ctx, nil)
}

// StatusFor is Status for work with these rules. A host that such work may never go to says so even while it is offline, as far as its labels and taints were read before, so that nobody waits for it.
func (p *Placer) StatusFor(ctx context.Context, rules protocol.HostRules) protocol.PlacementStatus {
	return p.status(ctx, &rules)
}

func (p *Placer) status(ctx context.Context, rules *protocol.HostRules) protocol.PlacementStatus {
	now := p.lockFresh(ctx)
	defer p.mu.Unlock()
	p.chooseLocked(now)
	n := len(p.hosts)
	st := protocol.PlacementStatus{Hosts: make([]protocol.PlacementHost, n)}
	loads := make([]protocol.HostLoad, 0, n)
	for i, h := range p.hosts {
		r := p.hostReadings[i]
		out := protocol.PlacementHost{ID: h.ID, ServerID: h.ServerID, Name: h.Name, Next: p.chosen && p.next == h.ID}
		never := ""
		if rules == nil {
			out.Reason = reasonFor(h, r, now, anyWork)
		} else {
			if r != nil && r.known {
				never = mismatch(r, *rules)
			}
			out.Reason = cmp.Or(never, reasonFor(h, r, now, *rules))
		}
		if r != nil && (!r.at.IsZero() || never != "") {
			loads = append(loads, r.load)
			out.Load = &loads[len(loads)-1]
		}
		st.Hosts[i] = out
	}
	return st
}
