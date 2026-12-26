//go:build !js

package hosts

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/power"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// heldAwake stands in for the lock of the system that keeps the computer awake, which Linux may refuse to whoever runs the tests.
type heldAwake struct{ partial bool }

func (heldAwake) Release() {}

func (l heldAwake) Partial() bool { return l.partial }

func holdAwake(func(error)) (power.Assertion, error) { return heldAwake{}, nil }

// startKeepAwakeApp is startTestApp in English that also hands back the app state, so the test can stand in for an app-managed local daemon; its daemon runs provs, or the built-in providers. It runs as macOS, where desktop.IsAvailable holds and the quit guard's desktop.RequestQuit acts.
func startKeepAwakeApp(t *testing.T, w, h core.Points, provs ...providers.Provider) (*nsgotest.App, *server.Daemon, *state.AppState) {
	t.Helper()
	return startSleepLockApp(t, w, h, holdAwake, provs...)
}

// startSleepLockApp is startKeepAwakeApp on a computer whose system answers a request for the lock as lock does.
func startSleepLockApp(t *testing.T, w, h core.Points, lock power.AcquireFunc, provs ...providers.Provider) (*nsgotest.App, *server.Daemon, *state.AppState) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: provs, SleepAssertion: lock})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(w, h), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	return ui, d, app
}

// showDemoHostname names the daemon's host studio, keeping the build machine's name out of the screenshots. It waits for the daemon's own server info first, which would otherwise land after the demo name and replace it.
func showDemoHostname(ui *nsgotest.App, app *state.AppState) {
	var arrived atomic.Bool
	ui.WaitUntil(5*time.Second, func() bool {
		ui.Post(func() { arrived.Store(app.ServerInfo.GetUntracked().Hostname != "") })
		return arrived.Load()
	})
	ui.Post(func() {
		info := app.ServerInfo.GetUntracked()
		info.Hostname = "studio"
		app.ServerInfo.Set(info)
	})
}

