//go:build !js

package prwatch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// checkDesk stands in for the sessions that hear of failed checks.
type checkDesk struct {
	mu     sync.Mutex
	off    bool
	busy   bool
	refuse error
	sent   []string
	gaveUp []string
}

func (d *checkDesk) checks() Checks {
	return Checks{
		Enabled: func() bool { d.mu.Lock(); defer d.mu.Unlock(); return !d.off },
		Ready:   func(string) bool { d.mu.Lock(); defer d.mu.Unlock(); return !d.busy },
		Send: func(_, _, text string) error {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.refuse == nil {
				d.sent = append(d.sent, text)
			}
			return d.refuse
		},
		GiveUp: func(_, _, text string) error {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.gaveUp = append(d.gaveUp, text)
			return nil
		},
		Hanging: time.Hour,
	}
}

func (d *checkDesk) set(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fn()
}

func (d *checkDesk) counts() (sent, gaveUp int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.sent), len(d.gaveUp)
}

// checkWatch drives the reads of one change request by hand.
type checkWatch struct {
	*testing.T
	*Watches
	desk *checkDesk
	st   protocol.ChangeRequestStatus
}

func newCheckWatch(t *testing.T, own bool) *checkWatch {
	t.Helper()
	c := &checkWatch{T: t, desk: &checkDesk{}, st: protocol.ChangeRequestStatus{State: "open", HeadSha: "aaa", ChecksState: "pending", Checks: check("build", "pending", "lint", "pending")}}
	c.Watches = New(Deps{
		HomeDir:  t.TempDir(),
		Poller:   git.NewChangeRequestPoller(), // not started: the test reads
		IsActive: func(string) bool { return true },
		Deliver:  func(string, string) error { return nil },
		Checks:   c.desk.checks(),
		Read: func(context.Context, string, string) (protocol.ChangeRequestSnapshot, error) {
			return protocol.ChangeRequestSnapshot{ChangeRequestStatus: c.st}, nil
		},
	})
	t.Cleanup(c.Watches.Close)
	if _, err := c.subscribe(context.Background(), "s", prURL, own); err != nil {
		t.Fatal(err)
	}
	return c
}

// check lists checks as pairs of an ID and a state. A second run of the same commit has other IDs, such as "build/2".
func check(pairs ...string) (out []protocol.ChangeRequestCheck) {
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, protocol.ChangeRequestCheck{ID: pairs[i], Name: strings.TrimSuffix(pairs[i], "/2"), URL: "https://ci.example/" + pairs[i], State: pairs[i+1]})
	}
	return out
}

// reads gives the watches a read of the change request and expects this many reports and notes since the start.
func (c *checkWatch) reads(head, state string, checks []protocol.ChangeRequestCheck, sent, gaveUp int) {
	c.Helper()
	c.st.HeadSha, c.st.ChecksState, c.st.Checks = head, state, checks
	c.again(sent, gaveUp)
}

func (c *checkWatch) again(sent, gaveUp int) {
	c.Helper()
	c.apply(prURL, protocol.ChangeRequestSnapshot{ChangeRequestStatus: c.st})
	// A report leaves on a goroutine of its own. One too many shows after the same time.
	time.Sleep(30 * time.Millisecond)
	if s, g := c.desk.counts(); s != sent || g != gaveUp {
		c.Fatalf("%d reports and %d notes that it gave up, want %d and %d: %q", s, g, sent, gaveUp, c.desk.sent)
	}
}

func TestFailedChecksAreReportedOncePerRun(t *testing.T) {
	c := newCheckWatch(t, true)
	c.reads("aaa", "pending", check("build", "failed", "lint", "pending"), 0, 0)
	c.reads("aaa", "failed", check("build", "failed", "lint", "failed", "docs", "neutral"), 1, 0)
	text := c.desk.sent[0]
	for _, want := range []string{"aaa", "acme/widgets #42", prURL, "- build (https://ci.example/build)", "- lint (https://ci.example/lint)", "fix it", "report 1 of 3"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "docs") {
		t.Errorf("a check that did not fail is in the report:\n%s", text)
	}
	c.again(1, 0)
	// The same commit fails in another run.
	c.reads("aaa", "pending", check("build/2", "pending", "lint/2", "pending"), 1, 0)
	c.reads("aaa", "failed", check("build/2", "failed", "lint/2", "passed"), 2, 0)
	// A cancelled run says nothing about the commit, and neither does one that never started.
	c.reads("bbb", "failed", check("build", "neutral"), 2, 0)
	c.reads("ccc", "neutral", nil, 2, 0)
}

