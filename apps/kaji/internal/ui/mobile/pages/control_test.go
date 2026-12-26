//go:build !js

package pages

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlRig is the Control tab on a phone whose host answers.
type controlRig struct {
	*nsgotest.App
	t    *testing.T
	s    *state.AppState
	conn string
}

// startControl mounts the tab with spaces, one session a workspace.
func startControl(t *testing.T, sessions []protocol.SessionSnapshot, opts ...nsgotest.Option) *controlRig {
	t.Helper()
	r := &controlRig{t: t, conn: "connected"}
	r.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		r.s = s
		cx.Effect(func() {
			if s.ConnStatus.Get() != r.conn {
				cx.Untrack(func() { s.ConnStatus.Set(r.conn) })
			}
		})
		ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
		s.CompactLayout.Set(true)
		s.Shell.SelectMobileTab(state.MobileTabControl)
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		r.put(sessions)
		return core.View{Style: phone.Fill, Children: []core.Node{PhoneControl(cx, s, nil)}}
	}, append([]nsgotest.Option{nsgotest.Size(390, 844)}, opts...)...)
	r.Settle()
	r.Advance(state.CardGuard)
	return r
}

// put has the host report sessions.
func (r *controlRig) put(sessions []protocol.SessionSnapshot) {
	var spaces []protocol.Workspace
	for _, a := range sessions {
		spaces = append(spaces, protocol.Workspace{ID: a.WorkspaceID, Title: "Talk " + a.WorkspaceID, ProjectID: "kaji"})
	}
	r.s.Workspaces.Set(spaces)
	r.s.Sessions.Set(slices.Clone(sessions))
}

func (r *controlRig) set(change func()) {
	change()
	r.Settle()
}

// order is the rows of the list from the top.
func (r *controlRig) order() []string {
	var out []string
	var walk func(v *nsgotest.View)
	walk = func(v *nsgotest.View) {
		if id, ok := strings.CutPrefix(v.Props.TestID, "control-row-workspace:"); ok && !slices.Contains(out, id) {
			out = append(out, id)
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(r.Find("id:control-threads"))
	return out
}

func (r *controlRig) wantOrder(what string, want ...string) {
	r.t.Helper()
	if got := r.order(); !slices.Equal(got, want) {
		r.t.Fatalf("%s: rows %v, want %v", what, got, want)
	}
}

// wantOpened fails unless the conversation on top is id's, "" for none.
func (r *controlRig) wantOpened(what, id string) {
	r.t.Helper()
	got := ""
	if top := r.s.Shell.PhoneTop(); top.Page != "" {
		got = r.s.SelectedWorkspaceID.Get()
	}
	if got != id {
		r.t.Fatalf("%s: opened %q, want %q", what, got, id)
	}
}

func controlTalk(id string, minutes int, change ...func(*protocol.SessionSnapshot)) protocol.SessionSnapshot {
	a := protocol.SessionSnapshot{ID: "session-" + id, WorkspaceID: id, Provider: "claude", Status: protocol.SessionStatusIdle, LastAssistantText: "All of it is in place now. The rest follows.", UpdatedAt: time.Now().Add(-time.Duration(minutes) * time.Minute)}
	for _, c := range change {
		c(&a)
	}
	return a
}

func controlAsks(command string) func(*protocol.SessionSnapshot) {
	return func(a *protocol.SessionSnapshot) {
		a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "ask-" + a.WorkspaceID, SessionID: a.ID, ToolName: "Bash", Command: command, CreatedAt: a.UpdatedAt}}
	}
}

var controlLong = strings.Repeat("echo one two three four five six seven\n", 14)

func controlWorks(a *protocol.SessionSnapshot) {
	a.Status, a.ActiveTurnID = protocol.SessionStatusRunning, "turn"
}

