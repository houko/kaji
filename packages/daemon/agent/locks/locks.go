//go:build !js

// Package locks lets the agents of one daemon take turns on what they cannot share: merging into a repository's main branch, a device, a port. A lock is advisory. An agent that has to wait ends its turn and is woken by a message once the lock is its own, so nobody polls.
package locks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// DefaultIdleLimit is how long a holder may sit without a running turn while others wait before the lock moves on.
	DefaultIdleLimit = 15 * time.Minute
	// DefaultSweepInterval is how often holders are checked against the idle limit.
	DefaultSweepInterval = 30 * time.Second
)

// Deps wires the table to persistence, the agents and the repositories.
type Deps struct {
	Load   func() (map[string][]byte, error)
	Save   func(key string, data []byte) error
	Delete func(key string) error
	// Agent returns the latest snapshot of an agent.
	Agent func(agentID string) (protocol.AgentSnapshot, bool)
	// Deliver sends the agent a message about the lock called name; it starts a turn when the agent is idle.
	Deliver func(agentID, event, name, text string) error
	// RepoRoot returns the main checkout of the repository containing cwd, the same for all its worktrees.
	RepoRoot      func(ctx context.Context, cwd string) (string, bool)
	IdleLimit     time.Duration
	SweepInterval time.Duration
	Logf          func(format string, args ...any)
}

type claim struct {
	AgentID string    `json:"agentId"`
	Reason  string    `json:"reason,omitempty"`
	Since   time.Time `json:"since"`
	// Untold marks a holder that got the lock from the queue and has not received the message saying so, which a restart then repeats.
	Untold bool `json:"untold,omitempty"`
}

type lock struct {
	Name   string  `json:"name"`
	Repo   string  `json:"repo,omitempty"`
	Holder claim   `json:"holder"`
	Queue  []claim `json:"queue,omitempty"`
	// idleSince is when the holder was first seen without a running turn; zero while it works.
	idleSince time.Time
}

type notice struct {
	agentID, event, name, text string
	// granted is the key of the lock the message hands over.
	granted string
}

// Table holds every lock of the daemon. Agents are never read, nor messages sent, with mu held: both can call back into the table.
type Table struct {
	deps Deps

	mu       sync.Mutex
	locks    map[string]*lock
	notices  []notice
	draining bool
	closed   bool
	stop     chan struct{}
	wg       sync.WaitGroup
}

// New creates the table; call Start to restore saved locks.
func New(deps Deps) *Table {
	if deps.IdleLimit <= 0 {
		deps.IdleLimit = DefaultIdleLimit
	}
	if deps.SweepInterval <= 0 {
		deps.SweepInterval = DefaultSweepInterval
	}
	if deps.Logf == nil {
		deps.Logf = func(string, ...any) {}
	}
	return &Table{deps: deps, locks: make(map[string]*lock), stop: make(chan struct{})}
}

// Start restores the saved locks, dropping the claims of agents that are gone, and starts checking for idle holders.
func (t *Table) Start() error {
	saved, err := t.deps.Load()
	if err != nil {
		return err
	}
	agents := make(map[string]bool)
	t.mu.Lock()
	for key, data := range saved {
		var l lock
		if err := json.Unmarshal(data, &l); err != nil {
			t.deps.Logf("locks: read %s: %v", key, err)
			continue
		}
		t.locks[key] = &l
		for _, c := range append([]claim{l.Holder}, l.Queue...) {
			agents[c.AgentID] = true
		}
		if l.Holder.Untold {
			t.grantedLocked(key, &l)
		}
	}
	t.mu.Unlock()
	for id := range agents {
		if !t.active(id) {
			t.Drop(id)
		}
	}
	t.wg.Go(func() {
		tick := time.NewTicker(t.deps.SweepInterval)
		defer tick.Stop()
		for {
			select {
			case <-t.stop:
				return
			case <-tick.C:
				t.sweep(time.Now())
			}
		}
	})
	return nil
}

// Close stops the checks and waits for a message being sent. Locks and unsent grants stay saved for the next start.
func (t *Table) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	close(t.stop)
	t.mu.Unlock()
	t.wg.Wait()
}

