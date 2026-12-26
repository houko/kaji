//go:build !js

package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBrowserFollowsTheTurnOfASession has a session use the browser in one turn: its tab is watched under the conversation, and the end of the turn, a closed tab and the user's close button end that.
func TestBrowserFollowsTheTurnOfASession(t *testing.T) {
	s, app := startLinks(t, "local")
	b := s.Browser
	turn := func(status protocol.SessionStatus) {
		app.Post(func() {
			s.Sessions.Set([]protocol.SessionSnapshot{{ID: "one", WorkspaceID: "ws", Status: status}})
		})
		app.Settle()
	}
	command := func(session, name, tab string) {
		app.Post(func() {
			b.handleAutomation(protocol.BrowserAutomationRequest{RequestID: "r", SessionID: session, WorkspaceID: "ws", Command: protocol.BrowserAutomationCommand{Command: name, BrowserID: tab, URL: "https://example.com/", Width: 390, Height: 844}})
		})
		app.Settle()
	}
	last := func() string { tabs := b.Tabs.GetUntracked(); return tabs[len(tabs)-1].ID }
	watched := func() string {
		return core.Untracked(s.Scope, func() string { tab, _ := b.WatchedTab("one"); return tab.ID })
	}
	want := func(when, tab string) {
		t.Helper()
		if got := watched(); got != tab {
			t.Fatalf("%s the tab watched is %q, want %q", when, got, tab)
		}
	}

	turn(protocol.SessionStatusIdle)
	command("one", protocol.BrowserCmdNewTab, "")
	want("outside a turn", "")
	turn(protocol.SessionStatusRunning)
	command("", protocol.BrowserCmdNewTab, "")
	want("after someone else's command", "")
	command("one", protocol.BrowserCmdNewTab, "")
	first := last()
	want("after its command", first)
	app.Post(func() { s.ActivePane.Set(PaneBrowser) })
	app.Settle()
	want("while the browser shows", "")
	app.Post(func() { s.ActivePane.Set(PaneChat) })
	app.Settle()
	want("back in the conversation", first)

	app.Post(func() { b.HideWatched("one") })
	command("one", protocol.BrowserCmdResize, first)
	want("after the user closed the view", "")
	turn(protocol.SessionStatusIdle)
	if core.Untracked(s.Scope, b.InUse) {
		t.Fatal("the browser is in use after the turn")
	}
	turn(protocol.SessionStatusRunning)
	want("in a turn that has not used the browser", "")
	command("one", protocol.BrowserCmdResize, first)
	want("in the next turn", first)
	command("one", protocol.BrowserCmdCloseTab, first)
	want("after the tab closed", "")
	if core.Untracked(s.Scope, b.InUse) {
		t.Fatal("the browser is in use without a tab")
	}
}

// TestACommandLeavesTheConversationOnScreen brings the browser up for a page only where no view keeps the pages running.
func TestACommandLeavesTheConversationOnScreen(t *testing.T) {
	for _, kept := range []bool{true, false} {
		s, app := startLinks(t, "local")
		b := s.Browser
		var tab BrowserTab
		app.Post(func() {
			s.ActiveNav.Set(NavWorkspace)
			s.ActivePane.Set(PaneChat)
			s.Sessions.Set([]protocol.SessionSnapshot{{ID: "one", WorkspaceID: "ws", Status: protocol.SessionStatusRunning}})
			if kept {
				b.KeepPages()
			}
			tab = b.OpenTab("ws", "https://example.com/", false, true)
			b.handleAutomation(protocol.BrowserAutomationRequest{RequestID: "r", SessionID: "one", WorkspaceID: "ws", Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tab.ID}})
		})
		app.Settle()
		if shown := s.ActivePane.GetUntracked() == PaneBrowser; shown == kept {
			t.Fatalf("pages kept: %v, browser shown: %v", kept, shown)
		}
	}
}
