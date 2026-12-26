//go:build !js

package power

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type fakeAssertion struct {
	released int
	exited   bool
	partial  bool
}

func (a *fakeAssertion) Release()      { a.released++ }
func (a *fakeAssertion) Partial() bool { return a.partial }

// fakeSpawner records assertions and lost callbacks; fail makes the next acquisitions fail, partial makes them partial.
type fakeSpawner struct {
	taken   []*fakeAssertion
	lost    []func(error)
	fail    error
	partial bool
}

func (s *fakeSpawner) acquire(lost func(error)) (Assertion, error) {
	if s.fail != nil {
		return nil, s.fail
	}
	a := &fakeAssertion{partial: s.partial}
	s.taken = append(s.taken, a)
	s.lost = append(s.lost, lost)
	return a, nil
}

// exit ends assertion i on its own, as a helper process that dies does.
func (s *fakeSpawner) exit(i int, err error) {
	s.taken[i].exited = true
	s.lost[i](err)
}

func (s *fakeSpawner) held() int {
	n := 0
	for _, a := range s.taken {
		if a.released == 0 && !a.exited {
			n++
		}
	}
	return n
}

// fakeTimers runs scheduled callbacks only when the test fires them.
type fakeTimers struct {
	mu      sync.Mutex
	pending []*fakeTimer
}

type fakeTimer struct {
	d        time.Duration
	fn       func()
	canceled bool
}

func (f *fakeTimers) after(d time.Duration, fn func()) func() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTimer{d: d, fn: fn}
	f.pending = append(f.pending, t)
	return func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		was := !t.canceled
		t.canceled = true
		return was
	}
}

// fire runs every live timer, as if its delay elapsed, and returns their delays.
func (f *fakeTimers) fire() []time.Duration {
	f.mu.Lock()
	due := f.pending
	f.pending = nil
	f.mu.Unlock()
	var ds []time.Duration
	for _, t := range due {
		if !t.canceled {
			ds = append(ds, t.d)
			t.fn()
		}
	}
	return ds
}

func newTestHolder(mode protocol.KeepAwakeMode) (*Holder, *fakeSpawner, *fakeTimers, *[]protocol.KeepAwakeStatus) {
	sp := &fakeSpawner{}
	tm := &fakeTimers{}
	var changes []protocol.KeepAwakeStatus
	h := newHolder(mode, sp.acquire, tm.after, ReleaseDelay, true, func(st protocol.KeepAwakeStatus) { changes = append(changes, st) })
	return h, sp, tm, &changes
}

func TestHolderSessionModeRefCountsLeases(t *testing.T) {
	h, sp, tm, _ := newTestHolder(protocol.KeepAwakeSession)
	if h.Status().Active || len(sp.taken) != 0 {
		t.Fatal("session mode held an assertion with no leases")
	}
	h.Set("session:a", true)
	h.Set("session:a", true) // repeated updates for one session count once
	h.Set("schedule-run:r", true)
	if !h.Status().Active || len(sp.taken) != 1 || h.Leases() != 2 {
		t.Fatalf("want one assertion for two leases, got %d assertions, %d leases", len(sp.taken), h.Leases())
	}
	h.Set("session:a", false)
	if len(tm.pending) != 0 || sp.held() != 1 {
		t.Fatal("releasing one of two leases scheduled a release")
	}
	h.Set("schedule-run:r", false)
	if !h.Status().Active || sp.held() != 1 {
		t.Fatal("the assertion was released before the debounce")
	}
	if ds := tm.fire(); len(ds) != 1 || ds[0] != ReleaseDelay {
		t.Fatalf("release delays = %v, want [%v]", ds, ReleaseDelay)
	}
	if h.Status().Active || sp.held() != 0 {
		t.Fatal("the assertion survived the debounce")
	}
}

