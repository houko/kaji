package state

import (
	"maps"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// browserUse is the tab a session works in during its turn.
type browserUse struct {
	tab string
	// hidden says that the user closed the small view of it.
	hidden bool
}

// noteUse records that sessionID works in a tab until its turn ends.
func (b *BrowserState) noteUse(sessionID, tabID string) {
	if core.Untracked(b.app.Scope, func() bool { return !b.inTurn(sessionID) }) {
		return
	}
	use := b.uses.GetUntracked()[sessionID]
	use.tab = tabID
	b.setUse(sessionID, use)
}

func (b *BrowserState) setUse(sessionID string, use browserUse) {
	b.uses.Update(func(m map[string]browserUse) map[string]browserUse {
		next := maps.Clone(m)
		next[sessionID] = use
		return next
	})
}

// inTurn reports whether the session runs a turn (tracked).
func (b *BrowserState) inTurn(sessionID string) bool {
	a := b.app.Session(sessionID)
	return a != nil && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing)
}

// followUses forgets what a session works in once its turn has ended or the tab is closed.
func (b *BrowserState) followUses(cx *core.Scope) {
	cx.Effect(func() {
		uses, tabs := b.uses.Get(), b.Tabs.Get()
		if len(uses) == 0 {
			return
		}
		open := make(map[string]bool, len(tabs))
		for _, t := range tabs {
			open[t.ID] = true
		}
		left := maps.Clone(uses)
		maps.DeleteFunc(left, func(sessionID string, use browserUse) bool { return !open[use.tab] || !b.inTurn(sessionID) })
		if len(left) != len(uses) {
			cx.Untrack(func() { b.uses.Set(left) })
		}
	})
}

// InUse reports whether a session works in the browser, whose pages then keep running under another pane (tracked).
func (b *BrowserState) InUse() bool { return len(b.uses.Get()) > 0 }

// WatchedTab returns the tab sessionID works in while the Browser pane does not show, unless the user closed the small view of it (tracked).
func (b *BrowserState) WatchedTab(sessionID string) (BrowserTab, bool) {
	use, ok := b.uses.Get()[sessionID]
	if !ok || use.hidden || b.app.ActivePane.Get() == PaneBrowser || b.app.SplitPane.Get() == PaneBrowser {
		return BrowserTab{}, false
	}
	for _, t := range b.Tabs.Get() {
		if t.ID == use.tab {
			return t, true
		}
	}
	return BrowserTab{}, false
}

// HideWatched closes the small view of the tab sessionID works in until its next turn.
func (b *BrowserState) HideWatched(sessionID string) {
	if use, ok := b.uses.GetUntracked()[sessionID]; ok {
		use.hidden = true
		b.setUse(sessionID, use)
	}
}

// ShowWatched opens the Browser pane at the tab sessionID works in.
func (b *BrowserState) ShowWatched(sessionID string) {
	if tab, ok := b.Tab(b.uses.GetUntracked()[sessionID].tab); ok {
		b.Activate(tab.WorkspaceID, tab.ID)
		b.revealBrowserPane(tab)
	}
}

// KeepPages says that a view keeps the pages running while InUse, until the returned function runs.
func (b *BrowserState) KeepPages() func() {
	b.keepers++
	return func() { b.keepers-- }
}

// runsUnseen reports whether the pages run although the Browser pane does not show, so that a session's command need not bring it up (untracked).
func (b *BrowserState) runsUnseen() bool {
	return b.keepers > 0 && core.Untracked(b.app.Scope, b.InUse)
}
