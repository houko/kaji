//go:build !js

package navigation

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startHomeTestApp starts a daemon that already lists a git project, then the app at width×height (1440×900 is wide enough for Home's detail pane) with the given storage entries, and returns the app, a client of the daemon and the project's folder.
func startHomeTestApp(t *testing.T, width, height core.Points, storage map[string]string, recovery ...state.HomeDispatch) (*nsgotest.App, *client.Client, string) {
	t.Helper()
	view, opts, cl, repo := homeTestApp(t, width, height, storage, recovery...)
	return nsgotest.Start(t, view, opts...), cl, repo
}

// homeTestApp is what startHomeTestApp starts: the app's view and the options it opens with, a client of its daemon and its project's folder.
func homeTestApp(t *testing.T, width, height core.Points, storage map[string]string, recovery ...state.HomeDispatch) (func(*core.Scope) core.Node, []nsgotest.Option, *client.Client, string) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(t.TempDir(), "kaji-triage")
	t.Cleanup(func() { d.Close() })
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# triage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	if len(recovery) > 0 {
		for i := range recovery {
			recovery[i].ProjectID = project.ID
			recovery[i].Path = repo
		}
		raw, err := json.Marshal(map[string]any{"version": 0, "value": map[string]any{"Records": recovery}})
		if err != nil {
			t.Fatal(err)
		}
		if storage == nil {
			storage = map[string]string{}
		}
		storage["kaji.home.dispatch"] = string(raw)
	}
	view := func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}
	idiom := core.IdiomDesktop
	if width < 600 {
		idiom = core.IdiomPhone
	}
	return view, []nsgotest.Option{nsgotest.Size(width, height), nsgotest.Idiom(idiom), fixture.FocusingViews(), fixture.EnglishStorage(storage)}, cl, repo
}

