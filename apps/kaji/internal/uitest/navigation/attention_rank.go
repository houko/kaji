//go:build !js

package navigation

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// attentionRankFixture is three demo workspaces the attention ranking tells apart: one whose session finished unread, one read and idle, and one whose session the test asks for a permission.
type attentionRankFixture struct {
	app                 *nsgotest.App
	st                  *state.AppState
	cl                  *client.Client
	dir                 string
	asking, ready, idle string
	askingSession       string
}

func startAttentionRankApp(t *testing.T) attentionRankFixture {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "attention-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	f := attentionRankFixture{cl: cl, dir: dir}
	create := func(title string) (string, string) {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Summarize the open work"})
		if err != nil || res.Session == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 15000); err != nil {
			t.Fatal(err)
		}
		return res.Workspace.ID, res.Session.ID
	}
	f.idle, _ = create("Docs refresh")
	if _, err := cl.ClearWorkspaceAttention(ctx, f.idle); err != nil {
		t.Fatal(err)
	}
	f.ready, _ = create("Release notes")
	f.asking, f.askingSession = create("Fix auth 401")

	f.app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		f.st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{App: f.st}
	}, nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	for _, id := range []string{f.idle, f.ready, f.asking} {
		f.app.WaitFor("id:ws-row-"+id, 5*time.Second)
	}
	return f
}

// sidebarOrder is the sidebar's rows top to bottom as the app shows them.
func (f attentionRankFixture) sidebarOrder() []string {
	var mu sync.Mutex
	var order []string
	f.app.Post(func() {
		ids := core.Untracked(f.st.Scope, f.st.Shell.VisibleWorkspaceOrder)
		mu.Lock()
		order = ids
		mu.Unlock()
	})
	f.app.Settle()
	mu.Lock()
	defer mu.Unlock()
	return order
}

// AttentionRank covers the shared attention ranking where it shows: a workspace whose session asks for a permission shows the shield glyph named "Needs permission" in the sidebar, the other rows their own shapes, and the Dock badge counts the one workspace that waits on the user to act; and the sidebar holds its rows still while the pointer rests on it, the keyboard focus is in it or mod is held, letting a workspace that finishes meanwhile in once the hold ends, with a screen reader announcement, while a workspace the user opens or pins shows in its place at once.
func AttentionRank(t *testing.T) {
	f := startAttentionRankApp(t)
	app := f.app
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. A permission request turns the row's glyph into the shield, named for assistive technology.
	if _, err := f.cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: f.askingSession, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, f.cl, f.askingSession).PendingPermissions) == 1 })
	glyph := "id:ws-status-" + f.asking
	app.WaitUntil(5*time.Second, func() bool { return app.Exists(glyph) && app.Find(glyph).Props.Label == "Needs permission" })
	if got := app.Find("id:ws-status-" + f.idle).Props.Label; got != "Idle" {
		t.Fatalf("idle row's glyph is named %q, want Idle", got)
	}

	// 2. The Dock badge counts the workspace waiting on the permission, not the unread finish or the idle one. Under -target the badge goes to the platform's Dock, which nsgotest does not read back.
	if fixture.Headless() {
		app.WaitUntil(5*time.Second, func() bool { return app.Badge == 1 })
	}

	app.Settle()
	app.Screenshot("attention-rank/after-glyphs-light")
	app.Post(func() { _ = f.st.AppearancePref.Set("dark") })
	app.Settle()
	app.Screenshot("attention-rank/after-glyphs-dark")
	app.Post(func() { _ = f.st.AppearancePref.Set("light") })
	app.Settle()

	// 3. With the pointer on the list, a workspace that finishes waits off the list and the rows keep their order; once the pointer leaves it shows, and the screen reader hears it arrived.
	before := f.sidebarOrder()
	app.Hover("id:ws-row-" + f.idle)
	res, err := f.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: f.dir, Title: "Flaky checkout test", InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Find out why the checkout test fails"})
	if err != nil || res.Session == nil {
		t.Fatalf("create the new workspace: %v", err)
	}
	if _, err := f.cl.WaitForFinish(ctx, res.Session.ID, 15000); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool { return fixture.SessionAttention(t, f.cl, res.Session.ID).AttentionRequired })
	app.Settle()
	if app.Exists("id:ws-row-" + res.Workspace.ID) {
		t.Fatal("a workspace that arrived under the pointer joined the frozen list")
	}
	if after := f.sidebarOrder(); !slices.Equal(after, before) {
		t.Fatalf("rows moved under the pointer: %v, was %v", after, before)
	}
	app.HoverOut()
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return slices.Contains(app.Announced, "1 new in the sidebar") })
	if got := app.Find("id:ws-status-" + res.Workspace.ID).Props.Label; got != "Ready for review" {
		t.Fatalf("new row's glyph is named %q, want Ready for review", got)
	}

	// 4. A workspace the user opens shows at once with the pointer still on the list: the frozen list holds back what arrives on its own, not what the user brought in.
	app.Hover("id:ws-row-" + f.idle)
	opened, err := f.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: f.dir, Title: "Payment retries"})
	if err != nil {
		t.Fatalf("create the opened workspace: %v", err)
	}
	app.WaitUntil(5*time.Second, func() bool { return f.pendingWhileFrozen() == 1 })
	if app.Exists("id:ws-row-" + opened.Workspace.ID) {
		t.Fatal("a workspace that arrived under the pointer joined the frozen list")
	}
	app.Post(func() { f.st.SelectWorkspace(opened.Workspace.ID) })
	app.WaitFor("id:ws-row-"+opened.Workspace.ID, 3*time.Second)

	// 5. A row the user pins from its menu moves to Pinned at once, the pointer still on the list.
	if _, err := f.cl.PinWorkspace(ctx, f.idle, true); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:sidebar-group-inbox:pinned >> id:ws-row-"+f.idle, 5*time.Second)
	app.HoverOut()

	// 6. The keyboard focus in the list holds it the same way, and a held mod too; each lets the waiting row in as it ends.
	holdsBack := func(title string, release func()) {
		t.Helper()
		w, err := f.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: f.dir, Title: title})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		app.WaitUntil(5*time.Second, func() bool { return f.pendingWhileFrozen() == 1 })
		if app.Exists("id:ws-row-" + w.Workspace.ID) {
			t.Fatalf("%s joined the frozen list", title)
		}
		release()
		app.WaitFor("id:ws-row-"+w.Workspace.ID, 3*time.Second)
	}
	app.Focus("id:ws-row-" + f.ready)
	holdsBack("Focus held", func() { app.Focus("id:sidebar-search") })
	app.KeyDown("mod")
	holdsBack("Mod held", func() { app.KeyUp("mod") })
}

// pendingWhileFrozen is how many rows the frozen sidebar holds back.
func (f attentionRankFixture) pendingWhileFrozen() int {
	var mu sync.Mutex
	n := 0
	f.app.Post(func() {
		v := core.Untracked(f.st.Scope, f.st.Shell.SidebarPendingWhileFrozen)
		mu.Lock()
		n = v
		mu.Unlock()
	})
	f.app.Settle()
	mu.Lock()
	defer mu.Unlock()
	return n
}
