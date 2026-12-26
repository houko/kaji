package state

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// AnswerHold is how long an answered card shows its outcome before what follows takes its place, and answerWait how long it stays for the host to take the answer.
	AnswerHold = 700 * time.Millisecond
	answerWait = 10 * time.Second
	// CardGuard is how long a card that has just come up ignores taps, which were meant for the one before it.
	CardGuard = 400 * time.Millisecond
	// nextOffer is how long a conversation offers the next one that waits, after its own request was answered.
	nextOffer = 4 * time.Second
)

// ControlState is the phone's Control list and its decisions. It outlives the pages that show it, so the filter, and an answer still showing its outcome, are the same in the deck, in the conversation and on a tool's page.
type ControlState struct {
	app    *AppState
	Filter *core.Signal[ControlFilter]
	// Rows are every row, of every host (tracked), nil on a wide window. The tab's dot, the chips and the deck all count these.
	Rows *core.Memo[[]ControlRow]
	// Deck is the queue of decisions (ControlDeck), where an answered one keeps its place while its outcome shows. It is empty of what a host the app has lost asked.
	Deck *core.Memo[[]ControlRequest]
	// DeckAt is the Key of the card the user moved the deck to, "" for the first.
	DeckAt   *core.Signal[string]
	rowIndex *core.Memo[*controlRowIndex]
	held     *core.Signal[map[string]HeldAnswer]
	next     *core.Signal[ControlNext]
	clock    *TurnClock
	// stopNext ends the offer of next.
	stopNext func() bool
}

type controlRowIndex struct {
	rows          []ControlRow
	byKey         map[string]int
	byLocalWS     map[string]int
	byLocalMainWS map[string]int
	counts        map[ControlFilter]int
	waiting       int
}

func buildControlRowIndex(rows []ControlRow) *controlRowIndex {
	ix := &controlRowIndex{
		rows:          rows,
		byKey:         make(map[string]int, len(rows)),
		byLocalWS:     make(map[string]int, len(rows)),
		byLocalMainWS: make(map[string]int, len(rows)),
		counts:        CountControl(rows),
	}
	ix.waiting = ix.counts[ControlWaiting]
	for i := range rows {
		r := &rows[i]
		if _, exists := ix.byKey[r.Key]; !exists {
			ix.byKey[r.Key] = i
		}
		if r.HostID == "" {
			if r.Workspace.ID != "" {
				if _, exists := ix.byLocalMainWS[r.Workspace.ID]; !exists {
					ix.byLocalMainWS[r.Workspace.ID] = i
				}
			}
			for _, wsID := range r.workspaces {
				if _, exists := ix.byLocalWS[wsID]; !exists {
					ix.byLocalWS[wsID] = i
				}
			}
		}
	}
	return ix
}

// HeldAnswer is a request that was answered and still shows what with.
type HeldAnswer struct {
	Request ControlRequest
	Outcome string
	At      time.Time
}

// ControlNext is the row a conversation offers in the place of its answered request.
type ControlNext struct {
	After string // the Key of the row that was answered
	Row   ControlRow
}

func newControlState(cx *core.Scope, s *AppState) *ControlState {
	c := &ControlState{
		app:    s,
		Filter: core.NewSignal(cx, ControlAll),
		DeckAt: core.NewSignal(cx, ""),
		held:   core.NewSignalFunc(cx, map[string]HeldAnswer{}, nil),
		next:   core.NewSignalFunc(cx, ControlNext{}, nil),
		clock:  NewTurnClock(),
	}
	c.Rows = core.NewMemoFunc(cx, func() []ControlRow {
		if !s.CompactLayout.Get() {
			return nil
		}
		in := ControlInput{
			Origin: s.ActiveHostID.Get(), Workspaces: s.Workspaces.Get(), Sessions: s.Sessions.Get(), Remote: s.RemoteHosts(),
			Bots: s.Bots.Bots.Get(), Completed: s.Shell.completedWorkspaces(), Clock: c.clock, Now: cx.Now(),
		}
		if studio := s.Shell.Studio.Get(); studio != nil {
			in.Missions, in.Staff = studio.Items(), studio.Staff.Get()
		}
		return BuildControlList(in)
	}, nil)
	c.rowIndex = core.NewMemoFunc(cx, func() *controlRowIndex {
		return buildControlRowIndex(c.Rows.Get())
	}, nil)
	c.Deck = core.NewMemoFunc(cx, func() []ControlRequest {
		deck := ControlDeck(c.Rows.Get())
		if s.ConnStatus.Get() != "connected" {
			deck = slices.DeleteFunc(deck, func(r ControlRequest) bool { return r.Card.HostID == "" })
		}
		return holdDeck(deck, c.held.Get())
	}, nil)
	// The filter that has nothing left to show gives way to the whole list.
	cx.Effect(func() {
		f := c.Filter.Get()
		if f != ControlAll && len(c.Rows.Get()) > 0 && c.Counts()[f] == 0 {
			cx.Untrack(func() { c.Filter.Set(ControlAll) })
		}
	})
	return c
}