func controlDone(reason string) func(*protocol.SessionSnapshot) {
	return func(a *protocol.SessionSnapshot) {
		at := a.UpdatedAt
		a.AttentionRequired, a.AttentionReason, a.AttentionTimestamp = true, reason, &at
		if reason == protocol.AttentionError {
			a.Status, a.LastError = protocol.SessionStatusError, "The build ran out of space"
		}
	}
}

func TestControlHoldsItsOrderUnderAFinger(t *testing.T) {
	sessions := []protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20), controlTalk("c", 30)}
	r := startControl(t, sessions)
	r.wantOrder("at first", "a", "b", "c")

	// The result of c would take the first place, which the finger is on.
	at := r.Find("id:control-row-workspace:a").WindowFrame()
	finger := r.Touch("id:control-row-workspace:a", core.Point{X: at.Size.Width / 2, Y: at.Size.Height / 2})
	news := slices.Clone(sessions)
	news[2] = controlTalk("c", 0, controlDone(protocol.AttentionFinished))
	r.set(func() { r.put(news) })
	r.wantOrder("with a finger on the list", "a", "b", "c")
	finger.Lift()
	r.wantOpened("a tap opens the row it was on", "a")
	r.Advance(time.Second)
	r.wantOrder("once the finger is up", "c", "a", "b")
}

func TestControlHoldsItsOrderJustAfterAScroll(t *testing.T) {
	var sessions []protocol.SessionSnapshot
	for i := range 20 {
		sessions = append(sessions, controlTalk(string(rune('a'+i)), 10+i))
	}
	r := startControl(t, sessions)
	before := r.order()
	r.DragScroll("id:control-list", core.Point{Y: 300}, 0)
	r.DragScroll("id:control-list", core.Point{}, 0)
	news := slices.Clone(sessions)
	news[2] = controlTalk("c", 0, controlDone(protocol.AttentionFinished))
	r.set(func() { r.put(news) })
	r.Advance(400 * time.Millisecond)
	r.wantOrder("back at the top, about to tap", before...)
	r.Advance(time.Second)
	if got := r.order(); got[0] != "c" {
		t.Fatalf("a moment later: rows %v, want c first", got)
	}
}

func TestControlRowThatMovedTakesNoTap(t *testing.T) {
	sessions := []protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20)}
	r := startControl(t, sessions)
	news := slices.Clone(sessions)
	news[1] = controlTalk("b", 0, controlDone(protocol.AttentionFinished))
	r.set(func() { r.put(news) })
	r.wantOrder("after b finished", "b", "a")
	r.Press("id:control-row-workspace:b")
	r.wantOpened("right after the rows changed places", "")
	r.Advance(state.CardGuard)
	r.Press("id:control-row-workspace:b")
	r.wantOpened("a moment later", "b")
}

func TestControlHoldsItsOrderWhileRead(t *testing.T) {
	var sessions []protocol.SessionSnapshot
	for i := range 20 {
		sessions = append(sessions, controlTalk(string(rune('a'+i)), 10+i))
	}
	r := startControl(t, sessions)
	before := r.order()
	r.ScrollTo("id:control-list", core.Point{Y: 300})
	news := slices.Clone(sessions)
	news[15] = controlTalk("p", 0, controlDone(protocol.AttentionFinished))
	r.set(func() { r.put(news) })
	r.Advance(time.Second)
	if got := r.order(); !slices.Equal(got, before) {
		t.Fatalf("the list moved while it was read: %v", got)
	}
	r.ScrollTo("id:control-list", core.Point{})
	r.Advance(time.Second)
	if got := r.order(); got[0] != "p" {
		t.Fatalf("back at the top the news should stand first: %v", got)
	}
}