// HomeTriage covers Home: it is where the app lands, with the dispatch bar focused; mod+shift+enter dispatches a task and stays with an empty bar while the task works; the list approves a permission with a and answers a question with a digit without opening the workspace; e finishes a ready workspace and mod+z takes it back; a row's Open lands on its session and mod+8 comes back; a saved Bots destination and a key bound to nav.bots land on Home; and without projects Home offers to add one or try the demo.
func HomeTriage(t *testing.T) {
	app, cl, repo := startHomeTestApp(t, 1440, 900, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	demo := &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}
	workspaceByTitle := func(title string) protocol.Workspace {
		t.Helper()
		var found protocol.Workspace
		app.WaitUntil(8*time.Second, func() bool {
			list, err := cl.ListWorkspaces(ctx, true)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range list {
				if w.Title == title {
					found = w
					return true
				}
			}
			return false
		})
		return found
	}
	sessionOf := func(wsID string) protocol.SessionSnapshot {
		t.Helper()
		sessions, err := cl.ListSessions(ctx, wsID, false)
		if err != nil || len(sessions) != 1 {
			t.Fatalf("sessions of %s: %v %+v", wsID, err, sessions)
		}
		return sessions[0]
	}
	// release lets the list go of the pointer and the keyboard, so the rows that arrived while it held still take their places.
	release := func() {
		app.Hover("id:home-dispatch-input")
		app.Focus("id:home-dispatch-input")
		app.Settle()
		if app.Exists("id:home-show-new") {
			app.Press("id:home-show-new")
			app.Settle()
		}
	}

	// 1. The app lands on Home, its dispatch bar focused.
	app.WaitFor("id:home-surface", 5*time.Second)
	app.WaitFor("id:home-dispatch-input", 5*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:home-dispatch-input").Focused })
	if app.Exists("id:workspace-surface") {
		t.Fatal("the app opened a workspace instead of Home")
	}
	// With no visible triage rows, Home does not reserve an empty detail pane on the right.
	if app.Exists("id:home-detail") {
		t.Fatal("empty Home still rendered the right detail pane")
	}
	if barW, surfW := app.Find("id:home-dispatch-bar").WindowFrame().Size.Width, app.Find("id:home-surface").WindowFrame().Size.Width; surfW-barW > 1 {
		t.Fatalf("empty Home dispatch bar width %v does not fill home surface width %v", barW, surfW)
	}

	// 2. mod+shift+enter dispatches the task in the project, stays on Home with an empty bar, and the task works.
	app.Press("id:home-config")
	app.Press("id:home-provider-demo")
	app.WaitFor("id:home-config-face >> text:/Kaji Demo Agent/", 3*time.Second)
	app.Type("id:home-dispatch", "hello, hang forever")
	app.Focus("id:home-dispatch-input")
	app.Key("mod+shift+enter")
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:home-dispatch-input").Text == "" })
	app.WaitUntil(8*time.Second, func() bool {
		return app.Exists("id:home-section-count-working") && app.Find("id:home-section-count-working").Text == "1"
	})
	if app.Exists("id:workspace-surface") {
		t.Fatal("mod+shift+enter opened the workspace instead of staying on Home")
	}
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("dispatched workspaces: %v %+v", err, list)
	}
	hello := list[0]
	if session := sessionOf(hello.ID); session.Provider != "demo" {
		t.Fatalf("the task started with %q, not the session picked in the bar", session.Provider)
	}
	app.Press("id:home-section-toggle-working")
	app.WaitFor("id:home-section-working >> id:home-row-"+hello.ID, 3*time.Second)

	// 3. A permission and a question show under Needs you, the question's options on its row and in the detail pane.
	perm, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Deploy", InitialSession: demo, InitialPrompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	ask, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Storage", InitialSession: demo, InitialPrompt: "Ask a question about storage"})
	if err != nil {
		t.Fatal(err)
	}
	permSession, askSession := sessionOf(perm.Workspace.ID), sessionOf(ask.Workspace.ID)
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, permSession.ID).PendingPermissions) == 1 })
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, askSession.ID).PendingQuestions) == 1 })
	release()
	app.WaitFor("id:home-section-needs >> id:home-row-"+perm.Workspace.ID, 5*time.Second)
	app.WaitFor("id:home-section-needs >> id:home-row-"+ask.Workspace.ID, 5*time.Second)
	app.WaitFor("id:home-approve-"+perm.Workspace.ID, 3*time.Second)
	app.WaitFor("id:home-option-"+ask.Workspace.ID+"-1 >> text:/SQLite WAL/", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("home/after-triage")
	if app.Exists("id:home-detail") {
		t.Fatal("the keyboard cursor opened a task before selection")
	}
	app.Press("id:home-select-" + ask.Workspace.ID)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:home-detail >> id:home-detail-title").Text == "Storage" })
	app.WaitFor("id:home-detail >> id:home-detail-card", 3*time.Second)
	app.Settle()
	app.Screenshot("home/after-detail")
	detail := app.Find("id:home-detail").WindowFrame()
	bar := app.Find("id:home-dispatch-bar").WindowFrame()
	if detail.Origin.Y < bar.Origin.Y+bar.Size.Height {
		t.Fatal("detail covers the composer")
	}
	app.Press("id:home-detail-close")
	app.WaitForGone("id:home-detail", 3*time.Second)

	// a on the list allows the permission without opening the workspace.
	app.Press("id:home-select-" + perm.Workspace.ID)
	app.Focus("id:home-list")
	app.Key("a")
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, permSession.ID).PendingPermissions) == 0 })
	if app.Exists("id:workspace-surface") || !app.Exists("id:home-surface") {
		t.Fatal("approving from the list left Home")
	}

	// 4. 1 answers the question.
	app.Press("id:home-select-" + ask.Workspace.ID)
	app.Focus("id:home-list")
	app.Key("1")
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, askSession.ID).PendingQuestions) == 0 })
	if app.Exists("id:workspace-surface") {
		t.Fatal("answering from the list left Home")
	}

	// 5. e finishes a ready workspace; mod+z takes it back.
	if _, err := cl.WaitForFinish(ctx, permSession.ID, 10000); err != nil {
		t.Fatal(err)
	}
	release()
	app.WaitFor("id:home-section-ready >> id:home-row-"+perm.Workspace.ID, 5*time.Second)
	app.Press("id:home-select-" + perm.Workspace.ID)
	app.Key("e")
	app.WaitForGone("id:home-row-"+perm.Workspace.ID, 5*time.Second)
	if workspaceByTitle("Deploy").Archived {
		t.Fatal("Done archived the workspace")
	}
	app.Key("mod+z")
	app.WaitUntil(5*time.Second, func() bool { return !workspaceByTitle("Deploy").Archived })
	release()
	app.WaitFor("id:home-row-"+perm.Workspace.ID, 5*time.Second)

	// r on the list moves to the detail pane's reply box.
	app.Press("id:home-select-" + ask.Workspace.ID)
	app.Key("r")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:home-reply").Focused })

	// 6. A row's Open lands on its session.
	app.Press("id:home-open-" + ask.Workspace.ID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("id:session-conversation >> text:Ask a question about storage >> nth=0", 5*time.Second)

	// 7. mod+8 comes back to Home.
	app.Key("mod+8")
	app.WaitFor("id:home-surface", 3*time.Second)
	app.WaitForGone("id:workspace-surface", 3*time.Second)
}

