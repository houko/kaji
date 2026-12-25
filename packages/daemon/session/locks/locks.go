//go:build !js

// Package locks lets the sessions of one daemon take turns on what they cannot share: merging into a repository's main branch, a device, a port. A lock is advisory. A session that has to wait ends its turn and is woken by a message once the lock is its own, so nobody polls.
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

// Deps wires the table to persistence, the sessions and the repositories.
type Deps struct {
	Load   func() (map[string][]byte, error)
	Save   func(key string, data []byte) error
	Delete func(key string) error
	// Session returns the latest snapshot of a session.
	Session func(sessionID string) (protocol.SessionSnapshot, bool)
	// Deliver sends the session a message about the lock called name; it starts a turn when the session is idle.
	Deliver func(sessionID, event, name, text string) error
	// RepoRoot returns the main checkout of the repository containing cwd, the same for all its worktrees.
	RepoRoot      func(ctx context.Context, cwd string) (string, bool)
	IdleLimit     time.Duration
	SweepInterval time.Duration
	Logf          func(format string, args ...any)
}

type claim struct {
	SessionID string    `json:"sessionId"`
	Reason    string    `json:"reason,omitempty"`
	Since     time.Time `json:"since"`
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
	sessionID, event, name, text string
	// granted is the key of the lock the message hands over.
	granted string
}

// Table holds every lock of the daemon. Sessions are never read, nor messages sent, with mu held: both can call back into the table.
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