func TestControlDeck(t *testing.T) {
	// What is too long to answer from the deck opens from it, which is where a tap shows here without a host that takes answers.
	one, two := controlTalk("a", 10, controlAsks(controlLong)), controlTalk("b", 5, controlAsks(controlLong))
	r := startControl(t, []protocol.SessionSnapshot{one, two, controlTalk("c", 30)})
	first, second := "id:control-card-"+r.s.Control.Deck.Get()[0].Key, "id:control-card-"+r.s.Control.Deck.Get()[1].Key
	if !r.Exists(first) || r.Exists(second) {
		t.Fatal("the deck should show the oldest request alone")
	}
	r.wantOrder("what the deck asks is not a row too", "c")

	r.Press("id:control-deck-next")
	r.Settle()
	if r.Exists(first) || !r.Exists(second) {
		t.Fatal("the next request did not come")
	}
	r.Press("id:request-view")
	r.wantOpened("a tap meant for the card before the one that has just come", "")
	r.Advance(time.Second)
	r.Pan(second, core.Point{X: -60}, core.Point{X: -160})
	r.Advance(time.Second)
	if !r.Exists(first) || r.Exists(second) {
		t.Fatal("swiping to the left should go on to the next, and round to the first")
	}
	r.Pan(first, core.Point{X: 60}, core.Point{X: 200})
	r.Advance(time.Second)
	if !r.Exists(first) {
		t.Fatal("nothing lies to the right")
	}
}

func TestControlStackedCardThatMovedTakesNoTap(t *testing.T) {
	one, two := controlTalk("a", 10, controlAsks(controlLong)), controlTalk("b", 5, controlAsks(controlLong))
	r := startControl(t, []protocol.SessionSnapshot{one, two})
	r.set(func() { r.s.Control.Filter.Set(state.ControlWaiting) })
	r.Advance(time.Second)
	deck := r.s.Control.Deck.Get()
	if !r.Exists("id:control-card-"+deck[0].Key) || !r.Exists("id:control-card-"+deck[1].Key) {
		t.Fatal("under Waiting every request should show")
	}
	// The first is answered elsewhere, and the second takes its place.
	r.set(func() { r.put([]protocol.SessionSnapshot{controlTalk("a", 10), two}) })
	r.Press("id:request-view")
	r.wantOpened("a card that has just moved up", "")
	r.Advance(state.CardGuard)
	r.Press("id:request-view")
	r.wantOpened("the same card a moment later", "b")
}

func TestControlTitleStaysWhole(t *testing.T) {
	for _, tag := range []string{"en", "ja", "zh-Hans"} {
		r := startControl(t, nil, nsgotest.Environment(core.Environment{Locale: tag}), nsgotest.Size(320, 640))
		title := func() float32 { return float32(r.Find("id:control-room-surface >> role:header").Bounds().Size.Width) }
		short := title()
		r.set(func() {
			r.s.Hosts.Set([]state.HostEntry{{ID: r.s.ActiveHostID.Get(), Name: "The computer in the study upstairs"}})
		})
		if got := title(); got != short {
			t.Errorf("%s: the title is %v wide beside a long name, %v beside a short one", tag, got, short)
		}
		if f := r.Find("id:open-settings").WindowFrame(); f.Origin.X+f.Size.Width > 320 {
			t.Errorf("%s: the header leaves the screen", tag)
		}
	}
}

func TestControlCardThatArrivesLeavesRowsUntapped(t *testing.T) {
	quiet := []protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20)}
	r := startControl(t, quiet)
	r.set(func() { r.put([]protocol.SessionSnapshot{quiet[0], controlTalk("b", 0, controlAsks("go test ./..."))}) })
	r.Press("id:control-row-workspace:a")
	r.wantOpened("a card has just pushed the rows down", "")
	card := "id:control-card-" + r.s.Control.Deck.Get()[0].Key
	if y := r.Find(card).WindowFrame().Origin.Y; y < 40 {
		t.Fatalf("the new card stands at %v, above what shows", y)
	}
	r.Advance(state.CardGuard)
	r.Press("id:control-row-workspace:a")
	r.wantOpened("a moment later", "a")
}