// HomeLanding checks a launch whose saved destination is the Bots screen lands on Home, where a key bound to nav.bots now goes; and that without projects Home offers to add one or try the demo.
func HomeLanding(t *testing.T) {
	// 8. A saved Bots destination and a key bound to nav.bots carry over to Home.
	app, _, _ := startHomeTestApp(t, 1440, 900, map[string]string{
		"kaji.activeNav":         `{"version":0,"value":"bots"}`,
		"kaji.shortcutOverrides": `{"version":0,"value":{"nav.bots":"mod+9"}}`,
	})
	app.WaitFor("id:home-surface", 5*time.Second)
	app.Press("id:nav-settings")
	app.WaitForGone("id:home-surface", 3*time.Second)
	app.Key("mod+9")
	app.WaitFor("id:home-surface", 3*time.Second)

	// 9. Without projects, Home offers to add one or try the demo.
	empty, _ := fixture.StartTestApp(t, 1440, 900)
	empty.WaitFor("id:home-surface", 3*time.Second)
	empty.WaitFor("id:home-brand-mark", 3*time.Second)
	empty.WaitFor("id:welcome-open-project", 3*time.Second)
	empty.WaitFor("id:welcome-start-demo", 3*time.Second)
	empty.Settle()
	empty.Screenshot("home/after-empty")
	empty.Press("id:welcome-start-demo")
	empty.WaitFor("id:workspace-surface", fixture.DemoStart)
}

// HomeRecovery opens a compact layout's Control with a request interrupted before its receipt arrived, and tries it again from its row.
func HomeRecovery(t *testing.T) {
	r := state.HomeDispatch{Key: "workspace-resume", HostID: "local", HostName: "Local", ProjectName: "kaji-triage", Text: "Verify the export flow", Provider: "demo", Count: 1, Stage: protocol.CreationStageWorkspace}
	app, cl, repo := startHomeTestApp(t, 390, 844, nil, r)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	demo := &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}
	perm, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Deploy", InitialSession: demo, InitialPrompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	// Control has it as a conversation that did not start, which can go on once the daemon has confirmed the project's identity.
	row := "control-task-" + r.Key
	app.WaitFor("id:"+row, 8*time.Second)
	app.WaitFor("id:control-task-retry-"+r.Key, 10*time.Second)
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("home/recovery")
	app.Press("id:" + row)
	app.WaitFor("id:control-task-again", 3*time.Second)
	app.Back()
	app.WaitForGone("id:control-task-again", 3*time.Second)
	app.Press("id:control-task-retry-" + r.Key)
	app.WaitForGone("id:"+row, 10*time.Second)
	all, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(all) != 2 {
		t.Fatalf("recovered dispatch: %d workspaces, %v", len(all), err)
	}
	for _, w := range all {
		if w.ID == perm.Workspace.ID {
			continue
		}
		sessions, err := cl.ListSessions(ctx, w.ID, false)
		if err != nil || len(sessions) != 1 {
			t.Fatalf("recovery session count=%d err=%v", len(sessions), err)
		}
		if _, err := cl.WaitForFinish(ctx, sessions[0].ID, 15000); err != nil {
			t.Fatal(err)
		}
	}
}

