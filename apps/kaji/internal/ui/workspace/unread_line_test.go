package workspace

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// readingScene shows the conversation of the selected session, each with whatever rows the test gives it.
type readingScene struct {
	*nsgotest.App
	t     *testing.T
	state *state.AppState
	shown *core.Signal[bool]
}

const transcript = "id:reading"

func startReading(t *testing.T) *readingScene {
	t.Helper()
	s := &readingScene{t: t}
	s.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.state, s.shown = app, core.NewSignal(cx, true)
		cx.Effect(func() {
			if app.ConnStatus.Get() != "connected" {
				cx.Untrack(func() { app.ConnStatus.Set("connected") })
			}
		})
		app.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", Status: protocol.SessionStatusIdle}, {ID: "b", Status: protocol.SessionStatusIdle}, {ID: "empty", Status: protocol.SessionStatusIdle}})
		// Every row shows, as no turn folds.
		_ = app.Chat.Display.Set(string(chatview.DisplayFull))
		conversation := NewSessionConversation(cx, app, app.SelectedSessionID.Get, chat.NewConversationState(cx))
		conversation.Reading.Follow(cx, "main", s.shown.Get)
		return core.View{Style: core.Style{Height: core.Pt(500)}, Children: []core.Node{
			conversation.Viewport(cx, strings.TrimPrefix(transcript, "id:"), 600, func(*core.Scope) core.Node { return nil }, func() bool { return false }),
		}}
	}, nsgotest.Size(700, 500))
	s.set("b", 1, 1)
	return s
}

// set gives a session the rows from first to last of its history: prompts at every tenth sequence and replies between.
func (s *readingScene) set(session string, first, last int64) {
	s.t.Helper()
	var rows []protocol.TimelineRow
	for seq := first; seq <= last; seq++ {
		item := protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("Reply %d of %s.", seq, session)}
		if seq%10 == 0 {
			item = protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: fmt.Sprintf("Prompt %d", seq)}
		}
		rows = append(rows, protocol.TimelineRow{SessionID: session, Sequence: seq, Item: item})
	}
	s.Post(func() {
		s.state.TimelineSignal(session).Set(rows)
		s.state.TimelineView(session).Loaded.Set(true)
	})
	s.Settle()
}

func (s *readingScene) open(session string) {
	s.Post(func() { s.state.SelectedSessionID.Set(session) })
	s.Settle()
}

// y is where the view stands on the screen.
func (s *readingScene) y(selector string) core.Points { return s.Find(selector).WindowFrame().Origin.Y }

// line checks that the line stands right above the row with text next, whose turn may open with its speaker, "" for no line.
func (s *readingScene) line(when, next string) {
	s.t.Helper()
	lines := s.Query("id:unread-line")
	if next == "" {
		if len(lines) != 0 {
			s.t.Fatalf("%s: there is a line", when)
		}
		return
	}
	if len(lines) != 1 {
		s.t.Fatalf("%s: %d lines, want one above %q", when, len(lines), next)
	}
	if gap := s.y(transcript+" >> text:"+next) - s.y("id:unread-line"); gap <= 0 || gap > 80 {
		s.t.Fatalf("%s: %q stands %v below the line", when, next, gap)
	}
}

func (s *readingScene) atEnd(when string) {
	s.t.Helper()
	v := s.Find(transcript).Children[0]
	if v.Offset.Y+v.Frame.Size.Height < v.Content.Height-2 {
		s.t.Fatalf("%s: the transcript rests at %v of %v", when, v.Offset.Y, v.Content.Height)
	}
}

func TestUnreadLineStaysWhileTheSessionIsOpen(t *testing.T) {
	s := startReading(t)
	s.set("a", 1, 3)
	s.open("a")
	s.line("a conversation opened for the first time", "")
	s.set("a", 1, 4)
	s.line("a reply that arrives while reading", "")

	s.open("b")
	s.set("a", 1, 7)
	s.open("a")
	s.line("opened with news", "Reply 5 of a.")
	s.atEnd("opened with news")
	s.set("a", 1, 14)
	s.line("more arrives while reading", "Reply 5 of a.")
	s.atEnd("more arrives while reading")

	// Another pane in between leaves it, unless something arrived meanwhile.
	s.Post(func() { s.shown.Set(false) })
	s.Settle()
	s.Post(func() { s.shown.Set(true) })
	s.Settle()
	s.line("back from another pane", "Reply 5 of a.")
	s.Post(func() { s.shown.Set(false) })
	s.Settle()
	s.set("a", 1, 16)
	s.Post(func() { s.shown.Set(true) })
	s.Settle()
	s.line("back from another pane with news", "Reply 15 of a.")

	s.open("b")
	s.open("a")
	s.line("opened again without news", "")

	s.open("b")
	s.set("a", 1, 18)
	s.open("a")
	s.line("opened with news again", "Reply 17 of a.")
	s.open("empty")
	s.open("a")
	s.line("back from a conversation with nothing in it", "")
}