func TestFailedChecksStopAfterThreeTries(t *testing.T) {
	c := newCheckWatch(t, true)
	fail := func(head string, sent, gaveUp int) {
		t.Helper()
		c.reads(head, "failed", check("build", "failed"), sent, gaveUp)
	}
	fail("a", 1, 0)
	fail("b", 2, 0)
	fail("c", 3, 0)
	if !strings.Contains(c.desk.sent[2], "report 3 of 3. After it") {
		t.Errorf("the last report does not say so:\n%s", c.desk.sent[2])
	}
	fail("d", 3, 1)
	fail("e", 3, 1)
	if note := c.desk.gaveUp[0]; !strings.Contains(note, "after 3 tries") || !strings.Contains(note, "- build") {
		t.Errorf("the note says:\n%s", note)
	}
	// Once the user takes part, the session hears of the failure that it was not told of.
	c.UserWrote("someone else")
	c.again(3, 1)
	c.UserWrote("s")
	c.again(4, 1)
	fail("f", 5, 1)
	// Checks that pass start the count over too.
	c.reads("g", "passed", check("build", "passed"), 5, 1)
	fail("h", 6, 1)
	if !strings.Contains(c.desk.sent[5], "report 1 of 3") {
		t.Errorf("the count did not start over:\n%s", c.desk.sent[5])
	}
}

func TestFailedChecksWaitForTheSession(t *testing.T) {
	c := newCheckWatch(t, true)
	c.desk.set(func() { c.desk.busy = true })
	c.reads("old", "failed", check("build", "failed"), 0, 0)
	// It pushes while it works: what failed before is no longer worth a word.
	c.reads("new", "pending", check("build", "pending"), 0, 0)
	c.desk.set(func() { c.desk.busy = false })
	c.again(0, 0)
	c.reads("new", "failed", check("build", "failed"), 1, 0)
	if text := c.desk.sent[0]; !strings.Contains(text, "commit new") {
		t.Errorf("the report is about another commit:\n%s", text)
	}

	// A session that takes up work at the last moment hears of it later, and that is not a try.
	c.desk.set(func() { c.desk.refuse = errors.New("busy") })
	c.reads("newer", "failed", check("build", "failed"), 1, 0)
	c.desk.set(func() { c.desk.refuse = nil })
	c.again(2, 0)
	if !strings.Contains(c.desk.sent[1], "report 2 of 3") {
		t.Errorf("the failed report counted:\n%s", c.desk.sent[1])
	}
}

func TestFailedChecksOfAHangingRun(t *testing.T) {
	c := newCheckWatch(t, true)
	c.deps.Checks.Hanging = 100 * time.Millisecond
	c.reads("aaa", "failed", check("build", "failed", "lint", "pending"), 0, 0)
	time.Sleep(120 * time.Millisecond)
	c.again(1, 0)
	if text := c.desk.sent[0]; !strings.Contains(text, "not ended yet:\n- lint") {
		t.Errorf("the report does not name what still runs:\n%s", text)
	}
}

func TestFailedChecksSwitchedOff(t *testing.T) {
	c := newCheckWatch(t, true)
	c.desk.set(func() { c.desk.off = true })
	c.reads("aaa", "failed", check("build", "failed"), 0, 0)
	c.desk.set(func() { c.desk.off = false })
	c.again(1, 0)
}

func TestFailedChecksOfAnotherOnesChangeRequest(t *testing.T) {
	c := newCheckWatch(t, false)
	c.reads("aaa", "failed", check("build", "failed"), 1, 0)
	if text := c.desk.sent[0]; strings.Contains(text, "fix it") {
		t.Errorf("a session is asked to repair a change request it only watches:\n%s", text)
	}
}

// What a session that watches with the tool is told in the answer is not told again. One that opened the change request was not told.
func TestFailedChecksBeforeTheWatch(t *testing.T) {
	for own, reports := range map[bool]int{false: 0, true: 1} {
		c := newCheckWatch(t, own)
		if _, err := c.Unsubscribe("s", prURL); err != nil {
			t.Fatal(err)
		}
		c.st.ChecksState, c.st.Checks = "failed", check("build", "failed")
		if _, err := c.subscribe(context.Background(), "s", prURL, own); err != nil {
			t.Fatal(err)
		}
		c.again(reports, 0)
	}
}

func TestReportsOutliveTheDaemon(t *testing.T) {
	c := newCheckWatch(t, true)
	c.reads("aaa", "failed", check("build", "failed"), 1, 0)
	c.reads("bbb", "failed", check("build", "failed"), 2, 0)
	c.Watches.Close()
	c.Watches = New(c.deps)
	t.Cleanup(c.Watches.Close)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	c.again(2, 0)
	c.reads("ccc", "failed", check("build", "failed"), 3, 0)
	c.reads("ddd", "failed", check("build", "failed"), 3, 1)
	if !slices.ContainsFunc(c.groups[prURL].Watchers, func(wt watcher) bool { return wt.Own && wt.Checks.GaveUp }) {
		t.Error("the watch lost what it knew")
	}
}