func (t *Table) active(agentID string) bool {
	snap, ok := t.deps.Agent(agentID)
	return ok && !snap.Archived && snap.Status != protocol.AgentStatusClosed
}

// target resolves the lock a request names.
func (t *Table) target(ctx context.Context, req protocol.AgentLockRequest) (string, lock, error) {
	if name := strings.TrimSpace(req.Resource); name != "" {
		return "resource:" + strings.ToLower(name), lock{Name: name}, nil
	}
	cwd := strings.TrimSpace(req.Cwd)
	if cwd == "" && req.AgentID != "" {
		snap, _ := t.deps.Agent(req.AgentID)
		cwd = snap.Cwd
	}
	if cwd == "" {
		return "", lock{}, errors.New("name a resource or a folder of the repository to lock")
	}
	root, ok := t.deps.RepoRoot(ctx, cwd)
	if !ok {
		return "", lock{}, fmt.Errorf("%s is not in a Git repository; name a resource to lock instead", cwd)
	}
	return "repo:" + root, lock{Name: filepath.Base(root), Repo: root}, nil
}

// Acquire gives the agent the lock, or a place in its queue. Asking again is harmless and updates the reason.
func (t *Table) Acquire(ctx context.Context, req protocol.AgentLockRequest) (protocol.AgentLockAcquireResult, error) {
	if !t.active(req.AgentID) {
		return protocol.AgentLockAcquireResult{}, errors.New("locks belong to agents: the agent is unknown or no longer active")
	}
	key, fresh, err := t.target(ctx, req)
	if err != nil {
		return protocol.AgentLockAcquireResult{}, err
	}
	res, held, err := t.acquire(key, fresh, req)
	if err != nil {
		return protocol.AgentLockAcquireResult{}, err
	}
	res.Lock = t.describe(held)
	switch {
	case res.Acquired:
		res.Guidance = "The lock is yours. Release it as soon as the work it covers is done, also when that work fails."
	case res.Position > 0:
		res.Guidance = "Another agent holds the lock. End your turn now without starting the work: you get a message when the lock is yours. Do not poll. To stop waiting, release the lock."
	default:
		res.Guidance = "Another agent holds the lock and you are not waiting for it."
	}
	return res, nil
}

func (t *Table) acquire(key string, fresh lock, req protocol.AgentLockRequest) (protocol.AgentLockAcquireResult, lock, error) {
	var res protocol.AgentLockAcquireResult
	id, reason := req.AgentID, strings.TrimSpace(req.Reason)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return res, lock{}, errors.New("the daemon is stopping")
	}
	l := t.locks[key]
	if l != nil {
		if l.Holder.AgentID == id {
			if reason != "" {
				l.Holder.Reason = reason
				t.saveLocked(key, l)
			}
			res.Acquired = true
			return res, l.copy(), nil
		}
		if i := l.position(id); i >= 0 {
			if reason != "" {
				l.Queue[i].Reason = reason
				t.saveLocked(key, l)
			}
			res.Position = i + 1
			return res, l.copy(), nil
		}
	}
	// An agent never waits while it holds a lock, so agents cannot end up waiting for each other.
	holds := ""
	for _, o := range t.locks {
		if o.position(id) >= 0 {
			return res, lock{}, fmt.Errorf("you are waiting for the lock on %s: end your turn to get it, or release it first to leave its queue", o.Name)
		}
		if o.Holder.AgentID == id {
			holds = o.Name
		}
	}
	mine := claim{AgentID: id, Reason: reason, Since: time.Now().UTC()}
	if l == nil {
		fresh.Holder = mine
		t.locks[key] = &fresh
		t.saveLocked(key, &fresh)
		res.Acquired = true
		return res, fresh.copy(), nil
	}
	if req.NoWait {
		return res, l.copy(), nil
	}
	if holds != "" {
		return res, lock{}, fmt.Errorf("another agent holds the lock on %s, and you cannot wait for it while you hold the one on %s: release that first", l.Name, holds)
	}
	l.Queue = append(l.Queue, mine)
	t.saveLocked(key, l)
	res.Position = len(l.Queue)
	return res, l.copy(), nil
}

