//go:build !js

package hosts

import (
	"context"
	"strings"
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

// startNodes runs the app on a daemon that links to a second one, which drains, and to a third that is gone. It returns the IDs of the links.
func startNodes(t *testing.T, w, h core.Points, idiom core.Idiom, appearance string) (app *nsgotest.App, draining, gone string) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	start := func(workers string) *server.Daemon {
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", WorkerBinary: workers})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	// The second daemon can run sessions in workers and has none, as no session runs there.
	local, remote := start(""), start("/usr/bin/false")
	cl := fixture.DialTestDaemon(t, local)
	for _, title := range []string{"Fix the login", "Write the changelog"} {
		ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "Run shell verification with permission"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: ws.Workspace.ID, Cwd: ws.Workspace.Cwd, Title: title, Rows: 24, Cols: 80}); err != nil {
			t.Fatal(err)
		}
	}
	link, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: remote.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	lost, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Old Laptop", URL: "ws://127.0.0.1:1/ws"})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := fixture.DialTestDaemon(t, remote).PrepareRestart(ctx, time.Now().Add(10*time.Second)); err != nil || !res.Ready {
		t.Fatalf("prepare restart: %+v, %v", res, err)
	}
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: local.WSURL(), AutoStartLocal: false, SkipFirstRun: true, InitialAppearance: appearance})
	}, nsgotest.Size(w, h), nsgotest.Idiom(idiom), fixture.EnglishStorage(nil))
	// The app opens its first page on its own clock.
	app.Settle()
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:nav-settings") || app.Exists("id:tab-bar")
	})
	return app, link.ID, lost.ID
}

func checkNodes(t *testing.T, app *nsgotest.App, draining, gone, shot string) {
	t.Helper()
	// The clock of a test in a real window stands still, so each step moves it to the next refresh.
	says := func(id, want string) {
		app.WaitFor("id:"+id, 10*time.Second)
		app.WaitUntil(15*time.Second, func() bool {
			app.Advance(time.Second)
			return app.Find("id:"+id).Text == want
		})
	}
	says("settings-nodes-summary", "1 of 3 active")
	says("settings-node-"+draining+"-state", "Draining")
	says("settings-node-"+gone+"-state", "Offline")
	for _, metric := range []string{"-cpu", "-memory", "-load"} {
		app.WaitUntil(10*time.Second, func() bool {
			app.Advance(time.Second)
			return strings.ContainsAny(app.Find("id:settings-node-"+draining+metric+"-value").Text, "0123456789")
		})
	}
	app.WaitFor("id:settings-node-"+draining+"-runs >> text:0 sessions", 5*time.Second)
	app.WaitFor("id:settings-node-"+draining+"-runs >> text:0 workers", 5*time.Second)
	if app.Exists("id:settings-node-" + gone + "-cpu") {
		t.Error("a computer out of reach shows a load")
	}
	// The charts gather readings while the page is shown.
	readings := 20
	if fixture.Headless() {
		readings = 2
	}
	for range readings {
		app.Advance(time.Second)
		app.Settle()
		if !fixture.Headless() {
			time.Sleep(950 * time.Millisecond)
		}
	}
	app.Settle()
	app.Screenshot(shot)
}

// NodesDesktop and NodesPhone cover the live cards of the Hosts settings: a daemon that works, one that drains and one that is gone.
func NodesDesktop(t *testing.T) {
	for _, appearance := range []string{"dark", "light"} {
		t.Run(appearance, func(t *testing.T) {
			app, draining, gone := startNodes(t, 1280, 860, core.IdiomDesktop, appearance)
			app.WaitFor("id:nav-settings", 10*time.Second)
			app.Press("id:nav-settings")
			app.WaitFor("id:screen-settings", 5*time.Second)
			fixture.SelectSettingsSection(app, "hosts")
			checkNodes(t, app, draining, gone, "nodes/desktop-"+appearance)
		})
	}
}

func NodesPhone(t *testing.T) {
	for _, appearance := range []string{"dark", "light"} {
		t.Run(appearance, func(t *testing.T) {
			app, draining, gone := startNodes(t, 390, 844, core.IdiomPhone, appearance)
			fixture.PressMobileTab(app, "tab-settings")
			fixture.SelectSettingsSection(app, "hosts")
			checkNodes(t, app, draining, gone, "nodes/phone-"+appearance)
			app.Resize(320, 720)
			app.Settle()
			for _, metric := range []string{"-cpu", "-memory", "-load"} {
				if f := app.Find("id:settings-node-" + draining + metric).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320 {
					t.Errorf("%s leaves a narrow screen: %+v", metric, f)
				}
			}
			app.Screenshot("nodes/phone-narrow-" + appearance)
		})
	}
}