func TestHolderDebounceKeepsAssertionAcrossTurns(t *testing.T) {
	h, sp, tm, _ := newTestHolder(protocol.KeepAwakeSession)
	h.Set("session:a", true)
	h.Set("session:a", false)
	h.Set("session:b", true) // a new turn inside the window cancels the release
	tm.fire()
	if !h.Status().Active || len(sp.taken) != 1 || sp.held() != 1 {
		t.Fatalf("a lease inside the debounce respawned or dropped the assertion: taken %d, held %d", len(sp.taken), sp.held())
	}
	h.Set("session:b", false)
	tm.fire()
	if sp.held() != 0 {
		t.Fatal("the assertion was not released after the last lease")
	}
}

func TestHolderModes(t *testing.T) {
	h, sp, _, changes := newTestHolder(protocol.KeepAwakeOff)
	h.Set("session:a", true)
	if h.Status().Active {
		t.Fatal("off mode held an assertion")
	}
	h.SetMode(protocol.KeepAwakeOn)
	h.Set("session:a", false)
	if !h.Status().Active || sp.held() != 1 {
		t.Fatal("on mode does not hold without leases")
	}
	h.SetMode(protocol.KeepAwakeOff)
	if h.Status().Active || sp.held() != 0 {
		t.Fatal("switching off did not release at once")
	}
	want := []protocol.KeepAwakeStatus{
		{Mode: protocol.KeepAwakeOn, Active: true, Supported: true},
		{Mode: protocol.KeepAwakeOff, Active: false, Supported: true},
	}
	if len(*changes) != len(want) || (*changes)[0] != want[0] || (*changes)[1] != want[1] {
		t.Fatalf("changes = %+v, want %+v", *changes, want)
	}
}

func TestHolderCloseReleases(t *testing.T) {
	h, sp, tm, _ := newTestHolder(protocol.KeepAwakeSession)
	h.Set("session:a", true)
	h.Close()
	if sp.held() != 0 || len(tm.pending) != 0 {
		t.Fatal("Close did not release at once")
	}
	h.Set("session:b", true)
	if len(sp.taken) != 1 {
		t.Fatal("a closed holder took a new assertion")
	}
}

func TestHolderRetriesAfterFailureAndLoss(t *testing.T) {
	h, sp, tm, _ := newTestHolder(protocol.KeepAwakeOn)
	sp.fail = errors.New("caffeinate not found")
	h.SetMode(protocol.KeepAwakeSession)
	h.SetMode(protocol.KeepAwakeOn)
	if len(sp.taken) != 1 {
		t.Fatalf("taken = %d, want the first assertion only", len(sp.taken))
	}

	// The helper exits on its own: the status reports it and a retry is scheduled.
	sp.exit(0, errors.New("caffeinate exited"))
	if st := h.Status(); st.Active || st.Error != "caffeinate exited" {
		t.Fatalf("status after loss = %+v", st)
	}
	sp.fail = errors.New("caffeinate not found")
	if ds := tm.fire(); len(ds) != 1 || ds[0] != retryMin {
		t.Fatalf("retry delays = %v, want [%v]", ds, retryMin)
	}
	if ds := tm.fire(); len(ds) != 1 || ds[0] != 2*retryMin {
		t.Fatalf("retry backoff = %v, want [%v]", ds, 2*retryMin)
	}
	if h.Status().Error != "caffeinate not found" {
		t.Fatalf("status error = %q", h.Status().Error)
	}
	sp.fail = nil
	tm.fire()
	if st := h.Status(); !st.Active || st.Error != "" || sp.held() != 1 {
		t.Fatalf("status after a successful retry = %+v, held %d", st, sp.held())
	}

	// A loss reported for an assertion already released is ignored.
	h.SetMode(protocol.KeepAwakeOff)
	sp.exit(1, nil)
	if st := h.Status(); st.Error != "" || len(tm.pending) != 0 {
		t.Fatalf("a stale loss changed the status: %+v", st)
	}
}

