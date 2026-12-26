//go:build !js

package navigation

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// windowApp is Kaji in its main window on one system.
type windowApp struct {
	*nsgotest.App
	st     *state.AppState
	window *desktop.Window
	cl     *client.Client
}

func startWindowApp(t *testing.T, env core.Environment, storage map[string]string) *windowApp {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	a := &windowApp{cl: fixture.DialTestDaemon(t, d)}
	env.Idiom, env.Lifecycle = core.IdiomDesktop, core.LifecycleActive
	a.App = nsgotest.StartApp(t, func(root *core.Scope) {
		root.SetMainView(func(cx *core.Scope) core.Node {
			a.window = desktop.CurrentWindow(cx)
			a.st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
			return shell.Root{App: a.st}
		})
	}, nsgotest.Size(1280, 820), nsgotest.Environment(env), fixture.EnglishStorage(storage))
	a.NotificationAnswer = core.NotificationsGranted
	return a
}

// expect fails the test unless the window shows as want says and the app was asked to quit quits times with success.
func (a *windowApp) expect(t *testing.T, after string, want bool, quits int) {
	t.Helper()
	a.Settle()
	if a.window.Closed() || a.window.Visible() != want || a.Quits != quits {
		t.Fatalf("after %s: closed %t, visible %t, %d quits; want an open window, visible %t, %d quits", after, a.window.Closed(), a.window.Visible(), a.Quits, want, quits)
	}
}

// hide closes the window as the user does, which has to leave the app running without it.
func (a *windowApp) hide(t *testing.T) {
	t.Helper()
	if a.CloseWindow() {
		t.Fatal("closing the window ended it")
	}
	a.expect(t, "closing the window", false, 0)
}

func (a *windowApp) fromTray(item string) {
	a.ClickTray("index:0", core.MouseButtonRight)
	a.ChoosePopup(item)
}

// WithoutWindow covers Kaji without its window: on macOS, and elsewhere while a tray icon shows, closing the window only hides it, and the Dock, the tray, a menu item, a link and a notification bring it back; the system-wide keys and new sessions go on meanwhile, and quitting asks in the window as it does otherwise; without a tray icon closing it ends the app as before, and a window that lost its tray icon comes back; and a start at login opens no window for a user who chose that.
func WithoutWindow(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("only the test's own window server closes the main window")
	}
	t.Run("macOS", func(t *testing.T) {
		a := startWindowApp(t, core.Environment{OS: core.OSMacOS}, nil)
		a.WaitFor("id:home-surface", 5*time.Second)
		// The menu bar has no room for the icon; the Dock is there all the same.
		a.SetTrayVisible("index:0", false)
		a.hide(t)
		a.Launch(nsgotest.Launch{})
		a.expect(t, "a click on the Dock icon", true, 0)

		a.hide(t)
		a.ChooseMenu("View", "Command Center")
		a.expect(t, "opening the command center", true, 0)
		a.WaitFor("id:command-center-palette", 3*time.Second)
		a.Key("escape")
		a.hide(t)
		a.OpenLinks("kaji://new?prompt=hello")
		a.expect(t, "opening a link", true, 0)

		// A session goes on without the window and tells when it needs the user.
		a.hide(t)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := a.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
			Cwd: t.TempDir(), Title: "Overnight", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Migrate storage"}, InitialPrompt: "Run shell verification with permission",
		})
		if err != nil || res.Session == nil {
			t.Fatalf("create workspace: %v", err)
		}
		note := protocol.SessionNotificationID(res.Session.ID)
		a.WaitUntil(10*time.Second, func() bool {
			return slices.ContainsFunc(a.Notifications, func(n core.Notification) bool { return n.ID == note })
		})
		a.expect(t, "the notification", false, 0)
		a.PressNotification(note)
		a.expect(t, "a press on the notification", true, 0)
		a.WaitUntil(5*time.Second, func() bool { return a.st.SelectedSessionID.GetUntracked() == res.Session.ID })

		// Quitting would stop the session, so it asks, and shows where.
		a.st.Lifecycle.Mode.Set(string(localdaemon.ModeManaged))
		a.WaitUntil(10*time.Second, func() bool { return a.st.SessionsStoppedByQuit() == 1 })
		a.hide(t)
		a.RequestQuit(false)
		a.expect(t, "the first request to quit", true, 0)
		a.WaitFor("id:quit-guard", 3*time.Second)
		a.RequestQuit(false)
		a.expect(t, "the second request to quit", true, 1)
	})
	for name, os := range map[string]core.OS{"Windows": core.OSWindows, "Linux": core.OSLinux} {
		t.Run(name, func(t *testing.T) {
			a := startWindowApp(t, core.Environment{OS: os}, nil)
			a.WaitFor("id:home-surface", 5*time.Second)
			a.hide(t)
			a.fromTray("Show Kaji")
			a.expect(t, "Show Kaji", true, 0)
			a.hide(t)
			a.fromTray("Settings")
			a.expect(t, "Settings", true, 0)
			a.WaitFor("id:screen-settings", 3*time.Second)

			// The panel with the tray icons restarts, then stays away.
			a.hide(t)
			a.SetTrayVisible("index:0", false)
			a.Advance(3 * time.Second)
			a.SetTrayVisible("index:0", true)
			a.Advance(time.Minute)
			a.expect(t, "the restart of the tray", false, 0)
			a.SetTrayVisible("index:0", false)
			a.Advance(time.Minute)
			a.expect(t, "the end of the tray", true, 0)
			if !a.CloseWindow() || a.Quits != 1 {
				t.Fatalf("closing the window without a tray icon: closed %t, %d quits, want the end of the app", a.window.Closed(), a.Quits)
			}
		})
	}
	t.Run("login", func(t *testing.T) {
		hidden := map[string]string{"kaji.startHidden": `{"version":0,"value":true}`}
		for _, os := range []core.OS{core.OSMacOS, core.OSWindows, core.OSLinux} {
			startWindowApp(t, core.Environment{OS: os, LaunchedAtLogin: true}, nil).expect(t, "a start at login", true, 0)
			startWindowApp(t, core.Environment{OS: os}, hidden).expect(t, "a start by the user", true, 0)
			a := startWindowApp(t, core.Environment{OS: os, LaunchedAtLogin: true}, hidden)
			a.expect(t, "a start at login without a window", false, 0)
			a.Launch(nsgotest.Launch{})
			a.expect(t, "opening Kaji again", true, 0)
			a.WaitFor("id:home-surface", 5*time.Second)
		}
	})
}
