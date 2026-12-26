//go:build !js

package mobile

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileContactFinds opens the sheets a contact page leads to: a search, the context and the list of sessions to import each lie over the page, which is still there when they close. Only a session chosen leaves it, for its conversation.
func MobileContactFinds(t *testing.T) {
	// The daemon lists the sessions of the agents in the home folder.
	t.Setenv("HOME", t.TempDir())
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		// Stands until the daemon's own list arrives, which would otherwise replace the sessions seeded below.
		st.ProviderSessions.Set([]protocol.ProviderSessionSummary{{ProviderSessionID: "not-loaded"}})
		return shell.Root{App: st}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	fixture.StartPhoneDemo(app)
	app.WaitFor("id:mobile-workspace-header", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 8*time.Second)
	// A search finds a reply once it is saved, which is when its turn ends.
	app.WaitUntil(8*time.Second, func() bool {
		ag := core.Untracked(st.Scope, st.SelectedSession)
		return ag != nil && ag.Status == protocol.SessionStatusIdle
	})
	app.Press("id:thread-contact")
	app.WaitFor("id:phone-contact", 3*time.Second)
	menu := func(item, sheet string) {
		t.Helper()
		app.Press("id:contact-more")
		app.WaitFor("id:"+item, 3*time.Second)
		app.Press("id:" + item)
		app.WaitFor("id:"+sheet, 3*time.Second)
		app.WaitForGone("id:"+item, 3*time.Second)
		app.Settle()
		app.Screenshot("contact-finds/" + sheet)
	}
	stays := func(sheet string) {
		t.Helper()
		app.Key("escape")
		app.WaitForGone("id:"+sheet, 3*time.Second)
		app.Settle()
		if !app.Exists("id:phone-contact") {
			t.Fatalf("closing %s left the contact page", sheet)
		}
	}
	menu("contact-search-chats", "chat-search-dialog")
	app.Type("id:chat-search-input", "analysis")
	app.WaitForGone("text:No matching chats.", 5*time.Second)
	app.WaitForGone("text:Type to search conversation timelines.", 5*time.Second)
	app.Settle()
	app.Screenshot("contact-finds/chat-search-results")
	stays("chat-search-dialog")
	app.WaitFor("id:contact-context", 8*time.Second)
	app.ScrollIntoView("id:contact-context")
	app.Press("id:contact-context")
	app.WaitFor("id:context-window-dialog >> id:btn-compact-context", 3*time.Second)
	app.Settle()
	app.Screenshot("contact-finds/context-window-dialog")
	stays("context-window-dialog")
	app.WaitUntil(20*time.Second, func() bool {
		seen := core.Untracked(st.Scope, st.ProviderSessions.Get)
		return len(seen) == 0 || seen[0].ProviderSessionID != "not-loaded"
	})
	app.Post(func() {
		st.ProviderSessions.Set([]protocol.ProviderSessionSummary{
			{Provider: "demo", ProviderSessionID: "s1", Cwd: "/srv/harbor", Title: "Move the buoys", UpdatedAt: time.Now().Add(-26 * time.Hour)},
			{Provider: "claude", ProviderSessionID: "s2", Cwd: "/srv/pier", Title: "Paint the pier before the ferry arrives on Friday", UpdatedAt: time.Now()},
		})
	})
	menu("contact-import-session", "import-session-dialog")
	stays("import-session-dialog")
	menu("contact-import-session", "import-session-dialog")
	app.Press("id:import-session-demo:s1")
	app.WaitForGone("id:import-session-dialog", 5*time.Second)
	app.WaitForGone("id:phone-contact", 4*time.Second)
	app.WaitFor("id:mobile-workspace-header", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool {
		ag := core.Untracked(st.Scope, st.SelectedSession)
		return ag != nil && ag.Title == "Move the buoys"
	})
}