func TestHolderBacksOffWhenHelperKeepsExiting(t *testing.T) {
	h, sp, tm, _ := newTestHolder(protocol.KeepAwakeOn)
	// Each respawned helper starts and dies at once: the retries keep backing off instead of respawning every retryMin.
	want := []time.Duration{retryMin, 2 * retryMin, 4 * retryMin}
	for i, d := range want {
		sp.exit(i, errors.New("caffeinate exited"))
		if ds := tm.fire(); len(ds) != 1 || ds[0] != d {
			t.Fatalf("retry %d delays = %v, want [%v]", i, ds, d)
		}
		if !h.Status().Active {
			t.Fatalf("retry %d did not take the assertion again", i)
		}
	}
	// Switching off forgets the backoff.
	h.SetMode(protocol.KeepAwakeOff)
	h.SetMode(protocol.KeepAwakeOn)
	sp.exit(len(sp.taken)-1, nil)
	if ds := tm.fire(); len(ds) != 1 || ds[0] != retryMin {
		t.Fatalf("delays after switching off and on = %v, want [%v]", ds, retryMin)
	}
}

// TestHolderReplacesAPartialAssertion keeps asking while the system grants only a partial assertion, as logind does until the user of a daemon that started at boot logs in at the computer.
func TestHolderReplacesAPartialAssertion(t *testing.T) {
	h, sp, tm, changes := newTestHolder(protocol.KeepAwakeOff)
	sp.partial = true
	h.SetMode(protocol.KeepAwakeOn)
	partial := protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeOn, Active: true, Partial: true, Supported: true}
	if st := h.Status(); st != partial {
		t.Fatalf("status = %+v, want %+v", st, partial)
	}
	for i, d := range []time.Duration{retryMin, 2 * retryMin} {
		if ds := tm.fire(); len(ds) != 1 || ds[0] != d {
			t.Fatalf("attempt %d delays = %v, want [%v]", i, ds, d)
		}
		if h.Status() != partial || sp.held() != 1 {
			t.Fatalf("attempt %d: status %+v, held %d", i, h.Status(), sp.held())
		}
	}

	// A failed attempt leaves the partial assertion in place and says nothing.
	sp.fail = errors.New("connection closed")
	tm.fire()
	if h.Status() != partial || sp.held() != 1 {
		t.Fatalf("after a failed attempt: status %+v, held %d", h.Status(), sp.held())
	}

	sp.fail, sp.partial = nil, false
	tm.fire()
	full := partial
	full.Partial = false
	if h.Status() != full || sp.held() != 1 {
		t.Fatalf("after the system granted more: status %+v, held %d", h.Status(), sp.held())
	}
	if ds := tm.fire(); len(ds) != 0 {
		t.Fatalf("still asking with a full assertion: %v", ds)
	}
	if want := []protocol.KeepAwakeStatus{partial, full}; !slices.Equal(*changes, want) {
		t.Fatalf("changes = %+v, want %+v", *changes, want)
	}
}

func TestHolderStopsAskingOnceAPartialAssertionIsNotWanted(t *testing.T) {
	h, sp, tm, _ := newTestHolder(protocol.KeepAwakeSession)
	sp.partial = true
	h.Set("session:a", true)
	h.Set("session:a", false)
	if ds := tm.fire(); len(ds) != 1 || ds[0] != ReleaseDelay {
		t.Fatalf("delays after the last lease = %v, want [%v]", ds, ReleaseDelay)
	}
	if st := h.Status(); st.Active || st.Partial || sp.held() != 0 || len(sp.taken) != 1 {
		t.Fatalf("status %+v, held %d of %d taken", st, sp.held(), len(sp.taken))
	}
}

func TestHolderOnAnUnsupportedPlatformNeverTries(t *testing.T) {
	sp := &fakeSpawner{}
	tm := &fakeTimers{}
	h := newHolder(protocol.KeepAwakeOn, sp.acquire, tm.after, ReleaseDelay, false, func(protocol.KeepAwakeStatus) {})
	h.Set("session:a", true)
	if len(sp.taken) != 0 {
		t.Fatalf("an unsupported platform tried %d assertions", len(sp.taken))
	}
	if st := h.Status(); st.Active || st.Supported || st.Error != "" {
		t.Fatalf("status %+v, want inactive, unsupported and no error", st)
	}
}
