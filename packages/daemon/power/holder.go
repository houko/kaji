//go:build !js

// Package power keeps the daemon's host awake while sessions work (Orca's agent-awake-service and T3 Code's KeepAwake) and tells background pollers when the host runs on battery or in a low-power mode (T3 Code's BackgroundPolicy).
package power

import (
	"log/slog"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// ReleaseDelay keeps the assertion briefly after the last lease ends, so a session finishing one turn and starting the next, or a schedule handing over to its session, does not drop and respawn it.
	ReleaseDelay = 30 * time.Second
	// retryMin and retryMax bound the backoff between attempts to take an assertion that failed, that is only partial, or whose helper process exited.
	retryMin = 5 * time.Second
	retryMax = 5 * time.Minute
)

// Assertion is a held OS sleep assertion. Release drops it and may be called once. Partial reports that a desktop on the computer can still put it to sleep: the Holder keeps such an assertion and goes on asking for a better one.
type Assertion interface {
	Release()
	Partial() bool
}

// AcquireFunc takes an OS sleep assertion. Linux and Windows return one only once the system has granted it. macOS returns one as soon as its helper caffeinate has started, which macOS does not refuse. lost is called, from another goroutine, when the assertion ends without Release (its helper process exited).
type AcquireFunc func(lost func(error)) (Assertion, error)

// afterFunc runs fn after d; the returned func cancels it, as time.AfterFunc's Stop does.
type afterFunc func(d time.Duration, fn func()) func() bool

// Holder keeps the host awake according to a protocol.KeepAwakeMode: always for on, never for off, and while any lease is held for session. Leases are keyed ("session:<id>", "schedule-run:<id>", "workflow-run:<id>"), so repeated updates for the same work count once.
type Holder struct {
	mu       sync.Mutex
	mode     protocol.KeepAwakeMode
	leases   map[string]struct{}
	held     Assertion
	heldAt   time.Time
	err      string
	closed   bool
	onChange func(protocol.KeepAwakeStatus)

	// releaseGen and retryGen invalidate a scheduled release or retry that was canceled after its timer fired.
	releaseGen  uint64
	retryGen    uint64
	stopRelease func() bool
	stopRetry   func() bool
	retryDelay  time.Duration

	acquire   AcquireFunc
	after     afterFunc
	delay     time.Duration
	supported bool
}

// NewHolder returns a Holder in mode that takes real OS assertions, or those of acquire unless it is nil. onChange, if set, hears every change of the status, outside the Holder's lock.
func NewHolder(mode protocol.KeepAwakeMode, acquire AcquireFunc, onChange func(protocol.KeepAwakeStatus)) *Holder {
	supported := true
	if acquire == nil {
		acquire, supported = acquireAssertion, assertionSupported
	}
	return newHolder(mode, acquire, func(d time.Duration, fn func()) func() bool { return time.AfterFunc(d, fn).Stop }, ReleaseDelay, supported, onChange)
}

// NewDisplayHolder returns a Holder that keeps the display on, and with it the lock screen away, while it has leases. It does not follow the keep-awake setting, which is about sleep.
func NewDisplayHolder() *Holder {
	return newHolder(protocol.KeepAwakeSession, acquireDisplayAssertion, func(d time.Duration, fn func()) func() bool { return time.AfterFunc(d, fn).Stop }, ReleaseDelay, assertionSupported, nil)
}

func newHolder(mode protocol.KeepAwakeMode, acquire AcquireFunc, after afterFunc, delay time.Duration, supported bool, onChange func(protocol.KeepAwakeStatus)) *Holder {
	h := &Holder{
		mode:      mode,
		leases:    make(map[string]struct{}),
		onChange:  onChange,
		acquire:   acquire,
		after:     after,
		delay:     delay,
		supported: supported,
	}
	h.update(func() {})
	return h
}

// SetMode switches the mode; off releases at once, on holds at once.
func (h *Holder) SetMode(mode protocol.KeepAwakeMode) {
	h.mu.Lock()
	if h.mode == mode {
		h.mu.Unlock()
		return
	}
	before := h.statusLocked()
	h.mode = mode
	h.reconcileLocked()
	after := h.statusLocked()
	notify := h.onChange
	h.mu.Unlock()
	if notify != nil && before != after {
		notify(after)
	}
}

// Set takes the lease key while active is true and drops it otherwise.
func (h *Holder) Set(key string, active bool) {
	h.mu.Lock()
	_, exists := h.leases[key]
	if active == exists {
		h.mu.Unlock()
		return
	}
	// Fast path: when already holding an assertion in session mode and the lease count stays > 0,
	// neither wanted state nor held status can change.
	if active {
		prevLen := len(h.leases)
		h.leases[key] = struct{}{}
		if prevLen > 0 && h.held != nil && h.mode == protocol.KeepAwakeSession && !h.closed && h.supported {
			h.mu.Unlock()
			return
		}
	} else {
		delete(h.leases, key)
		if len(h.leases) > 0 && h.held != nil && h.mode == protocol.KeepAwakeSession && !h.closed && h.supported {
			h.mu.Unlock()
			return
		}
	}
	notify := h.onChange
	var before protocol.KeepAwakeStatus
	if notify != nil {
		before = h.statusLocked()
	}
	h.reconcileLocked()
	if notify == nil {
		h.mu.Unlock()
		return
	}
	after := h.statusLocked()
	h.mu.Unlock()
	if before != after {
		notify(after)
	}
}