// holdDeck puts the answered requests back in deck, each in place of what its row asks next.
func holdDeck(deck []ControlRequest, held map[string]HeldAnswer) []ControlRequest {
	if len(held) == 0 {
		return deck
	}
	deck = slices.DeleteFunc(deck, func(r ControlRequest) bool {
		for _, h := range held {
			if h.Request.Row == r.Row {
				return true
			}
		}
		return false
	})
	for _, h := range held {
		deck = append(deck, h.Request)
	}
	slices.SortStableFunc(deck, func(a, b ControlRequest) int {
		if n := a.Since.Compare(b.Since); n != 0 {
			return n
		}
		return strings.Compare(a.Key, b.Key)
	})
	return deck
}

// completedWorkspaces are the active host's workspaces the user marked Done and that have not moved since (tracked).
func (sh *ShellUIState) completedWorkspaces() map[string]bool {
	if sh.completedSet != nil {
		return sh.completedSet.Get()
	}
	return sh.computeCompletedSet()
}

// Counts is how many rows each filter shows (tracked).
func (c *ControlState) Counts() map[ControlFilter]int {
	if c.rowIndex != nil {
		return c.rowIndex.Get().counts
	}
	return CountControl(c.Rows.Get())
}

// Waiting is how many rows wait on the user (tracked): what the Control tab's dot and the chip count.
func (c *ControlState) Waiting() int {
	if c.rowIndex != nil {
		return c.rowIndex.Get().waiting
	}
	return c.Counts()[ControlWaiting]
}

// Threads are the rows below the deck under the filter (tracked).
func (c *ControlState) Threads() []ControlRow {
	return ControlThreads(c.Rows.Get(), c.Filter.Get(), c.Deck.Get())
}

// Row is the row with key (tracked).
func (c *ControlState) Row(key string) (ControlRow, bool) {
	if c.rowIndex != nil {
		ix := c.rowIndex.Get()
		if i, ok := ix.byKey[key]; ok {
			return ix.rows[i], true
		}
		return ControlRow{}, false
	}
	rows := c.Rows.Get()
	for i := range rows {
		if rows[i].Key == key {
			return rows[i], true
		}
	}
	return ControlRow{}, false
}

// MainWorkspaceRow is the active host's row whose Workspace.ID matches wsID (tracked).
func (c *ControlState) MainWorkspaceRow(wsID string) (ControlRow, bool) {
	if wsID == "" {
		return ControlRow{}, false
	}
	if c.rowIndex != nil {
		ix := c.rowIndex.Get()
		if i, ok := ix.byLocalMainWS[wsID]; ok {
			return ix.rows[i], true
		}
		return ControlRow{}, false
	}
	rows := c.Rows.Get()
	for i := range rows {
		if rows[i].HostID == "" && rows[i].Workspace.ID == wsID {
			return rows[i], true
		}
	}
	return ControlRow{}, false
}

// Current is the row the selected workspace belongs to (tracked), which names the conversation: its person, bot or project.
func (c *ControlState) Current() (ControlRow, bool) {
	id := c.app.SelectedWorkspaceID.Get()
	if id == "" {
		return ControlRow{}, false
	}
	if c.rowIndex != nil {
		ix := c.rowIndex.Get()
		if i, ok := ix.byLocalWS[id]; ok {
			return ix.rows[i], true
		}
		return ControlRow{}, false
	}
	rows := c.Rows.Get()
	for i := range rows {
		if rows[i].HostID == "" && slices.Contains(rows[i].workspaces, id) {
			return rows[i], true
		}
	}
	return ControlRow{}, false
}

// WaitingElsewhere is how many rows other than the selected workspace's wait on the user (tracked).
func (c *ControlState) WaitingElsewhere() int {
	n := c.Waiting()
	if r, ok := c.Current(); ok && r.Waits() {
		n--
	}
	return n
}

// Requests are what the selected workspace's row asks (tracked), with an answered one in its place while its outcome shows.
func (c *ControlState) Requests() []ControlRequest {
	r, ok := c.Current()
	if !ok {
		return nil
	}
	held := c.held.Get()
	if len(held) == 0 {
		if len(r.Requests) == 0 {
			return nil
		}
		return r.Requests[:len(r.Requests):len(r.Requests)]
	}
	out := slices.Clone(r.Requests)
	added := false
	for _, h := range held {
		if h.Request.Row == r.Key && !slices.ContainsFunc(out, func(q ControlRequest) bool { return q.Key == h.Request.Key }) {
			out = append(out, h.Request)
			added = true
		}
	}
	if added && len(out) > 1 {
		slices.SortStableFunc(out, func(a, b ControlRequest) int { return a.Since.Compare(b.Since) })
	}
	return out
}

