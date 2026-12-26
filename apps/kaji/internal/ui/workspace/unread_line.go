package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// readingPlace follows how far the user reads the conversation on screen, and names the entry the line above its unread part goes before.
type readingPlace struct {
	conv    *SessionConversation
	visit   *core.Signal[state.ReadVisit]
	entry   *core.Memo[string]
	isEntry func(string) bool
}

func newReadingPlace(cx *core.Scope, c *SessionConversation) *readingPlace {
	r := &readingPlace{conv: c, visit: core.NewSignal(cx, state.ReadVisit{})}
	r.entry = core.NewMemo(cx, func() string {
		v := r.visit.Get()
		if v.Read == 0 || v.Session != c.SessionID() || v.Host != c.App.ActiveHostID.Get() {
			return ""
		}
		rows := c.Timeline.Get()
		// The line needs a read row above it, which older history may still have to bring.
		if len(rows) == 0 || rows[0].Sequence > v.Read {
			return ""
		}
		return chatview.UnreadEntry(c.projected.Get(), v.Read, v.Opened)
	})
	r.isEntry = core.NewSelector(cx, r.entry.Get)
	return r
}

// follow notes what the user reads at place, the main chat or the split, while shown holds: opening the conversation places the line, and being at its end reads it. The line stays until the conversation opens again with something new, or another session's does.
func (r *readingPlace) follow(cx *core.Scope, place string, shown func() bool) {
	c, app := r.conv, r.conv.App
	open := false
	host, session := "", ""
	cx.Effect(func() {
		if h, id := app.ActiveHostID.Get(), c.SessionID(); h != host || id != session {
			open, host, session = false, h, id
			if id != "" {
				app.Chat.Read.Enter(place, id)
			}
		}
		if !shown() || session == "" {
			open = false
			return
		}
		view, conn, rows, latest := c.View.Get(), app.ConnStatus.Get(), c.Timeline.Get(), c.Conv.AtLatest()
		// Until the chat holds the newest rows, the ones still to come are unread as well.
		if conn != "connected" || view == nil || !view.Loaded.Get() || view.Status.Get() != state.TimelineSynced || len(rows) == 0 {
			return
		}
		last := rows[len(rows)-1].Sequence
		cx.Untrack(func() {
			if !open {
				open = true
				r.visit.Set(app.Chat.Read.Open(place, session, last))
			}
			if latest {
				app.Chat.Read.Set(session, last)
			}
		})
	})
}

// lineAbove is the line above the unread part, shown in front of the entry that opens it.
func (r *readingPlace) lineAbove(cx *core.Scope, key func() string) core.Node {
	return core.Show{When: func() bool {
		k := key()
		return k != "" && r.isEntry(k)
	}, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		rule := func() core.Node {
			return core.View{Style: core.Style{Height: core.Pt(1), FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }}
		}
		return core.View{TestID: "unread-line", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(0, 8), Margin: core.Edges{Bottom: 14}}, Children: []core.Node{
			rule(),
			theme.Textf(func() string { return locales.ChatUnreadLine(cx) }, 12, ui.Medium, colors.Muted),
			rule(),
		}}
	}}
}