// HomeCompact checks a phone-wide window's composer: what the work needs stays clear of the row that sends it, and both stay in the window.
func HomeCompact(t *testing.T) {
	app, _, _ := startHomeTestApp(t, 390, 844, nil)
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.PressCompose(app)
	app.WaitFor("id:home-dispatch-send", 3*time.Second)
	app.Settle()
	options, send := app.Find("id:compose-options").WindowFrame(), app.Find("id:home-dispatch-send").WindowFrame()
	if options.Origin.Y+options.Size.Height > send.Origin.Y || options.Origin.X+options.Size.Width > 390 || send.Origin.X+send.Size.Width > 390 {
		t.Fatalf("the options %+v and what sends the work %+v do not fit", options, send)
	}
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("home/after-compact")
}

// DevelopmentLaunch exercises real delayed session hydration on the group's original server.
func DevelopmentLaunch(t *testing.T) {
	for _, action := range []string{"open", "typing", "navigate"} {
		t.Run(action, func(t *testing.T) {
			d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.Close() })
			cl := fixture.DialTestDaemon(t, d)
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			cwd := t.TempDir()
			project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: cwd})
			if err != nil {
				t.Fatal(err)
			}
			ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: project.ID, Cwd: cwd})
			if err != nil {
				t.Fatal(err)
			}
			const id = "se-lab-restore"
			var s *state.AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true, LaunchSession: &state.SessionDeepLink{ServerID: d.ServerID(), SessionID: id}})
				return fixture.RootOf(cx, s)
			}, nsgotest.Size(1280, 820), fixture.EnglishStorage(nil), fixture.FocusingViews())
			app.WaitFor("id:home-dispatch-input", 8*time.Second)
			observe := func(read func() bool) bool {
				var value bool
				app.Post(func() { value = read() })
				app.Settle()
				return value
			}
			if action == "open" && !fixture.Headless() {
				app.WaitUntil(8*time.Second, func() bool { return observe(func() bool { return len(s.Workspaces.GetUntracked()) > 0 }) })
				app.Settle()
				app.Screenshot("development-launch/before")
			}
			switch action {
			case "typing":
				app.Type("id:home-dispatch-input", "A newer choice")
			case "navigate":
				app.Post(func() { s.OpenSetting(state.SettingsGeneral) })
				app.WaitFor("id:btn-settings-back", 5*time.Second)
			}
			_, err = cl.CreateSession(ctx, protocol.CreateSessionRequest{SessionID: id, Cwd: cwd, WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: "demo"}})
			if err != nil {
				t.Fatal(err)
			}
			app.Post(s.RefreshAll)
			app.WaitUntil(10*time.Second, func() bool { return observe(func() bool { return s.Session(id) != nil }) })
			app.Settle()
			switch action {
			case "open":
				app.WaitFor("id:session-composer", 5*time.Second)
				if !fixture.Headless() {
					app.Settle()
					app.Screenshot("development-launch/after")
				}
				if !observe(func() bool { return s.SelectedSessionID.GetUntracked() == id }) {
					t.Fatal("wrong recipient")
				}
			case "typing":
				if !app.Exists("id:home-dispatch-input") || app.Find("id:home-dispatch-input").Text != "A newer choice" {
					t.Fatal("late launch replaced input")
				}
			case "navigate":
				if !app.Exists("id:btn-settings-back") {
					t.Fatal("late launch replaced settings")
				}
			}
		})
	}
}