func TestControlQuietAndBusy(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20, controlWorks)})
	if r.Exists("id:control-chips") {
		t.Fatal("a quiet page needs no filters")
	}
	r.set(func() {
		r.put([]protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20, controlWorks), controlTalk("c", 1, controlDone(protocol.AttentionError))})
	})
	for id, want := range map[string]bool{"all": true, "waiting": false, "running": true, "new": false, "failed": true, "snoozed": false} {
		if got := r.Exists("id:control-chips-" + id); got != want {
			t.Errorf("chip %s shows = %v, want %v", id, got, want)
		}
	}
	r.Press("id:control-chips-running")
	r.Settle()
	r.wantOrder("under Running", "b")
	r.Press("id:control-search")
	r.Settle()
	r.Find("id:control-search-field")
	if r.Exists("id:control-chips") {
		t.Fatal("the search stands where the filters do")
	}
	r.wantOrder("before anything is typed", r.order()...)
}

func TestControlWhileTheHostIsAway(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlAsks("go test ./...")), controlTalk("b", 20, controlWorks), controlTalk("c", 30, controlDone(protocol.AttentionError))})
	r.conn = "disconnected"
	r.set(func() { r.s.ConnStatus.Set("disconnected") })
	r.Advance(time.Second)
	if len(r.s.Control.Deck.Get()) != 0 || r.Exists("id:request-allow") {
		t.Fatal("nothing can be answered while the host is away")
	}
	if r.Exists("id:control-chips-running") {
		t.Fatal("nothing is known to run while the host is away")
	}
	// A message written now waits on the phone, and has a filter of its own.
	r.set(func() {
		r.s.Outbox.Enqueue(r.s.ActiveHostID.Get(), state.OutboxEntry{ID: "m1", SessionID: "session-b", WorkspaceID: "b", Text: "Look at the size of the build"})
	})
	r.Press("id:control-chips-queued")
	r.Settle()
	r.wantOrder("under To send", "b")
	r.Press("id:control-chips-all")
	r.Settle()
	r.Advance(state.CardGuard)
	if got := r.order(); !slices.Contains(got, "a") {
		t.Fatalf("what waits should be a row: %v", got)
	}
	if r.Exists("id:control-act-workspace:c") || r.Exists("id:control-stop-workspace:b") {
		t.Fatal("nothing can be tried again or stopped while the host is away")
	}
	r.Press("id:control-row-workspace:b")
	r.wantOpened("what the phone has can still be read", "b")
}

// A message for a computer the phone does not show waits as visibly as one for the computer it shows.
func TestControlShowsWhatWaitsForAnotherHost(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10)})
	r.set(func() {
		r.s.RemoteSessions.Set(map[string]state.RemoteHost{"mini": {ID: "mini", Name: "Mini", Status: state.RemoteOffline, Workspaces: []protocol.Workspace{{ID: "m", Title: "Talk m"}}, Sessions: []protocol.SessionSnapshot{controlTalk("m", 20)}}})
		r.s.Outbox.Enqueue("mini", state.OutboxEntry{ID: "m1", SessionID: "session-m", Text: "Look at the size of the build"})
	})
	r.Press("id:control-chips-queued")
	r.Settle()
	r.wantOrder("under To send", "mini:m")
}

func TestControlTabAgainScrollsToTheTop(t *testing.T) {
	var sessions []protocol.SessionSnapshot
	for i := range 20 {
		sessions = append(sessions, controlTalk(string(rune('a'+i)), 10+i))
	}
	r := startControl(t, sessions)
	r.Advance(time.Second)
	r.ScrollTo("id:control-list", core.Point{Y: 400})
	r.set(func() { r.s.Shell.SelectMobileTab(state.MobileTabControl) })
	r.Advance(time.Second)
	if y := r.Find("id:control-list").Offset.Y; y > 1 {
		t.Fatalf("the list stands at %v after its tab was chosen again", y)
	}
}