// Release gives up the agent's lock or its place in the queue. Without an agent it is the user's release, which takes the lock from its holder and tells it.
func (t *Table) Release(ctx context.Context, req protocol.AgentLockRequest) (protocol.AgentLockReleaseResult, error) {
	key, named, err := t.target(ctx, req)
	if err != nil {
		return protocol.AgentLockReleaseResult{}, err
	}
	res := protocol.AgentLockReleaseResult{Name: named.Name}
	t.mu.Lock()
	if l := t.locks[key]; l != nil && !t.closed {
		if req.AgentID == "" {
			t.notifyLocked(notice{agentID: l.Holder.AgentID, event: protocol.AgentNotificationLockLost, name: l.Name,
				text: fmt.Sprintf("The user released your lock on %s. Do not continue the work it covered before you acquire the lock again.", l.Name)})
			t.promoteLocked(key, l)
			res.Released = true
		} else {
			res.Released = t.dropLocked(key, l, req.AgentID)
		}
	}
	if l := t.locks[key]; l != nil && res.Released {
		res.Next = &protocol.AgentLockClaim{AgentID: l.Holder.AgentID, Reason: l.Holder.Reason, Since: l.Holder.Since}
	}
	t.mu.Unlock()
	if res.Next != nil {
		snap, _ := t.deps.Agent(res.Next.AgentID)
		res.Next.Title = snap.Title
	}
	return res, nil
}

// List returns every held lock, sorted by name.
func (t *Table) List() []protocol.AgentLock {
	t.mu.Lock()
	held := make([]lock, 0, len(t.locks))
	for _, l := range t.locks {
		held = append(held, l.copy())
	}
	t.mu.Unlock()
	slices.SortFunc(held, func(a, b lock) int {
		return strings.Compare(a.Name+"\x00"+a.Repo, b.Name+"\x00"+b.Repo)
	})
	out := make([]protocol.AgentLock, 0, len(held))
	for _, l := range held {
		out = append(out, t.describe(l))
	}
	return out
}

// Waiting returns the name of the lock the agent waits for, until the message that it got the lock has reached it.
func (t *Table) Waiting(agentID string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range t.locks {
		if l.position(agentID) >= 0 || (l.Holder.AgentID == agentID && l.Holder.Untold) {
			return l.Name, true
		}
	}
	return "", false
}

// AgentUpdated follows an agent's state: an archived or closed one gives up its claims, and a working one is not idle.
func (t *Table) AgentUpdated(snap protocol.AgentSnapshot) {
	if snap.Archived || snap.Status == protocol.AgentStatusClosed {
		t.Drop(snap.ID)
		return
	}
	if !working(snap) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range t.locks {
		if l.Holder.AgentID == snap.ID {
			l.idleSince = time.Time{}
		}
	}
}

// Drop gives up everything an agent holds or waits for.
func (t *Table) Drop(agentID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	for key, l := range t.locks {
		t.dropLocked(key, l, agentID)
	}
}

func working(snap protocol.AgentSnapshot) bool {
	return snap.Status == protocol.AgentStatusRunning || snap.Status == protocol.AgentStatusInitializing
}

// sweep moves on the locks whose holder is gone, or has been idle for the limit while others wait.
func (t *Table) sweep(now time.Time) {
	t.mu.Lock()
	holders := make(map[string]string, len(t.locks))
	for key, l := range t.locks {
		holders[key] = l.Holder.AgentID
	}
	t.mu.Unlock()
	for key, id := range holders {
		snap, _ := t.deps.Agent(id)
		active := t.active(id)
		t.mu.Lock()
		l := t.locks[key]
		switch {
		case t.closed || l == nil || l.Holder.AgentID != id:
		case !active:
			t.promoteLocked(key, l)
		case working(snap) || len(l.Queue) == 0:
			l.idleSince = time.Time{}
		case l.idleSince.IsZero():
			l.idleSince = now
		case now.Sub(l.idleSince) >= t.deps.IdleLimit:
			t.notifyLocked(notice{agentID: id, event: protocol.AgentNotificationLockLost, name: l.Name,
				text: fmt.Sprintf("Your lock on %s went to the next agent, as you were idle for %d minutes while others waited. Do not continue the work it covered before you acquire the lock again. If that work is done, there is nothing to do.", l.Name, int(t.deps.IdleLimit.Minutes()))})
			t.promoteLocked(key, l)
		}
		t.mu.Unlock()
	}
}