// Start restores the saved locks, dropping the claims of sessions that are gone, and starts checking for idle holders.
func (t *Table) Start() error {
	saved, err := t.deps.Load()
	if err != nil {
		return err
	}
	sessions := make(map[string]bool)
	t.mu.Lock()
	for key, data := range saved {
		var l lock
		if err := json.Unmarshal(data, &l); err != nil {
			t.deps.Logf("locks: read %s: %v", key, err)
			continue
		}
		t.locks[key] = &l
		for _, c := range append([]claim{l.Holder}, l.Queue...) {
			sessions[c.SessionID] = true
		}
		if l.Holder.Untold {
			t.grantedLocked(key, &l)
		}
	}
	t.mu.Unlock()
	for id := range sessions {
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

func (t *Table) active(sessionID string) bool {
	snap, ok := t.deps.Session(sessionID)
	return ok && !snap.Archived && snap.Status != protocol.SessionStatusClosed
}

// target resolves the lock a request names.
func (t *Table) target(ctx context.Context, req protocol.SessionLockRequest) (string, lock, error) {
	if name := strings.TrimSpace(req.Resource); name != "" {
		return "resource:" + strings.ToLower(name), lock{Name: name}, nil
	}
	cwd := strings.TrimSpace(req.Cwd)
	if cwd == "" && req.SessionID != "" {
		snap, _ := t.deps.Session(req.SessionID)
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

// Acquire gives the session the lock, or a place in its queue. Asking again is harmless and updates the reason.
func (t *Table) Acquire(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockAcquireResult, error) {
	if !t.active(req.SessionID) {
		return protocol.SessionLockAcquireResult{}, errors.New("locks belong to sessions: the session is unknown or no longer active")
	}
	key, fresh, err := t.target(ctx, req)
	if err != nil {
		return protocol.SessionLockAcquireResult{}, err
	}
	res, held, err := t.acquire(key, fresh, req)
	if err != nil {
		return protocol.SessionLockAcquireResult{}, err
	}
	res.Lock = t.describe(held)
	switch {
	case res.Acquired:
		res.Guidance = "The lock is yours. Release it as soon as the work it covers is done, also when that work fails."
	case res.Position > 0:
		res.Guidance = "Another session holds the lock. End your turn now without starting the work: you get a message when the lock is yours. Do not poll. To stop waiting, release the lock."
	default:
		res.Guidance = "Another session holds the lock and you are not waiting for it."
	}
	return res, nil
}

func (t *Table) acquire(key string, fresh lock, req protocol.SessionLockRequest) (protocol.SessionLockAcquireResult, lock, error) {
	var res protocol.SessionLockAcquireResult
	id, reason := req.SessionID, strings.TrimSpace(req.Reason)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return res, lock{}, errors.New("the daemon is stopping")
	}
	l := t.locks[key]
	if l != nil {
		if l.Holder.SessionID == id {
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
	// A session never waits while it holds a lock, so sessions cannot end up waiting for each other.
	holds := ""
	for _, o := range t.locks {
		if o.position(id) >= 0 {
			return res, lock{}, fmt.Errorf("you are waiting for the lock on %s: end your turn to get it, or release it first to leave its queue", o.Name)
		}
		if o.Holder.SessionID == id {
			holds = o.Name
		}
	}
	mine := claim{SessionID: id, Reason: reason, Since: time.Now().UTC()}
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
		return res, lock{}, fmt.Errorf("another session holds the lock on %s, and you cannot wait for it while you hold the one on %s: release that first", l.Name, holds)
	}
	l.Queue = append(l.Queue, mine)
	t.saveLocked(key, l)
	res.Position = len(l.Queue)
	return res, l.copy(), nil
}

// Release gives up the session's lock or its place in the queue. Without a session it is the user's release, which takes the lock from its holder and tells it.
func (t *Table) Release(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockReleaseResult, error) {
	key, named, err := t.target(ctx, req)
	if err != nil {
		return protocol.SessionLockReleaseResult{}, err
	}
	res := protocol.SessionLockReleaseResult{Name: named.Name}
	t.mu.Lock()
	if l := t.locks[key]; l != nil && !t.closed {
		if req.SessionID == "" {
			t.notifyLocked(notice{sessionID: l.Holder.SessionID, event: protocol.SessionNotificationLockLost, name: l.Name,
				text: fmt.Sprintf("The user released your lock on %s. Do not continue the work it covered before you acquire the lock again.", l.Name)})
			t.promoteLocked(key, l)
			res.Released = true
		} else {
			res.Released = t.dropLocked(key, l, req.SessionID)
		}
	}
	if l := t.locks[key]; l != nil && res.Released {
		res.Next = &protocol.SessionLockClaim{SessionID: l.Holder.SessionID, Reason: l.Holder.Reason, Since: l.Holder.Since}
	}
	t.mu.Unlock()
	if res.Next != nil {
		snap, _ := t.deps.Session(res.Next.SessionID)
		res.Next.Title = snap.Title
	}
	return res, nil
}

// List returns every held lock, sorted by name.
func (t *Table) List() []protocol.SessionLock {
	t.mu.Lock()
	held := make([]lock, 0, len(t.locks))
	for _, l := range t.locks {
		held = append(held, l.copy())
	}
	t.mu.Unlock()
	slices.SortFunc(held, func(a, b lock) int {
		return strings.Compare(a.Name+"\x00"+a.Repo, b.Name+"\x00"+b.Repo)
	})
	out := make([]protocol.SessionLock, 0, len(held))
	for _, l := range held {
		out = append(out, t.describe(l))
	}
	return out
}

// Waiting returns the name of the lock the session waits for, until the message that it got the lock has reached it.
func (t *Table) Waiting(sessionID string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range t.locks {
		if l.position(sessionID) >= 0 || (l.Holder.SessionID == sessionID && l.Holder.Untold) {
			return l.Name, true
		}
	}
	return "", false
}

// SessionUpdated follows a session's state: an archived or closed one gives up its claims, and a working one is not idle.
func (t *Table) SessionUpdated(snap protocol.SessionSnapshot) {
	if snap.Archived || snap.Status == protocol.SessionStatusClosed {
		t.Drop(snap.ID)
		return
	}
	if !working(snap) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range t.locks {
		if l.Holder.SessionID == snap.ID {
			l.idleSince = time.Time{}
		}
	}
}

// Drop gives up everything a session holds or waits for.
func (t *Table) Drop(sessionID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	for key, l := range t.locks {
		t.dropLocked(key, l, sessionID)
	}
}

func working(snap protocol.SessionSnapshot) bool {
	return snap.Status == protocol.SessionStatusRunning || snap.Status == protocol.SessionStatusInitializing
}

// sweep moves on the locks whose holder is gone, or has been idle for the limit while others wait.
func (t *Table) sweep(now time.Time) {
	t.mu.Lock()
	holders := make(map[string]string, len(t.locks))
	for key, l := range t.locks {
		holders[key] = l.Holder.SessionID
	}
	t.mu.Unlock()
	for key, id := range holders {
		snap, _ := t.deps.Session(id)
		active := t.active(id)
		t.mu.Lock()
		l := t.locks[key]
		switch {
		case t.closed || l == nil || l.Holder.SessionID != id:
		case !active:
			t.promoteLocked(key, l)
		case working(snap) || len(l.Queue) == 0:
			l.idleSince = time.Time{}
		case l.idleSince.IsZero():
			l.idleSince = now
		case now.Sub(l.idleSince) >= t.deps.IdleLimit:
			t.notifyLocked(notice{sessionID: id, event: protocol.SessionNotificationLockLost, name: l.Name,
				text: fmt.Sprintf("Your lock on %s went to the next session, as you were idle for %d minutes while others waited. Do not continue the work it covered before you acquire the lock again. If that work is done, there is nothing to do.", l.Name, int(t.deps.IdleLimit.Minutes()))})
			t.promoteLocked(key, l)
		}
		t.mu.Unlock()
	}
}

func (l *lock) position(sessionID string) int {
	return slices.IndexFunc(l.Queue, func(c claim) bool { return c.SessionID == sessionID })
}

func (l *lock) copy() lock {
	out := *l
	out.Queue = slices.Clone(l.Queue)
	return out
}

func (t *Table) describe(l lock) protocol.SessionLock {
	show := func(c claim) protocol.SessionLockClaim {
		snap, _ := t.deps.Session(c.SessionID)
		return protocol.SessionLockClaim{SessionID: c.SessionID, Title: snap.Title, Reason: c.Reason, Since: c.Since}
	}
	out := protocol.SessionLock{Name: l.Name, Repo: l.Repo, Holder: show(l.Holder)}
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

// dropLocked removes the session from a lock and reports whether it had a claim on it.
func (t *Table) dropLocked(key string, l *lock, sessionID string) bool {
	if l.Holder.SessionID == sessionID {
		t.promoteLocked(key, l)
		return true
	}
	i := l.position(sessionID)
	if i < 0 {
		return false
	}
	l.Queue = slices.Delete(l.Queue, i, i+1)
	t.saveLocked(key, l)
	return true
}

// promoteLocked hands the lock to the next session in the queue, or forgets it when nobody waits.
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
	t.notifyLocked(notice{sessionID: l.Holder.SessionID, event: protocol.SessionNotificationLockGranted, name: l.Name, text: text, granted: key})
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
			if l := t.locks[n.granted]; l == nil || l.Holder.SessionID != n.sessionID || !l.Holder.Untold {
				// Given up again before the message went out.
				continue
			}
		}
		t.mu.Unlock()
		err := t.deps.Deliver(n.sessionID, n.event, n.name, n.text)
		t.mu.Lock()
		if err != nil {
			t.deps.Logf("locks: tell %s about %s: %v", n.sessionID, n.name, err)
		}
		l := t.locks[n.granted]
		if n.granted == "" || l == nil || l.Holder.SessionID != n.sessionID {
			continue
		}
		if err != nil {
			// A session that cannot be woken would keep the lock for good.
			t.promoteLocked(n.granted, l)
			continue
		}
		l.Holder.Untold = false
		t.saveLocked(n.granted, l)
	}
	t.draining = false
}