func TestUnreadLineSkipsTheUsersOwnMessages(t *testing.T) {
	s := startReading(t)
	s.set("a", 1, 9)
	s.open("a")
	s.open("b")
	s.set("a", 1, 10)
	s.open("a")
	s.line("only a message of the user's own is new", "")
	s.set("a", 1, 12)
	s.line("its answer arrives while reading", "")
	s.open("b")
	s.set("a", 1, 21)
	s.open("a")
	s.line("answers and a later message", "Reply 13 of a.")
}

func TestUnreadLineStartsWhereTheReaderStopped(t *testing.T) {
	s := startReading(t)
	s.set("a", 1, 40)
	s.open("a")
	s.Scroll(transcript, -400)
	s.Settle()
	s.set("a", 1, 44)
	s.open("b")
	s.open("a")
	s.line("rows that arrived below the reader", "Reply 41 of a.")
}

func TestUnreadLineAndOlderHistory(t *testing.T) {
	s := startReading(t)
	s.set("a", 1, 32)
	s.open("a")
	s.open("b")
	// Only the newest page is loaded, and all of it is new.
	s.set("a", 51, 90)
	s.open("a")
	s.line("the read rows are not loaded", "")
	s.atEnd("the read rows are not loaded")

	s.Scroll(transcript, -500)
	s.Settle()
	const reading = transcript + " >> text:Reply 78 of a."
	before := s.y(reading)
	s.set("a", 21, 90)
	if now := s.y(reading); math.Abs(float64(now-before)) > 1 {
		t.Fatalf("older history moved what the reader reads from %v to %v", before, now)
	}
	s.line("the read rows came with older history", "Reply 33 of a.")
}

func TestUnreadLineAfterARewind(t *testing.T) {
	s := startReading(t)
	s.set("a", 1, 8)
	s.open("a")
	s.open("b")
	// The history went back to row 5 and on from there. A rewind does not use a sequence twice.
	s.set("a", 1, 5)
	kept := slices.Clone(s.state.TimelineSignal("a").GetUntracked())
	s.set("a", 9, 12)
	s.Post(func() {
		sig := s.state.TimelineSignal("a")
		sig.Set(append(kept, sig.GetUntracked()...))
	})
	s.Settle()
	s.open("a")
	s.line("the history went back and on", "Reply 9 of a.")
}

// TestConversationShowsWhereADayBegins draws one line between a reply of the day before and the next prompt, and says when each turn was answered.
func TestConversationShowsWhereADayBegins(t *testing.T) {
	s := startReading(t)
	noon := func(daysBefore int) time.Time {
		y, m, d := s.Clock.WallTime().Local().Date()
		return time.Date(y, m, d-daysBefore, 12, 34, 0, 0, time.Local)
	}
	row := func(seq int64, kind protocol.TimelineItemType, text string, at time.Time) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "a", Sequence: seq, Timestamp: at, Item: protocol.TimelineItem{Type: kind, Text: text}}
	}
	user, reply := protocol.TimelineUserMessage, protocol.TimelineAssistantMessage
	s.Post(func() {
		s.state.TimelineSignal("a").Set([]protocol.TimelineRow{
			row(1, user, "First", noon(1)), row(2, reply, "One.", noon(1)), row(3, user, "Second", noon(0)), row(4, reply, "Two.", noon(0)),
		})
		s.state.TimelineView("a").Loaded.Set(true)
	})
	s.open("a")
	lines := s.Query(transcript + " >> id:day-line")
	if len(lines) != 1 {
		t.Fatalf("%d day lines", len(lines))
	}
	if y := lines[0].WindowFrame().Origin.Y; y < s.y(transcript+" >> text:One.") || y > s.y(transcript+" >> text:Second") {
		t.Error("the line does not stand between the two days")
	}
	var times []string
	views := s.Query(transcript + " >> id:reply-time")
	slices.SortFunc(views, func(a, b *nsgotest.View) int { return cmp.Compare(a.WindowFrame().Origin.Y, b.WindowFrame().Origin.Y) })
	for _, v := range views {
		times = append(times, v.Text)
	}
	if want := []string{locales.In("en").PhThreadYesterday("12:34"), "12:34"}; !slices.Equal(times, want) {
		t.Errorf("the replies came at %q, want %q", times, want)
	}
}
