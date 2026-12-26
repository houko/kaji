//go:build !js

package placement

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"sync/atomic"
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

type scoredIdx struct {
	idx   int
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

type refreshAskItem struct {
	id string
	r  *reading
}

func (p *Placer) askHosts(actx context.Context, cancel context.CancelFunc, toAsk []refreshAskItem, done chan struct{}) {
	var rem atomic.Int32
	rem.Store(int32(len(toAsk)))
	for _, item := range toAsk {
		go func(id string, r *reading) {
			load, err := p.src.Load(actx, id)
			p.mu.Lock()
			r.asking, r.outdated = false, protocol.IsUnsupportedRPCError(err)
			if err == nil {
				r.load, r.at, r.known = load, p.now(), true
				if r.history == nil {
					r.history = &history{}
				}
				r.history.add(&r.load, r.at)
			}
			p.mu.Unlock()
			if rem.Add(-1) == 0 {
				cancel()
				close(done)
			}
		}(item.id, item.r)
	}
}

func (p *Placer) refresh(ctx context.Context) {
	hosts := p.src.Hosts()
	var askBuf [32]refreshAskItem
	toAsk := askBuf[:0]
	if len(hosts) > len(askBuf) {
		toAsk = make([]refreshAskItem, 0, len(hosts))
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
		toAsk = append(toAsk, refreshAskItem{id: h.ID, r: r})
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
		done := make(chan struct{})
		p.askHosts(actx, cancel, toAsk, done)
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

	var stackBuf [32]scoredIdx
	var scored []scoredIdx
	if len(p.hosts) <= len(stackBuf) {
		scored = stackBuf[:0]
	} else {
		scored = make([]scoredIdx, 0, len(p.hosts))
	}

	var (
		bestHostIdx = -1
		bestScore   float64
		nextHostIdx = -1
		nextScore   float64
	)
	for i, h := range p.hosts {
		r := p.hostReadings[i]
		if reasonFor(h, r, now, rules) != "" {
			continue
		}
		score := r.load.Score
		if len(scored) == 0 || score < bestScore {
			bestHostIdx, bestScore = i, score
		}
		if p.chosen && h.ID == p.next {
			nextHostIdx, nextScore = i, score
		}
		scored = append(scored, scoredIdx{idx: i, score: score})
	}
	// Work with rules sees only some of the hosts, so what it finds best says nothing about the next work without rules.
	plain := len(rules.NodeSelector) == 0 && len(rules.Tolerations) == 0
	if len(scored) == 0 {
		if plain {
			p.chosen = false
		}
		return nil
	}
	firstHostIdx := nextHostIdx
	if nextHostIdx < 0 || nextScore-bestScore > switchMargin {
		firstHostIdx = bestHostIdx
	}
	if plain {
		p.next, p.chosen = p.hosts[firstHostIdx].ID, true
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
		slices.SortStableFunc(scored, func(a, b scoredIdx) int {
			return cmp.Compare(a.score, b.score)
		})
	}

	out := make([]Host, len(scored))
	nextPos := -1
	for i, s := range scored {
		if s.idx == firstHostIdx {
			nextPos = i
			break
		}
	}
	if nextPos > 0 {
		out[0] = p.hosts[scored[nextPos].idx]
		for i := 0; i < nextPos; i++ {
			out[i+1] = p.hosts[scored[i].idx]
		}
		for i := nextPos + 1; i < len(scored); i++ {
			out[i] = p.hosts[scored[i].idx]
		}
	} else {
		for i, s := range scored {
			out[i] = p.hosts[s.idx]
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
	n := len(p.hosts)
	st := protocol.PlacementStatus{Hosts: make([]protocol.PlacementHost, n)}
	loads := make([]protocol.HostLoad, 0, n)
	if rules == nil {
		// Fuse chooseLocked into the status pass so reasonFor runs once per host instead of twice.
		var (
			bestIdx   = -1
			bestScore float64
			nextIdx   = -1
			nextScore float64
		)
		for i, h := range p.hosts {
			r := p.hostReadings[i]
			reason := reasonFor(h, r, now, anyWork)
			if reason == "" {
				score := r.load.Score
				if bestIdx < 0 || score < bestScore {
					bestIdx, bestScore = i, score
				}
				if p.chosen && h.ID == p.next {
					nextIdx, nextScore = i, score
				}
			}
			out := protocol.PlacementHost{ID: h.ID, ServerID: h.ServerID, Name: h.Name, Reason: reason}
			if r != nil && !r.at.IsZero() {
				loads = append(loads, r.load)
				out.Load = &loads[len(loads)-1]
			}
			st.Hosts[i] = out
		}
		if bestIdx < 0 {
			p.chosen = false
		} else if nextIdx < 0 || nextScore-bestScore > switchMargin {
			p.next, p.chosen = p.hosts[bestIdx].ID, true
			st.Hosts[bestIdx].Next = true
		} else {
			st.Hosts[nextIdx].Next = true
		}
		return st
	}
	p.chooseLocked(now)
	for i, h := range p.hosts {
		r := p.hostReadings[i]
		out := protocol.PlacementHost{ID: h.ID, ServerID: h.ServerID, Name: h.Name, Next: p.chosen && p.next == h.ID}
		never := ""
		if r != nil && r.known {
			never = mismatch(r, *rules)
		}
		out.Reason = cmp.Or(never, reasonFor(h, r, now, *rules))
		if r != nil && (!r.at.IsZero() || never != "") {
			loads = append(loads, r.load)
			out.Load = &loads[len(loads)-1]
		}
		st.Hosts[i] = out
	}
	return st
}
