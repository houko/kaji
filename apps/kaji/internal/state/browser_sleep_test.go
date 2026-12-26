package state

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestUnseenPagesRest follows the pages of several tabs that nobody looks at. No view shows them here, so none is asked whether it is busy.
func TestUnseenPagesRest(t *testing.T) {
	s, app := startLinks(t, "local")
	b := s.Browser
	var ids []string
	want := func(when string, at ...int) {
		t.Helper()
		app.Settle()
		for i, id := range ids {
			if got := core.Untracked(s.Scope, func() bool { return b.Awake(id) }); got != slices.Contains(at, i) {
				t.Fatalf("%s the page of tab %d runs: %v", when, i, got)
			}
		}
	}
	show := func(i int) {
		app.Post(func() { b.Activate("ws", ids[i]) })
		app.Settle()
		app.Advance(time.Second)
	}
	app.Post(func() {
		s.ActiveNav.Set(NavWorkspace)
		s.ActivePane.Set(PaneBrowser)
		for i := range 6 {
			ids = append(ids, b.OpenTab("ws", fmt.Sprintf("https://example.com/%d", i), true, false).ID)
		}
	})
	app.Settle()
	for i := range ids {
		show(i)
	}
	want("beside the shown tab", 2, 3, 4, 5)

	show(0)
	want("after going back to one that rested", 0, 3, 4, 5)

	app.Post(func() { s.ActivePane.Set(PaneChat) })
	want("under another pane", 0, 4, 5)
	if !core.Untracked(s.Scope, b.PagesRun) {
		t.Fatal("no page runs under another pane")
	}
	app.Advance(unseenPageLasts - time.Second)
	want("shortly before the time is up", 0)
	app.Post(func() {
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "one", WorkspaceID: "ws", Status: protocol.SessionStatusRunning}})
		b.noteUse("one", ids[2])
	})
	want("with a session at work in a tab", 0, 2)
	app.Advance(2 * unseenPageLasts)
	want("long after", 2)
	app.Post(func() {
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "one", WorkspaceID: "ws", Status: protocol.SessionStatusIdle}})
	})
	want("after its turn", 2)
	app.Advance(unseenPageLasts + time.Second)
	want("in the end")
	if core.Untracked(s.Scope, b.PagesRun) {
		t.Fatal("a page still runs")
	}
}

func TestAPageGoesOnWhereItWas(t *testing.T) {
	_, b, id := newConsoleTestState(t)
	end := b.AttachWebView(id, &core.Ref{})
	b.NoteLoad(id, core.WebNavigation{URL: "http://localhost:3000/orders/7", Title: "Order 7", CanGoBack: true})
	end()
	if got, _ := b.Tab(id); got.CanGoBack || got.Title != "Order 7" || b.refs[id] != nil {
		t.Fatalf("without its web view the tab is %+v", got)
	}
	defer b.AttachWebView(id, &core.Ref{})()
	if got, _ := b.Tab(id); got.SourceURL != "http://localhost:3000/orders/7" {
		t.Fatalf("the next web view loads %q", got.SourceURL)
	}
}