// Held is the answer request key was given, while its outcome shows (tracked).
func (c *ControlState) Held(key string) (HeldAnswer, bool) {
	h, ok := c.held.Get()[key]
	return h, ok
}

// Answer sends the answer to req and shows outcome in its place, for AnswerHold and until the host has taken it. A request answered already, or one whose host is away, takes none; it reports whether send went out.
func (c *ControlState) Answer(req ControlRequest, outcome string, send func() bool) bool {
	cx := c.app.Scope
	if _, ok := c.held.GetUntracked()[req.Key]; ok || req.Card.HostID == "" && c.app.ConnStatus.GetUntracked() != "connected" {
		return false
	}
	at := cx.Now()
	c.hold(func(m map[string]HeldAnswer) { m[req.Key] = HeldAnswer{Request: req, Outcome: outcome, At: at} })
	if !send() {
		c.hold(func(m map[string]HeldAnswer) { delete(m, req.Key) })
		return false
	}
	var settle func()
	// Armed under the app: a timer armed by a card's own handler would stop with the card.
	after := func(d time.Duration) { cx.Run(func() { cx.AfterFunc(d, settle) }) }
	settle = func() {
		waits := core.Untracked(cx, func() bool { return c.asks(req) })
		if waits && cx.Now().Sub(at) < answerWait {
			after(AnswerHold / 2)
			return
		}
		if waits {
			// The host refused, and the request asks again.
			cx.PlayHaptic(core.HapticWarning)
		} else {
			c.offerNext(req.Row)
		}
		c.hold(func(m map[string]HeldAnswer) { delete(m, req.Key) })
	}
	after(AnswerHold)
	return true
}

func (c *ControlState) hold(change func(map[string]HeldAnswer)) {
	next := maps.Clone(c.held.GetUntracked())
	change(next)
	c.held.Set(next)
}

// asks reports whether req still waits (tracked).
func (c *ControlState) asks(req ControlRequest) bool {
	for _, r := range c.Rows.Get() {
		if slices.ContainsFunc(r.Requests, func(q ControlRequest) bool { return q.Key == req.Key }) {
			return true
		}
	}
	return false
}

// offerNext offers the row that waited longest, other than row, once row has nothing more to ask.
func (c *ControlState) offerNext(row string) {
	cx := c.app.Scope
	var next ControlRow
	cx.Untrack(func() {
		if r, ok := c.Row(row); ok && r.Waits() {
			return
		}
		for _, req := range ControlDeck(c.Rows.Get()) {
			if req.Row != row {
				next, _ = c.Row(req.Row)
				return
			}
		}
	})
	if next.Key == "" {
		return
	}
	if c.stopNext != nil {
		c.stopNext()
	}
	c.next.Set(ControlNext{After: row, Row: next})
	cx.Run(func() { c.stopNext = cx.AfterFunc(nextOffer, func() { c.next.Set(ControlNext{}) }) })
}

// Next is the row to go on with after row, for nextOffer once row's last request was answered (tracked).
func (c *ControlState) Next(row string) (ControlRow, bool) {
	n := c.next.Get()
	return n.Row, n.Row.Key != "" && n.After == row
}

// Open shows row r: its conversation, on its own host, or the order of a mission that has none yet.
func (c *ControlState) Open(r ControlRow) {
	s := c.app
	switch {
	case r.HostID != "":
		s.OpenRemoteAttention(r.HostID, r.Workspace.ID)
	case r.Session.ID != "" && s.OpenSession(r.Session.ID):
	case r.Workspace.ID != "":
		s.SelectWorkspace(r.Workspace.ID)
	case r.Owner == ControlMission:
		s.Shell.OpenStudioOrder(r.Mission.ID)
	}
}

// Contact is the ID of row r's contact page (ShellUIState.OpenContact): its person's, or its workspace's.
func (r ControlRow) Contact() string {
	if r.Staff.ID != "" {
		return r.Staff.ID
	}
	return WorkspaceContact(r.Workspace.ID)
}

// StudioFor is the company state the compact layout shares between its pages, as long as cx lives. It keeps the last missions while the host is away.
func (sh *ShellUIState) StudioFor(cx *core.Scope) *StudioState {
	s := newStudio(cx, sh.app, true)
	sh.Studio.Set(s)
	cx.Cleanup(func() {
		if sh.Studio.GetUntracked() == s {
			sh.Studio.Set(nil)
		}
	})
	return s
}