func TestControlSwipeAndMenu(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20, controlWorks)})
	r.LongPress("id:control-row-workspace:b")
	r.Advance(time.Second)
	for id, want := range map[string]bool{"open": true, "pin": true, "later": true, "stop": true, "done": false, "read": false} {
		if got := r.Exists("id:control-menu-" + id + "-workspace:b"); got != want {
			t.Errorf("the menu of work that goes on offers %s = %v, want %v", id, got, want)
		}
	}
	r.Press("id:control-menu-open-workspace:b")
	r.wantOpened("Open", "b")
	r.set(func() { r.s.Shell.SelectMobileTab(state.MobileTabControl) })
	r.Advance(time.Second)
	r.SwipeAction("id:control-row-workspace:a", "control-snooze-workspace:a")
	r.Advance(time.Second)
	if !r.Exists("id:ws-snooze-1h-a") {
		t.Fatal("Later does not ask until when")
	}
}

func TestControlRefreshEnds(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10)})
	r.PullToRefresh("id:control-list")
	r.Advance(time.Second)
	if r.Find("id:control-list").Scroll.Refreshing {
		t.Fatal("the refresh never ends")
	}
}

func TestControlFits(t *testing.T) {
	long := "Rewrite the way the daemon keeps every provider's turns across a restart"
	for _, tag := range []string{"en", "ja", "zh-Hans"} {
		for _, scale := range []float32{1, 1.6} {
			r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlAsks("go test ./...")), controlTalk("b", 9, controlAsks("ls")), controlTalk("c", 1, controlDone(protocol.AttentionError)), controlTalk("d", 3, controlWorks)},
				nsgotest.Environment(core.Environment{Locale: tag, FontScale: scale}), nsgotest.Size(320, 640))
			r.set(func() {
				spaces := slices.Clone(r.s.Workspaces.Get())
				for i := range spaces {
					spaces[i].Title = long
				}
				r.s.Workspaces.Set(spaces)
			})
			// The host's refusal can arrive late and deal the card again: measure it once it has slid in.
			r.WaitUntil(3*time.Second, func() bool {
				r.Advance(300 * time.Millisecond)
				return r.Find("id:request-allow").WindowFrame().Origin.X < 320
			})
			for _, id := range []string{"control-search", "open-settings", "home-host", "control-chips-all", "control-deck-next", "request-allow", "request-deny", "control-row-workspace:c", "control-row-workspace:d"} {
				f := r.Find("id:" + id).WindowFrame()
				if f.Size.Width < 44 || f.Size.Height < 44 {
					t.Errorf("%s at %v: %s is %vx%v", tag, scale, id, f.Size.Width, f.Size.Height)
				}
				if id != "control-chips-all" && (f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320.5) {
					t.Errorf("%s at %v: %s leaves the screen, %v wide at %v", tag, scale, id, f.Size.Width, f.Origin.X)
				}
			}
		}
	}
}

func TestControlMovedAndFront(t *testing.T) {
	rows := func(keys ...string) (out []state.ControlRow) {
		for _, k := range keys {
			out = append(out, state.ControlRow{Key: k})
		}
		return out
	}
	deck := func(keys ...string) (out []state.ControlRequest) {
		for _, k := range keys {
			out = append(out, state.ControlRequest{Key: k})
		}
		return out
	}
	if got := controlMoved(controlView{Rows: rows("a", "b", "c")}, controlView{Rows: rows("a", "c", "b")}); !slices.Equal(got, []string{"c", "b"}) {
		t.Errorf("moved = %v", got)
	}
	if got := controlMoved(controlView{Rows: rows("a")}, controlView{Rows: rows("a"), Deck: deck("x"), Front: "x"}); !slices.Equal(got, []string{"a"}) {
		t.Errorf("a card above moves every row, got %v", got)
	}
	last := controlView{Deck: deck("x", "y", "z"), Front: "y"}
	for _, c := range []struct {
		deck []state.ControlRequest
		at   string
		want string
	}{{deck("x", "y", "z"), "", "y"}, {deck("x", "y", "z"), "x", "x"}, {deck("x", "z"), "", "z"}, {deck("x"), "", "x"}, {nil, "x", ""}} {
		if got := controlFront(last, c.deck, c.at); got != c.want {
			t.Errorf("front of %d cards = %q, want %q", len(c.deck), got, c.want)
		}
	}
}

