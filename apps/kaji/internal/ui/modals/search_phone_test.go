//go:build !js

package modals

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSearchSheetsOnPhone finds a conversation, a line in a file and a model, imports a session into the workspace the list was opened for, and reads the context and the diagnostics, each from the sheet a phone shows. The phone is a small one in large text, where every control is still a full target on the screen.
func TestSearchSheetsOnPhone(t *testing.T) {
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	// Discovery runs the sessions installed on this computer, which write into the home folder below while the test removes it.
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	// The providers look for sessions there.
	// The tools the daemon looks up may still write to their home when the test ends, which t.TempDir would fail it for.
	home, err := os.MkdirTemp("", "search-sheets")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "search-sheets-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n\nfunc harbor() {}\n// Harbor\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: folder, Title: "refresh", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Fix the login"}, InitialPrompt: "Why does the lighthouse answer twice?"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "other"})
	if err != nil {
		t.Fatal(err)
	}

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneSheets.Provide(cx, PhoneSheets())
		cx.SetTheme(theme.PhoneTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		st.CompactLayout.Set(true)
		return core.View{Style: phone.Fill, Children: []core.Node{
			chatSearchDialog(cx, st), contentSearchDialog(cx, st), modelBrowserDialog(cx, st), importSessionDialog(cx, st), contextWindowDetailsDialog(cx, st), diagnosticsDialog(cx, st),
		}}
	}, nsgotest.Size(320, 640), nsgotest.Idiom(core.IdiomPhone), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en", FontScale: 1.3, SafeArea: core.Edges{Top: 20}}))
	app.WaitUntil(10*time.Second, func() bool {
		return st.ConnStatus.GetUntracked() == "connected" && len(st.Workspaces.GetUntracked()) == 2 && len(st.Sessions.GetUntracked()) == 1 && len(st.Providers.GetUntracked()) > 0
	})
	shown := func(name string) {
		t.Helper()
		app.Settle()
		app.Screenshot("search-sheets/" + name)
		if app.Exists("text:Close") || app.Exists("text:Cancel") {
			t.Errorf("%s has a button that only closes it", name)
		}
		for _, v := range app.Query("role:button") {
			if f := v.WindowFrame(); f.Size.Width < 43.5 || f.Size.Height < 43.5 || f.Origin.X < -1 || f.Origin.X+f.Size.Width > 321 {
				t.Errorf("%s %q of %s is at %+v", v.Props.TestID, v.Props.Label, name, f)
			}
		}
	}

	// The conversation, with its project and the line that matched.
	app.Post(func() { st.ChatSearchOpen.Set(true) })
	app.WaitFor("text:Type to search conversation timelines.", 3*time.Second)
	app.Type("id:chat-search-input", "pro:")
	app.Press("id:chat-search-suggest-provider:")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:chat-search-input").Text == "provider:" })
	app.Press("id:chat-search-input-close")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:chat-search-input").Text == "" })
	app.Type("id:chat-search-input", "lighthouse")
	session := first.Session.ID
	row := "id:chat-search-result-" + session + "-1"
	app.WaitFor(row, 5*time.Second)
	app.WaitFor(row+" >> text:Why does the lighthouse answer twice?", 3*time.Second)
	shown("chat")
	app.Press(row)
	app.WaitForGone("id:chat-search-dialog", 3*time.Second)
	if got := st.SelectedSessionID.GetUntracked(); got != session {
		t.Fatalf("the match opened session %q, want %q", got, session)
	}

	// The line in a file, with the case ignored until it is asked for.
	app.Post(func() { st.ContentSearch.Open.Set(true) })
	app.WaitFor("text:Type to search across the workspace.", 3*time.Second)
	app.Type("id:content-search-input", "harbor")
	app.WaitFor("id:content-search-match-main.go-4", 5*time.Second)
	app.WaitFor("id:content-search-status >> text:2 results in 1 file", 3*time.Second)
	app.Press("id:content-search-case")
	app.WaitForGone("id:content-search-match-main.go-4", 5*time.Second)
	shown("content")
	app.Press("id:content-search-match-main.go-3")
	app.WaitForGone("id:content-search-dialog", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return strings.HasSuffix(st.OpenFilePath.GetUntracked(), "main.go") })

	// A model, narrowed by the name of its provider.
	app.Post(func() { st.ModelBrowserOpen.Set(true) })
	app.WaitFor("id:model-browser-search", 3*time.Second)
	app.Type("id:model-browser-search", "kaji-fast")
	app.WaitFor("id:model-opt-kaji-fast", 3*time.Second)
	app.Press("id:model-opt-star-kaji-fast")
	app.WaitFor("id:model-favorite-kaji-fast", 3*time.Second)
	app.WaitFor("text:/^Favorites$/", 3*time.Second)
	shown("model")
	app.Press("id:model-opt-kaji-fast")
	app.WaitForGone("id:model-browser-dialog", 3*time.Second)
	if got := st.ComposerModel.GetUntracked(); got != "kaji-fast" {
		t.Fatalf("the composer is on model %q", got)
	}

	// The context, whose one action closes it.
	app.Post(func() { st.ContextWindowOpen.Set(true) })
	app.WaitFor("id:btn-compact-context", 3*time.Second)
	shown("context")
	app.Press("id:btn-compact-context")
	app.WaitForGone("id:context-window-dialog", 3*time.Second)

	app.Post(func() { st.DiagnosticsOpen.Set(true) })
	app.WaitFor("id:diagnostics-dialog >> text:Connected", 3*time.Second)
	shown("diagnostics")
	app.Press("id:btn-copy-diagnostics")
	app.WaitUntil(3*time.Second, func() bool { return strings.Contains(app.Clipboard, `"connection": "connected"`) })
	app.Post(func() { st.DiagnosticsOpen.Set(false) })
	app.WaitForGone("id:diagnostics-dialog", 3*time.Second)

	// A list closed without a choice leaves the workspace alone and forgets what it was opened for; a session chosen leads to the workspace it was opened for.
	list := func() {
		st.ProviderSessions.Set([]protocol.ProviderSessionSummary{
			{Provider: "demo", ProviderSessionID: "s1", Cwd: "/srv/harbor", Title: "Move the buoys", UpdatedAt: time.Now().Add(-49 * time.Hour)},
			{Provider: "demo", ProviderSessionID: "s2", Cwd: "/srv/pier", UpdatedAt: time.Now()},
		})
	}
	open := func() {
		app.Post(func() {
			list()
			st.ImportSessionInto.Set(second.Workspace.ID)
			st.ImportSessionOpen.Set(true)
		})
		app.WaitUntil(5*time.Second, func() bool {
			if app.Exists("id:import-session-demo:s1") {
				return true
			}
			// The daemon's own list, an empty one, may come late and replace this one.
			app.Post(list)
			return false
		})
	}
	open()
	shown("import")
	app.Type("id:import-session-filter", "nothing like it")
	app.WaitFor("text:No matches", 3*time.Second)
	app.Post(func() { st.ImportSessionOpen.Set(false) })
	app.WaitForGone("id:import-session-dialog", 3*time.Second)
	if st.SelectedWorkspaceID.GetUntracked() != first.Workspace.ID || st.ImportSessionInto.GetUntracked() != "" {
		t.Fatal("a list closed without a choice changed the workspace, or keeps the one it was opened for")
	}
	open()
	app.Press("id:import-session-demo:s1")
	app.WaitForGone("id:import-session-dialog", 5*time.Second)
	if got := st.SelectedWorkspaceID.GetUntracked(); got != second.Workspace.ID {
		t.Fatalf("the import leads to workspace %q, want %q", got, second.Workspace.ID)
	}
	sessions, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range sessions {
		if a.Title == "Move the buoys" && a.WorkspaceID == second.Workspace.ID {
			return
		}
	}
	t.Fatal("the session was not imported into the workspace the list was opened for")
}
