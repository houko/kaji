//go:build !js

package git

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ChangeRequestPoller is a bounded per-host polling loop for forge reads, ported from Paseo's createPerHostChangeRequestPoller: each observed key is read on its own interval, at most MaxPerHost reads run at once per host, failures back off exponentially, and a RateLimitError pauses every key of that host until its reset.
type ChangeRequestPoller struct {
	// Interval is the default time between successful reads of a key.
	Interval time.Duration
	// MaxBackoff caps the exponential backoff after consecutive failures.
	MaxBackoff time.Duration
	// MaxPerHost bounds concurrent reads per host.
	MaxPerHost int
	// Tick is how often due keys are checked.
	Tick time.Duration
	// InitialDelay delays the first read of a newly observed key.
	InitialDelay time.Duration
	// Stretch, when set, maps a key's interval to the wait actually used, so polls slow down while the host is on battery (power.StretchInterval).
	Stretch func(time.Duration) time.Duration

	mu       sync.Mutex
	entries  map[string]*pollEntry
	order    []string
	inFlight map[string]int
	pauses   map[string]time.Time
	cancel   context.CancelFunc
	done     chan struct{}
}

type pollEntry struct {
	key      string
	host     string
	interval time.Duration
	read     func(ctx context.Context) error
	nextDue  time.Time
	errs     int
	inFlight bool
	// started is when the last read began, and soon asks for another one after the one in flight.
	started time.Time
	soon    bool
}

// soonGap is the least time between two reads of a key that Soon causes.
const soonGap = 5 * time.Second

// NewChangeRequestPoller returns a poller with Paseo's defaults: 20s interval, 5 minute max backoff, 2 reads per host.
func NewChangeRequestPoller() *ChangeRequestPoller {
	return &ChangeRequestPoller{
		Interval:     20 * time.Second,
		MaxBackoff:   5 * time.Minute,
		MaxPerHost:   2,
		Tick:         time.Second,
		InitialDelay: 25 * time.Millisecond,
		entries:      make(map[string]*pollEntry),
		inFlight:     make(map[string]int),
		pauses:       make(map[string]time.Time),
	}
}

// Start runs the loop until Stop.
func (p *ChangeRequestPoller) Start() {
	p.mu.Lock()
	if p.cancel != nil {
		p.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.done = make(chan struct{})
	tick := p.Tick
	p.mu.Unlock()

	go func() {
		defer close(p.done)
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			p.drain(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// Stop ends the loop and waits for it; reads already running finish on their own and are discarded.
func (p *ChangeRequestPoller) Stop() {
	p.mu.Lock()
	cancel, done := p.cancel, p.done
	p.cancel = nil
	p.entries = make(map[string]*pollEntry)
	p.order = nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// Observe registers key for polling every interval (0 means p.Interval) and replaces any earlier registration of the same key. The returned func stops polling it.
func (p *ChangeRequestPoller) Observe(key, host string, interval time.Duration, read func(ctx context.Context) error) func() {
	if interval <= 0 {
		interval = p.Interval
	}
	e := &pollEntry{key: key, host: host, interval: interval, read: read, nextDue: time.Now().Add(p.InitialDelay)}
	p.mu.Lock()
	if _, ok := p.entries[key]; !ok {
		p.order = append(p.order, key)
	}
	p.entries[key] = e
	p.mu.Unlock()
	return func() { p.Unobserve(key, e) }
}

// Soon has key read at the next tick instead of after its interval, for when something is known to have changed. A key that fails or whose host is paused keeps its time.
func (p *ChangeRequestPoller) Soon(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.entries[key]
	switch {
	case e == nil || e.errs > 0:
	case e.inFlight:
		e.soon = true
	default:
		if at := e.started.Add(soonGap); at.Before(e.nextDue) {
			e.nextDue = at
		}
	}
}

// Unobserve stops polling key if it is still the registration e (nil matches any).
func (p *ChangeRequestPoller) Unobserve(key string, e *pollEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	cur, ok := p.entries[key]
	if !ok || (e != nil && cur != e) {
		return
	}
	delete(p.entries, key)
	for i, k := range p.order {
		if k == key {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
}

// Observed reports whether key is registered.
func (p *ChangeRequestPoller) Observed(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.entries[key]
	return ok
}

// Keys returns the registered keys.
func (p *ChangeRequestPoller) Keys() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.order...)
}

func (p *ChangeRequestPoller) stretch(d time.Duration) time.Duration {
	if p.Stretch == nil {
		return d
	}
	return p.Stretch(d)
}

func (p *ChangeRequestPoller) limit(host string) int {
	// After a rate limit, admit one read until it has gone through, so it uses the reset quota without competing.
	if _, paused := p.pauses[host]; paused {
		return 1
	}
	return p.MaxPerHost
}

func (p *ChangeRequestPoller) drain(ctx context.Context) {
	now := time.Now()
	p.mu.Lock()
	var due []*pollEntry
	for _, key := range p.order {
		e := p.entries[key]
		if e == nil || e.inFlight || p.inFlight[e.host] >= p.limit(e.host) {
			continue
		}
		if until, ok := p.pauses[e.host]; ok && until.After(now) {
			continue
		}
		if e.nextDue.After(now) {
			continue
		}
		e.inFlight, e.started, e.soon = true, now, false
		p.inFlight[e.host]++
		due = append(due, e)
	}
	p.mu.Unlock()
	for _, e := range due {
		go p.run(ctx, e)
	}
}

func (p *ChangeRequestPoller) run(ctx context.Context, e *pollEntry) {
	rctx, cancel := context.WithTimeout(ctx, time.Minute)
	err := e.read(rctx)
	cancel()
	// Stretch may read the power source, so it runs before the lock.
	interval := p.stretch(e.interval)
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	e.inFlight = false
	if p.inFlight[e.host]--; p.inFlight[e.host] <= 0 {
		delete(p.inFlight, e.host)
	}
	if p.entries[e.key] != e {
		return
	}
	var rl *RateLimitError
	switch {
	case errors.As(err, &rl):
		if cur, ok := p.pauses[e.host]; !ok || rl.ResetAt.After(cur) {
			p.pauses[e.host] = rl.ResetAt
		}
		e.nextDue = now.Add(e.interval)
		if rl.ResetAt.After(e.nextDue) {
			e.nextDue = rl.ResetAt
		}
	case err != nil:
		e.errs++
		backoff := interval << (e.errs - 1)
		if backoff > p.MaxBackoff || backoff <= 0 {
			backoff = p.MaxBackoff
		}
		e.nextDue = now.Add(backoff)
	default:
		e.errs = 0
		if until, ok := p.pauses[e.host]; ok && !until.After(now) {
			delete(p.pauses, e.host)
		}
		e.nextDue = now.Add(interval)
		if at := e.started.Add(soonGap); e.soon && at.Before(e.nextDue) {
			e.nextDue = at
		}
	}
	// Rotate to the back so a key that keeps failing cannot take every turn after a quota reset.
	for i, k := range p.order {
		if k == e.key {
			p.order = append(append(p.order[:i:i], p.order[i+1:]...), k)
			break
		}
	}
}
