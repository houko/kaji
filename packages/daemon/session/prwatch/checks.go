//go:build !js

package prwatch

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MaxCheckReports is how often in a row a session hears that the checks of one change request failed. They start over once the checks pass or the user writes to the session.
const MaxCheckReports = 3

// DefaultHangingChecks is how long failed checks wait for the ones that still run before they are reported without them.
const DefaultHangingChecks = 30 * time.Minute

// Checks reports failed checks to sessions. A failure is not part of the digest of other changes: it is told once per run, when every check has ended, and to a session that has nothing else to do, so what it hears is about the newest commit.
type Checks struct {
	// Enabled is the user's switch.
	Enabled func() bool
	// Ready reports whether a session can start with a report now: it neither works nor waits for something.
	Ready func(sessionID string) bool
	// Send starts a turn of the session with text. It fails when the session is not ready any more.
	Send func(sessionID, name, text string) error
	// GiveUp notes in the session's conversation that failures are not reported to it any more.
	GiveUp func(sessionID, name, text string) error
	// Hanging replaces DefaultHangingChecks when it is set.
	Hanging time.Duration
}

// checkReports is what a session was told about the checks of a change request.
type checkReports struct {
	// Head and Failed are the commit and the IDs of its failed checks that the session knows of.
	Head    string   `json:"head,omitempty"`
	Failed  []string `json:"failed,omitempty"`
	Tries   int      `json:"tries,omitempty"`
	GaveUp  bool     `json:"gaveUp,omitempty"`
	version int      // changes with every report, so that one that could not be sent is taken back only if nothing came after it
}

// knownChecks are the reports of a session that has just seen st, so that only a later failure is news.
func knownChecks(st protocol.ChangeRequestStatus) *checkReports {
	r := &checkReports{Head: st.HeadSha}
	for _, c := range st.Checks {
		if c.State == "failed" {
			r.Failed = append(r.Failed, c.ID)
		}
	}
	return r
}

func (r *checkReports) knows(head string, failed []protocol.ChangeRequestCheck) bool {
	return r.Head == head && !slices.ContainsFunc(failed, func(c protocol.ChangeRequestCheck) bool { return !slices.Contains(r.Failed, c.ID) })
}

// followChecksLocked reports the failed checks of g to the sessions that watch it. It runs after every read, so a session that was busy hears of them after its turn, about the commit that is the head by then.
func (w *Watches) followChecksLocked(g *group, now time.Time) {
	c := w.deps.Checks
	st := g.Snapshot
	if c.Send == nil || st.State != "open" {
		return
	}
	if st.ChecksState == "passed" {
		w.startOverLocked(func(at *group, _ watcher) bool { return at == g })
		return
	}
	var failed, running []protocol.ChangeRequestCheck
	for _, check := range st.Checks {
		switch check.State {
		case "failed":
			failed = append(failed, check)
		case "pending":
			running = append(running, check)
		}
	}
	if len(failed) == 0 {
		g.failingHead = ""
		return
	}
	if g.failingHead != st.HeadSha {
		g.failingHead, g.failingSince = st.HeadSha, now
	}
	hanging := c.Hanging
	if hanging <= 0 {
		hanging = DefaultHangingChecks
	}
	if len(running) > 0 && now.Sub(g.failingSince) < hanging || !c.Enabled() {
		return
	}
	name := git.DescribeChangeRequest(g.URL)
	changed := false
	for i := range g.Watchers {
		wt := &g.Watchers[i]
		was := wt.Checks
		if was == nil {
			was = &checkReports{}
		}
		if was.GaveUp || was.knows(st.HeadSha, failed) || !c.Ready(wt.SessionID) {
			continue
		}
		next := *was
		next.version++
		sessionID, before, version := wt.SessionID, *was, next.version
		deliver, text := c.Send, ""
		if was.Tries >= MaxCheckReports {
			next.GaveUp = true
			deliver, text = c.GiveUp, gaveUpText(g.URL, name, failed)
		} else {
			next.Head, next.Failed, next.Tries = st.HeadSha, knownChecks(st).Failed, was.Tries+1
			text = failedChecksText(g.URL, name, st.HeadSha, failed, running, wt.Own, next.Tries)
		}
		// It is written down before it is sent: a daemon that stops in between must not send it twice.
		wt.Checks, changed = &next, true
		url := g.URL
		go func() {
			if err := deliver(sessionID, name, text); err != nil {
				w.deps.Logf("prwatch: failed checks of %s to %s: %v", url, sessionID, err)
				w.takeBackChecks(url, sessionID, version, before)
			}
		}()
	}
	if changed {
		if err := w.persistLocked(); err != nil {
			w.deps.Logf("prwatch: persist %s: %v", g.URL, err)
		}
	}
}

// takeBackChecks forgets a report that did not reach its session, so the next read sends it again.
func (w *Watches) takeBackChecks(url, sessionID string, version int, before checkReports) {
	w.mu.Lock()
	defer w.mu.Unlock()
	g, ok := w.groups[url]
	if !ok || w.closed {
		return
	}
	for i := range g.Watchers {
		if wt := &g.Watchers[i]; wt.SessionID == sessionID && wt.Checks != nil && wt.Checks.version == version {
			before.version = version + 1
			wt.Checks = &before
			if err := w.persistLocked(); err != nil {
				w.deps.Logf("prwatch: persist %s: %v", url, err)
			}
			return
		}
	}
}

// UserWrote starts the count of a session's reports over, because the user has taken part since.
func (w *Watches) UserWrote(sessionID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.startOverLocked(func(_ *group, wt watcher) bool { return wt.SessionID == sessionID })
	}
}

func (w *Watches) startOverLocked(matches func(*group, watcher) bool) {
	changed := false
	for _, g := range w.groups {
		for i := range g.Watchers {
			wt := &g.Watchers[i]
			if wt.Checks == nil || wt.Checks.Tries == 0 && !wt.Checks.GaveUp || !matches(g, *wt) {
				continue
			}
			next := *wt.Checks
			next.Tries, next.GaveUp = 0, false
			wt.Checks, changed = &next, true
		}
	}
	if !changed {
		return
	}
	if err := w.persistLocked(); err != nil {
		w.deps.Logf("prwatch: persist: %v", err)
	}
}

func checkLines(checks []protocol.ChangeRequestCheck) string {
	var b strings.Builder
	for _, c := range checks {
		b.WriteString("\n- " + c.Name)
		if c.URL != "" {
			b.WriteString(" (" + c.URL + ")")
		}
	}
	return b.String()
}

func failedChecksText(url, name, head string, failed, running []protocol.ChangeRequestCheck, own bool, try int) string {
	text := fmt.Sprintf("Checks failed on commit %s of %s (%s):%s", head, name, url, checkLines(failed))
	if len(running) > 0 {
		text += "\n\nThese have not ended yet:" + checkLines(running)
	}
	if own {
		text += "\n\nFind out why, fix it, then commit and push to its branch. If your change is not the cause, as with an outage or a flaky test, say so and stop."
	}
	if try == MaxCheckReports {
		return text + fmt.Sprintf("\n\nThis is report %d of %d. After it, Kaji does not start this session for failed checks again until they pass or the user writes to it.", try, MaxCheckReports)
	}
	return text + fmt.Sprintf("\n\nThis is report %d of %d.", try, MaxCheckReports)
}

func gaveUpText(url, name string, failed []protocol.ChangeRequestCheck) string {
	return fmt.Sprintf("The checks of %s (%s) still fail after %d tries:%s\n\nKaji does not start this session for them again until they pass or you write to it.", name, url, MaxCheckReports, checkLines(failed))
}