func KeepSessionsAliveVisualAcceptance(t *testing.T) {
	ui, d, app := startKeepAwakeApp(t, 1280, 1240)
	ui.WaitFor("id:home-surface", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)

	// Settings > Daemon: the keep-awake selector defaults to While sessions run, next to the quit guard switch.
	ui.Press("id:nav-settings")
	ui.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(ui, "daemon")
	ui.WaitFor("id:settings-daemon-keep-awake", 3*time.Second)
	ui.WaitFor("id:settings-daemon-quit-guard", 3*time.Second)
	ui.WaitFor("text:While sessions run", 5*time.Second)
	showDemoHostname(ui, app)
	ui.WaitFor("text:studio", 3*time.Second)

	waitKeepAwakeMode := func(want protocol.KeepAwakeMode) {
		t.Helper()
		ui.WaitUntil(5*time.Second, func() bool { return d.Config().KeepAwake == want })
	}
	// The selector shows the config's mode at once but stays disabled until the daemon's keep-awake status arrives.
	ui.WaitUntil(5*time.Second, func() bool { return ui.Enabled("id:settings-daemon-keep-awake") })
	ui.Press("id:settings-daemon-keep-awake")
	ui.Press("id:settings-daemon-keep-awake-0")
	waitKeepAwakeMode(protocol.KeepAwakeOff)
	ui.Press("id:settings-daemon-keep-awake")
	ui.Press("id:settings-daemon-keep-awake-2")
	waitKeepAwakeMode(protocol.KeepAwakeSession)

	// A running session (the demo provider waits at its permission prompt) makes the daemon hold the computer awake.
	dir, err := os.MkdirTemp("/tmp", "keep-awake-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Overnight refactor",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Migrate storage layer"},
		InitialPrompt:  "Run shell verification with permission",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	var st protocol.KeepAwakeStatus
	ui.WaitUntil(10*time.Second, func() bool {
		st, err = cl.KeepAwake(ctx)
		return err == nil && st.Active
	})
	if st.Mode != protocol.KeepAwakeSession {
		t.Fatalf("keep awake status = %+v", st)
	}
	// The hold shows in the setting's detail and among the sidebar's notices, which Settings, showing no sidebar, leaves for.
	ui.WaitFor("text:Keeping the computer awake", 5*time.Second)
	ui.Press("id:settings-nav-general")
	ui.WaitFor("id:settings-page-general", 3*time.Second)
	fixture.LeaveSettings(ui)
	ui.WaitFor("id:sidebar-notices", 5*time.Second)
	ui.Press("id:sidebar-notices")
	ui.WaitFor("id:sidebar-keep-awake", 5*time.Second)
	ui.Key("escape")
	if ui.Exists("id:sidebar-keep-awake") {
		// Escape closes a toast first, and the session's can come just before it.
		fixture.ExpireToasts(ui)
		ui.Key("escape")
	}
	ui.WaitForGone("id:sidebar-keep-awake", 3*time.Second)
	// The keep-awake notice opens the keep-awake setting in Settings → Daemon, though Settings last showed another section.
	ui.Press("id:sidebar-notices")
	ui.WaitFor("id:sidebar-keep-awake", 5*time.Second)
	ui.Press("id:sidebar-keep-awake")
	ui.WaitForGone("id:sidebar-keep-awake", 3*time.Second)
	ui.WaitFor("id:settings-page-daemon >> id:settings-item-daemon.keep-awake", 3*time.Second)
	ui.Settle()
	ui.Screenshot("keep-awake-settings")

	// Quitting would stop the session when the app manages the daemon without keep-running.
	ui.Post(func() { app.Lifecycle.Mode.Set(string(localdaemon.ModeManaged)) })
	var stopped atomic.Int32
	ui.WaitUntil(10*time.Second, func() bool {
		ui.Post(func() { stopped.Store(int32(app.SessionsStoppedByQuit())) })
		return stopped.Load() == 1
	})
	ui.RequestQuit(false)
	ui.WaitFor("id:quit-guard", 3*time.Second)
	ui.WaitFor("text:1 session running", 3*time.Second)
	ui.WaitFor("id:quit-guard-action", 3*time.Second)
	if ui.Quits != 0 {
		t.Fatalf("the first quit request went through (%d quits)", ui.Quits)
	}
	ui.Settle()
	ui.Screenshot("keep-awake-quit-guard")

	// A second request within the window quits.
	ui.RequestQuit(false)
	if ui.Quits != 1 {
		t.Fatalf("a second quit request within the window did not quit (%d quits)", ui.Quits)
	}
	// Once the window has passed, a request asks again; the toast's action keeps the daemon running and quits.
	ui.Advance(3 * time.Second)
	ui.RequestQuit(false)
	if ui.Quits != 1 {
		t.Fatalf("a quit request after the window went through (%d quits)", ui.Quits)
	}
	ui.WaitFor("id:quit-guard-action", 3*time.Second)
	ui.Press("id:quit-guard-action")
	var keep atomic.Bool
	ui.Post(func() { keep.Store(app.Lifecycle.KeepRunning.Get()) })
	ui.Settle()
	if !keep.Load() {
		t.Fatal("Keep daemon running and quit did not set keep-running")
	}
	ui.WaitUntil(3*time.Second, func() bool { return ui.Quits == 2 })

	// With the guard switched off, a quit goes through even while sessions would stop.
	ui.Post(func() { app.SetKeepDaemonRunning(false) })
	ui.Press("id:settings-daemon-quit-guard")
	ui.RequestQuit(false)
	if ui.Quits != 3 {
		t.Fatalf("a quit with the guard off was held (%d quits)", ui.Quits)
	}

	// A daemon that stops takes its sleep assertion with it, so the indicator does not outlive the connection.
	d.Close()
	ui.WaitForGone("id:sidebar-notices", 10*time.Second)
}

// delegatingProvider ends its turn at once and leaves a subagent running until the test ends it through the reporter.
type delegatingProvider struct {
	*providers.MockProvider
	reporter chan providers.BackgroundReporter
}

func (p delegatingProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	sink.OnAssistantDelta("A subagent is reading the package docs. I will report once it is done.")
	req.Background.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "docs", Title: "Explore", Description: "Read the package docs", Status: protocol.ProviderSubagentRunning, Background: true})
	p.reporter <- req.Background
	return providers.TurnResult{}, nil
}

// QuitAsksAboutSubagents asks before a quit that would stop only a subagent: its session ended its turn, but the work goes on.
func QuitAsksAboutSubagents(t *testing.T) {
	prov := delegatingProvider{providers.NewMockProvider(), make(chan providers.BackgroundReporter, 1)}
	ui, d, app := startKeepAwakeApp(t, 1280, 820, prov)
	ui.WaitFor("id:home-surface", 3*time.Second)
	showDemoHostname(ui, app)
	cl := fixture.DialTestDaemon(t, d)
	dir, err := os.MkdirTemp("/tmp", "quit-subagent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Package docs",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Survey the docs"},
		InitialPrompt:  "Survey the package docs in the background",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	reporter := <-prov.reporter
	ui.Post(func() { app.Lifecycle.Mode.Set(string(localdaemon.ModeManaged)) })
	// turnOver and stopped are what the app itself knows of the session.
	var turnOver atomic.Bool
	var stopped atomic.Int32
	look := func() {
		ui.Post(func() {
			for _, a := range app.Sessions.GetUntracked() {
				turnOver.Store(a.ID == res.Session.ID && a.Status == protocol.SessionStatusIdle && len(a.ProviderSubagents) == 1)
			}
			stopped.Store(int32(app.SessionsStoppedByQuit()))
		})
	}
	ui.WaitUntil(10*time.Second, func() bool { look(); return turnOver.Load() && stopped.Load() == 1 })
	ui.RequestQuit(false)
	ui.WaitFor("id:quit-guard", 3*time.Second)
	ui.WaitFor("text:1 session running", 3*time.Second)
	if ui.Quits != 0 {
		t.Fatalf("the quit went through while the subagent ran (%d quits)", ui.Quits)
	}
	ui.Settle()
	ui.Screenshot("quit-guard-subagent")

	reporter.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "docs", Status: protocol.ProviderSubagentCompleted})
	ui.WaitUntil(10*time.Second, func() bool { look(); return stopped.Load() == 0 })
	ui.Advance(3 * time.Second)
	ui.RequestQuit(false)
	if ui.Quits != 1 {
		t.Fatalf("a quit with nothing running was held (%d quits)", ui.Quits)
	}
}

