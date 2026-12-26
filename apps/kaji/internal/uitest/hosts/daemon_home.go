//go:build !js && !ios && !android

package hosts

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/service"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonUser gives the test a user of its own, so that the app finds the daemons of the test and never one of the computer that runs it.
func daemonUser(t *testing.T) string {
	t.Helper()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	user, err := os.MkdirTemp("/tmp", "ann-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(user) })
	t.Setenv("HOME", user)
	t.Setenv("KAJI_HOME", "")
	t.Setenv("PASEO_HOME", "")
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
	// The app must find a daemon and never start one, and has no login shell to ask.
	t.Setenv("KAJI_CLI_PATH", filepath.Join(user, "none"))
	t.Setenv("TERM", "xterm-256color")
	return user
}

func daemonIn(t *testing.T, home string) *server.Daemon {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", ServiceManaged: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// startOwnApp starts the app as a user does, without telling it where a daemon is.
func startOwnApp(t *testing.T) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{AutoStartLocal: true, SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	return app, st
}

// startWork creates a workspace with a demo session over a client of its own, as the CLI and other computers do.
func startWork(t *testing.T, cl *client.Client, title, prompt string) protocol.CreateWorkspaceResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "work-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: title}, InitialPrompt: prompt})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace %q: %v", title, err)
	}
	return res
}

// watchSwarm starts a swarm outside the app and expects its lead, its workers and their pointers to appear without a touch.
func watchSwarm(t *testing.T, app *nsgotest.App, st *state.AppState, cl *client.Client, shot string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SwarmMaxLoad = 1_000_000 // whatever else this computer does
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	res := startWork(t, cl, "Sunset", "Paint a small sunset with a swarm")
	fixture.WaitState(t, app, 30*time.Second, func() bool {
		workers := 0
		for _, a := range st.Sessions.Get() {
			if a.ParentSessionID == res.Session.ID {
				workers++
			}
		}
		return workers > 0
	})
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:station-canvas", 20*time.Second)
	app.Press("id:station-canvas")
	app.WaitFor("id:canvas-painters", 20*time.Second)
	app.WaitFor("id:canvas-pointers", 5*time.Second)
	app.Settle()
	app.Screenshot(shot)
}

// ServiceDaemonFound opens the app on a computer whose login service keeps its daemon in a home of its own: the app shows that daemon by itself, and a swarm started from outside appears live.
func ServiceDaemonFound(t *testing.T) {
	if !service.Supported() {
		t.Skip("no user services on this system")
	}
	user := daemonUser(t)
	home := filepath.Join(user, "kaji-service")
	spec := service.Spec{Binary: "/usr/local/bin/kaji", Home: home}
	content := service.RenderUnit(spec)
	if runtime.GOOS == "darwin" {
		content = service.RenderPlist(spec)
	}
	path := service.FilePath(runtime.GOOS, user)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	d := daemonIn(t, home)
	cl := fixture.DialTestDaemon(t, d)
	before := startWork(t, cl, "Release notes", "Say hello")

	app, st := startOwnApp(t)
	fixture.WaitState(t, app, 30*time.Second, func() bool { return st.ServerInfo.Get().ServerID == d.ServerID() })
	fixture.RevealRow(app, before.Workspace.ID)
	watchSwarm(t, app, st, cl, "daemon-home/01-service-swarm")
	if home := fixture.ReadState(app, st.Lifecycle.Elsewhere.Get); home != "" {
		t.Fatalf("the app offers to switch to %q while it shows this computer's daemon", home)
	}
}

// DaemonHomeSwitch opens an app variant that has a Kaji home of its own, with a daemon in it, beside this computer's daemon: it shows the computer's by itself and follows it live. Settings turns it to its own, which the sidebar then says, with the way back one press away.
func DaemonHomeSwitch(t *testing.T) {
	user := daemonUser(t)
	own := filepath.Join(user, "kaji-studio")
	t.Setenv("KAJI_HOME", own)
	studio, host := daemonIn(t, own), daemonIn(t, filepath.Join(user, ".kaji"))
	hostClient := fixture.DialTestDaemon(t, host)
	mine := startWork(t, fixture.DialTestDaemon(t, studio), "Rehearsal", "Say hello")
	theirs := startWork(t, hostClient, "Release notes", "Say hello")

	app, st := startOwnApp(t)
	shows := func(d *server.Daemon) {
		t.Helper()
		fixture.WaitState(t, app, 30*time.Second, func() bool {
			return st.ConnStatus.Get() == "connected" && st.ServerInfo.Get().ServerID == d.ServerID()
		})
	}
	shows(host)
	fixture.RevealRow(app, theirs.Workspace.ID)
	watchSwarm(t, app, st, hostClient, "daemon-home/02-studio-swarm")
	if app.Exists("id:ws-row-" + mine.Workspace.ID) {
		t.Fatal("a workspace of the app's own daemon is listed among the computer's")
	}

	fixture.OpenSettingsSection(app, state.SettingsDaemon)
	app.WaitFor("id:settings-daemon-home-switch", 10*time.Second)
	app.ScrollIntoView("id:settings-daemon-home")
	app.Settle()
	app.Screenshot("daemon-home/03-settings")
	app.Press("id:settings-daemon-home-switch")
	shows(studio)
	fixture.RevealRow(app, mine.Workspace.ID)
	if app.Exists("id:ws-row-" + theirs.Workspace.ID) {
		t.Fatal("a workspace of the daemon the app left is still listed")
	}

	fixture.OpenNotices(app, "daemon-elsewhere-notice")
	app.Settle()
	app.Screenshot("daemon-home/04-own-home")
	app.Press("id:daemon-elsewhere-switch")
	shows(host)
	fixture.RevealRow(app, theirs.Workspace.ID)
}

// DaemonComesUpLater starts this computer's daemon while an app variant already shows the one of its own home: the app says so in a toast whose button turns it to the computer's.
func DaemonComesUpLater(t *testing.T) {
	user := daemonUser(t)
	own := filepath.Join(user, "kaji-studio")
	t.Setenv("KAJI_HOME", own)
	studio := daemonIn(t, own)
	app, st := startOwnApp(t)
	fixture.WaitState(t, app, 30*time.Second, func() bool { return st.ServerInfo.Get().ServerID == studio.ServerID() })

	host := daemonIn(t, filepath.Join(user, ".kaji"))
	theirs := startWork(t, fixture.DialTestDaemon(t, host), "Release notes", "Say hello")
	app.WaitFor("text:This app shows another daemon", 30*time.Second)
	app.Settle()
	app.Screenshot("daemon-home/05-came-up-later")
	app.Press("id:daemon-elsewhere-action")
	fixture.WaitState(t, app, 30*time.Second, func() bool {
		return st.ConnStatus.Get() == "connected" && st.ServerInfo.Get().ServerID == host.ServerID()
	})
	app.WaitForGone("text:This app shows another daemon", 10*time.Second)
	fixture.RevealRow(app, theirs.Workspace.ID)
}
