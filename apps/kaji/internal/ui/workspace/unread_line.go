package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// visit is one opening of a session's conversation: how far it was read before, and the last row it had then. Rows after opened arrive in front of the reader.
type visit struct {
	host, session string
	read          state.ReadMark
	opened        int64
}

// readingPlace follows how far the user reads the conversation on screen, and names the entry the line above its unread part goes before.
type readingPlace struct {
	conv  *sessionConversation
	visit *core.Signal[visit]
	entry *core.Memo[string]
}

func newReadingPlace(cx *core.Scope, c *sessionConversation) *readingPlace {
	r := &readingPlace{conv: c, visit: core.NewSignal(cx, visit{})}
	r.entry = core.NewMemo(cx, func() string {
		v := r.visit.Get()
		if v.read.Seq == 0 || v.session != c.sessionID() || v.host != c.app.ActiveHostID.Get() {
			return ""
		}
		rows := c.Timeline.Get()
		// The line needs a read row above it, which older history may still have to bring. After a rewind the sequences mean other rows.
		if len(rows) == 0 || rows[0].Sequence > v.read.Seq || rows[len(rows)-1].Epoch != v.read.Epoch {
			return ""
		}
		return chatview.UnreadEntry(c.projected.Get(), v.read.Seq, v.opened)
	})
	return r
}

// follow notes what the user reads while shown holds: opening the conversation places the line, and being at its end reads it. The line stays until the conversation opens again with something new, or another session's does.
func (r *readingPlace) follow(cx *core.Scope, shown func() bool) {
	c, app := r.conv, r.conv.app
	open := false
	var was visit
	cx.Effect(func() {
		now := visit{host: app.ActiveHostID.Get(), session: c.sessionID()}
		if !shown() || now.session == "" {
			open = false
			return
		}
		if now != was {
			open, was = false, now
		}
		view, conn, rows, latest := c.View.Get(), app.ConnStatus.Get(), c.Timeline.Get(), c.conv.AtLatest()
		// Until the chat holds the newest rows, the ones still to come are unread as well.
		if conn != "connected" || view == nil || !view.Loaded.Get() || view.Status.Get() != state.TimelineSynced || len(rows) == 0 {
			return
		}
		last := state.ReadMark{Epoch: rows[len(rows)-1].Epoch, Seq: rows[len(rows)-1].Sequence}
		cx.Untrack(func() {
			if !open {
				open = true
				now.read, now.opened = app.Chat.Read.At(now.session), last.Seq
				before := r.visit.GetUntracked()
				if before.host != now.host || before.session != now.session || now.read != last {
					r.visit.Set(now)
				}
			}
			if latest {
				app.Chat.Read.Set(now.session, last)
			}
		})
	})
}

// lineAbove is the line above the unread part, shown in front of the entry that opens it.
func (r *readingPlace) lineAbove(cx *core.Scope, key func() string) core.Node {
	return core.Show{When: func() bool { return r.entry.Get() == key() }, Then: func(cx *core.Scope) core.Node {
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