// Leases reports how many leases are held.
func (h *Holder) Leases() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.leases)
}

// Status reports the mode and whether the assertion is held.
func (h *Holder) Status() protocol.KeepAwakeStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.statusLocked()
}

// Close releases the assertion and stops reacting to leases; the daemon calls it as it stops.
func (h *Holder) Close() {
	h.update(func() { h.closed = true })
}

func (h *Holder) statusLocked() protocol.KeepAwakeStatus {
	return protocol.KeepAwakeStatus{Mode: h.mode, Active: h.held != nil, Partial: h.held != nil && h.held.Partial(), Supported: h.supported, Error: h.err}
}

func (h *Holder) wantLocked() bool {
	// A platform that cannot hold the computer awake, a phone's, never tries, rather than failing and retrying for as long as the daemon runs.
	if h.closed || !h.supported {
		return false
	}
	switch h.mode {
	case protocol.KeepAwakeOn:
		return true
	case protocol.KeepAwakeSession:
		return len(h.leases) > 0
	}
	return false
}

// update applies change and reconciles the assertion with the wanted state, reporting a status change after unlocking.
func (h *Holder) update(change func()) {
	h.mu.Lock()
	before := h.statusLocked()
	change()
	h.reconcileLocked()
	after := h.statusLocked()
	notify := h.onChange
	h.mu.Unlock()
	if notify != nil && before != after {
		notify(after)
	}
}

func (h *Holder) reconcileLocked() {
	if h.wantLocked() {
		h.cancelReleaseLocked()
		if (h.held == nil || h.held.Partial()) && h.stopRetry == nil {
			h.takeLocked()
		}
		return
	}
	h.cancelRetryLocked()
	h.err = ""
	if h.held == nil {
		return
	}
	// Leaving session mode's last lease waits out the release delay; switching off, or closing, releases at once.
	if h.mode == protocol.KeepAwakeSession && !h.closed {
		if h.stopRelease == nil {
			h.releaseGen++
			gen := h.releaseGen
			h.stopRelease = h.after(h.delay, func() { h.update(func() { h.releaseAfterDelay(gen) }) })
		}
		return
	}
	h.cancelReleaseLocked()
	h.releaseLocked()
}

func (h *Holder) releaseAfterDelay(gen uint64) {
	if gen != h.releaseGen || h.stopRelease == nil {
		return
	}
	h.stopRelease = nil
	if !h.wantLocked() {
		h.releaseLocked()
	}
}

// takeLocked asks for an assertion, which replaces a partial one that is held. A failure leaves the partial one in place.
func (h *Holder) takeLocked() {
	var a Assertion
	a, err := h.acquire(func(err error) { h.update(func() { h.lostLocked(a, err) }) })
	if err != nil {
		slog.Warn("keep awake: could not hold sleep assertion", "err", err)
		if h.held == nil {
			h.err = err.Error()
		}
		h.scheduleRetryLocked()
		return
	}
	h.releaseLocked()
	h.held = a
	h.heldAt = time.Now()
	h.err = ""
	if a.Partial() {
		h.scheduleRetryLocked()
	}
}

// lostLocked handles an assertion that ended without Release: its helper exited, so the host may sleep again until a retry succeeds.
func (h *Holder) lostLocked(a Assertion, err error) {
	if h.held == nil || h.held != a {
		return
	}
	h.held = nil
	// A helper that dies soon after starting (caffeinate killed over and over, say) keeps backing off instead of respawning every retryMin; one that held for a while starts over.
	if time.Since(h.heldAt) >= retryMax {
		h.retryDelay = 0
	}
	msg := "keep-awake helper exited"
	if err != nil {
		msg = err.Error()
	}
	slog.Warn("keep awake: sleep assertion ended", "err", msg)
	h.err = msg
	if h.wantLocked() {
		h.scheduleRetryLocked()
	}
}

func (h *Holder) scheduleRetryLocked() {
	switch {
	case h.retryDelay == 0:
		h.retryDelay = retryMin
	case h.retryDelay < retryMax:
		h.retryDelay = min(h.retryDelay*2, retryMax)
	}
	h.retryGen++
	gen := h.retryGen
	h.stopRetry = h.after(h.retryDelay, func() {
		h.update(func() {
			if gen == h.retryGen {
				h.stopRetry = nil
			}
		})
	})
}

func (h *Holder) releaseLocked() {
	if h.held == nil {
		return
	}
	a := h.held
	h.held = nil
	a.Release()
}

func (h *Holder) cancelReleaseLocked() {
	if h.stopRelease != nil {
		h.stopRelease()
		h.stopRelease = nil
		h.releaseGen++
	}
}

func (h *Holder) cancelRetryLocked() {
	if h.stopRetry != nil {
		h.stopRetry()
		h.stopRetry = nil
		h.retryGen++
	}
	h.retryDelay = 0
}