func (l *lock) position(agentID string) int {
	return slices.IndexFunc(l.Queue, func(c claim) bool { return c.AgentID == agentID })
}

func (l *lock) copy() lock {
	out := *l
	out.Queue = slices.Clone(l.Queue)
	return out
}

func (t *Table) describe(l lock) protocol.AgentLock {
	show := func(c claim) protocol.AgentLockClaim {
		snap, _ := t.deps.Agent(c.AgentID)
		return protocol.AgentLockClaim{AgentID: c.AgentID, Title: snap.Title, Reason: c.Reason, Since: c.Since}
	}
	out := protocol.AgentLock{Name: l.Name, Repo: l.Repo, Holder: show(l.Holder)}
	for _, c := range l.Queue {
		out.Queue = append(out.Queue, show(c))
	}
	return out
}

func (t *Table) saveLocked(key string, l *lock) {
	data, err := json.Marshal(l)
	if err == nil {
		err = t.deps.Save(key, data)
	}
	if err != nil {
		t.deps.Logf("locks: save %s: %v", key, err)
	}
}

// dropLocked removes the agent from a lock and reports whether it had a claim on it.
func (t *Table) dropLocked(key string, l *lock, agentID string) bool {
	if l.Holder.AgentID == agentID {
		t.promoteLocked(key, l)
		return true
	}
	i := l.position(agentID)
	if i < 0 {
		return false
	}
	l.Queue = slices.Delete(l.Queue, i, i+1)
	t.saveLocked(key, l)
	return true
}

// promoteLocked hands the lock to the next agent in the queue, or forgets it when nobody waits.
func (t *Table) promoteLocked(key string, l *lock) {
	if len(l.Queue) == 0 {
		delete(t.locks, key)
		if err := t.deps.Delete(key); err != nil {
			t.deps.Logf("locks: forget %s: %v", key, err)
		}
		return
	}
	l.Holder = l.Queue[0]
	l.Holder.Since = time.Now().UTC()
	l.Holder.Untold = true
	l.Queue = slices.Delete(l.Queue, 0, 1)
	l.idleSince = time.Time{}
	t.saveLocked(key, l)
	t.grantedLocked(key, l)
}

func (t *Table) grantedLocked(key string, l *lock) {
	text := fmt.Sprintf("The lock on %s is yours now. Things may have changed while you waited, so check the current state first (for a repository, fetch and rebase). Release the lock as soon as the work it covers is done, also when that work fails.", l.Name)
	if l.Holder.Reason != "" {
		text += "\n\nYou asked for it for: " + l.Holder.Reason
	}
	t.notifyLocked(notice{agentID: l.Holder.AgentID, event: protocol.AgentNotificationLockGranted, name: l.Name, text: text, granted: key})
}

// notifyLocked queues a message; one goroutine sends them in order, outside mu.
func (t *Table) notifyLocked(n notice) {
	t.notices = append(t.notices, n)
	if t.draining || t.closed {
		return
	}
	t.draining = true
	t.wg.Go(t.drain)
}

func (t *Table) drain() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.notices) > 0 && !t.closed {
		n := t.notices[0]
		t.notices[0] = notice{}
		t.notices = t.notices[1:]
		if len(t.notices) == 0 {
			t.notices = nil
		}
		if n.granted != "" {
			if l := t.locks[n.granted]; l == nil || l.Holder.AgentID != n.agentID || !l.Holder.Untold {
				// Given up again before the message went out.
				continue
			}
		}
		t.mu.Unlock()
		err := t.deps.Deliver(n.agentID, n.event, n.name, n.text)
		t.mu.Lock()
		if err != nil {
			t.deps.Logf("locks: tell %s about %s: %v", n.agentID, n.name, err)
		}
		l := t.locks[n.granted]
		if n.granted == "" || l == nil || l.Holder.AgentID != n.agentID {
			continue
		}
		if err != nil {
			// An agent that cannot be woken would keep the lock for good.
			t.promoteLocked(n.granted, l)
			continue
		}
		l.Holder.Untold = false
		t.saveLocked(n.granted, l)
	}
	t.draining = false
}