// NoticesPopoverClosesWithBell hides the sidebar's notices bell while its list is open, as a host that disconnects and reconnects does: the bell comes back closed, not with the list open by itself.
func NoticesPopoverClosesWithBell(t *testing.T) {
	ui, d, app := startKeepAwakeApp(t, 1280, 900)
	ui.WaitFor("id:home-surface", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := cl.SetKeepAwake(ctx, protocol.KeepAwakeOn)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Active {
		t.Fatalf("keep awake status = %+v", st)
	}
	ui.WaitFor("id:sidebar-notices", 5*time.Second)
	ui.Press("id:sidebar-notices")
	ui.WaitFor("id:sidebar-keep-awake", 3*time.Second)
	var held protocol.KeepAwakeStatus
	ui.Post(func() {
		held = app.Lifecycle.KeepAwake.GetUntracked()
		off := held
		off.Active = false
		app.Lifecycle.KeepAwake.Set(off)
	})
	ui.WaitForGone("id:sidebar-notices", 3*time.Second)
	ui.Post(func() { app.Lifecycle.KeepAwake.Set(held) })
	ui.WaitFor("id:sidebar-notices", 3*time.Second)
	if ui.Exists("id:sidebar-keep-awake") {
		t.Fatal("the notices list opened by itself when the bell came back")
	}
}

// KeepAwakeRefused keeps the computer awake on a system that does not allow it, as Linux may for a user who does not sit at it: the setting says so, and the sidebar claims nothing.
func KeepAwakeRefused(t *testing.T) {
	refused := errors.New("the system does not let this user keep the computer awake: Access denied")
	ui, d, app := startSleepLockApp(t, 1280, 900, func(func(error)) (power.Assertion, error) { return nil, refused })
	ui.WaitFor("id:home-surface", 3*time.Second)
	showDemoHostname(ui, app)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := fixture.DialTestDaemon(t, d).SetKeepAwake(ctx, protocol.KeepAwakeOn)
	if err != nil {
		t.Fatal(err)
	}
	if st.Active || st.Error != refused.Error() {
		t.Fatalf("keep awake status = %+v", st)
	}
	fixture.WaitState(t, ui, 5*time.Second, func() bool { return app.Lifecycle.KeepAwake.GetUntracked() == st })
	ui.Settle()
	if ui.Exists("id:sidebar-notices") {
		t.Fatal("the sidebar shows the notices bell while the computer may sleep")
	}
	ui.Post(func() { app.OpenSetting("daemon.keep-awake") })
	ui.WaitFor("id:settings-daemon-keep-awake-row >> text:Could not keep awake: "+refused.Error(), 5*time.Second)
	ui.Settle()
	ui.Screenshot("keep-awake-refused")
}

// KeepAwakePartial keeps the computer awake on a system that grants only part of it, as Linux does for a daemon started over SSH: the sidebar and the setting say that a desktop can still put it to sleep.
func KeepAwakePartial(t *testing.T) {
	ui, d, app := startSleepLockApp(t, 1280, 900, func(func(error)) (power.Assertion, error) { return heldAwake{partial: true}, nil })
	ui.WaitFor("id:home-surface", 3*time.Second)
	showDemoHostname(ui, app)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := fixture.DialTestDaemon(t, d).SetKeepAwake(ctx, protocol.KeepAwakeOn)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Active || !st.Partial {
		t.Fatalf("keep awake status = %+v", st)
	}
	ui.WaitFor("id:sidebar-notices", 5*time.Second)
	ui.Press("id:sidebar-notices")
	ui.WaitFor("text:Partly keeping the computer awake", 3*time.Second)
	ui.Settle()
	ui.Screenshot("keep-awake-partial-sidebar")
	ui.Press("id:sidebar-keep-awake")
	ui.WaitFor("id:settings-daemon-keep-awake-row >> text:Keeping the computer awake, unless a desktop on it puts it to sleep", 5*time.Second)
	ui.Settle()
	ui.Screenshot("keep-awake-partial")
}