func TestControlFirstSentence(t *testing.T) {
	for text, want := range map[string]string{
		"Both tests pass. I also cleaned up.": "Both tests pass.",
		"Done. The page now loads in 0.4 s.":  "Done. The page now loads in 0.4 s.",
		"v1.2 is out now! See it.":            "v1.2 is out now!",
		"用例都通过了。还差文档。":                        "用例都通过了。",
		"no end at all":                       "no end at all",
	} {
		if got := controlFirstSentence(text); got != want {
			t.Errorf("first sentence of %q = %q, want %q", text, got, want)
		}
	}
}

func TestControlWhenAndDoing(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 41, 0, 0, time.Local)
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		for _, c := range []struct {
			at   time.Time
			want string
		}{
			{now.Add(-3 * time.Minute), "9:38"}, {now.Add(-10 * time.Hour), "Yesterday"}, {now.AddDate(0, 0, -3), "Sun"}, {time.Time{}, ""},
		} {
			if got := controlWhen(cx, c.at, now); got != c.want {
				t.Errorf("when of %v = %q, want %q", c.at, got, c.want)
			}
		}
		if got := controlWhen(cx, now.AddDate(0, 0, -20), now); !strings.Contains(got, "3") {
			t.Errorf("an older day = %q", got)
		}
		call := func(d protocol.ToolCallDetail) []protocol.TimelineRow {
			return []protocol.TimelineRow{{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, Detail: &d}}}
		}
		if got := controlDoing(cx, call(protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."}), true); !strings.Contains(got, "go test ./...") {
			t.Errorf("doing = %q", got)
		}
		if got := controlDoing(cx, call(protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: `C:\src\relay\session.go`}), true); !strings.Contains(got, "session.go") || strings.Contains(got, "relay") {
			t.Errorf("doing = %q", got)
		}
		if got := controlDoing(cx, nil, true); got != "" {
			t.Errorf("doing nothing known = %q", got)
		}
		return core.Group{}
	})
}

// A mission's lead answers its host in JSON, which the row never shows.
func TestControlMissionSaysWhatItsLeadDecided(t *testing.T) {
	for _, c := range []struct {
		name string
		m    protocol.StudioMission
		want string
	}{
		{"a new round", protocol.StudioMission{Phase: "review", StrategyUsed: true, Strategy: &protocol.StudioStrategy{Action: "propose", Reason: "Search is slow", Brief: "Index the notes"}}, "Index the notes"},
		{"only a reason", protocol.StudioMission{Phase: "review", StrategyUsed: true, Strategy: &protocol.StudioStrategy{Action: "hold", Reason: "Search is slow"}}, "Search is slow"},
		{"the round it led to", protocol.StudioMission{Phase: "review", StrategyUsed: true, NextCycle: "next", Strategy: &protocol.StudioStrategy{Action: "propose", Brief: "Index the notes"}}, ""},
		{"another answer", protocol.StudioMission{Phase: "building"}, ""},
	} {
		r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 5)})
		item := protocol.BotItem{ID: "m", Title: "Notes", Status: protocol.BotItemInProgress, Studio: &c.m}
		var got, phase string
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			row := state.ControlRow{Owner: state.ControlMission, Kind: state.AttentionIdle, Mission: item, Session: protocol.SessionSnapshot{LastAssistantText: "```json\n{\"action\":\"propose\",\"brief\":\"Index"}}
			got = controlRowState{cx: cx, controlPage: &controlPage{app: r.s}, row: func() state.ControlRow { return row }}.preview()
			phase = companydata.StudioPhase(cx, item)
			return core.Group{}
		})
		if strings.Contains(got, "{") || got == "" || !strings.Contains(got, c.want) || c.want == "" && got != phase {
			t.Errorf("%s: the row says %q", c.name, got)
		}
	}
}
