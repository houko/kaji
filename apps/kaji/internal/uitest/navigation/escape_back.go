//go:build !js

package navigation

import (
	"context"
	"os"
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

// startEscapeBackApp starts the app under idiom at w x h with a workspace whose demo agent hangs in its turn until it is stopped, and returns the UI, a client of the daemon and the created workspace.
func startEscapeBackApp(t *testing.T, idiom core.Idiom, w, h core.Points) (*nsgotest.App, *client.Client, protocol.CreateWorkspaceResponse) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(w, h), nsgotest.Idiom(idiom), fixture.EnglishStorage(nil))
	if idiom == core.IdiomPhone {
		app.WaitFor("id:control-room-surface", 3*time.Second)
	} else {
		app.WaitFor("id:home-surface", 3*time.Second)
	}
	cl := fixture.DialTestDaemon(t, d)

	dir, err := os.MkdirTemp("/tmp", "escape-back-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Nightly build",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Build watcher"},
		InitialPrompt:  "Tail the build log and hang forever",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	return app, cl, res
}

// sessionStops fails the test unless the session's turn ends.
func sessionStops(t *testing.T, cl *client.Client, sessionID, after string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	wait, err := cl.WaitForFinish(ctx, sessionID, 10000)
	if err != nil {
		t.Fatal(err)
	}
	if wait.TimedOut || wait.Session.Status == protocol.SessionStatusRunning {
		t.Fatalf("after %s the session kept running: timedOut=%v status=%s", after, wait.TimedOut, wait.Session.Status)
	}
}

func BackGestureKeepsSessionRunningOnPhone(t *testing.T) {
	app, cl, res := startEscapeBackApp(t, core.IdiomPhone, 390, 844)
	wsID, sessionID := res.Workspace.ID, res.Session.ID

	// The workspace list is the Spaces tab; choosing a row opens the running session's chat, which covers the tab bar.
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.RevealRow(app, wsID)
	app.Press("id:ws-row-" + wsID)
	app.WaitForGone("id:spaces-surface", 3*time.Second)
	app.WaitFor("id:session-conversation", 5*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	// The composer's Stop is the phone's way to interrupt, so it shows while the session runs.
	app.WaitFor("id:session-composer >> label:Stop", 5*time.Second)

	// Back only goes up to the list.
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.SessionKeepsRunning(t, cl, sessionID, "back")

	// Back again goes on to the control room, still without stopping the session; the workspace's Stop interrupts it.
	app.Back()
	app.WaitFor("id:control-room-surface", 3*time.Second)
	if !app.Find(fixture.MobileTabSelector("tab-control")).Props.Selected {
		t.Fatal("back from Spaces did not land on the control room")
	}
	fixture.SessionKeepsRunning(t, cl, sessionID, "back to the control room")
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, wsID)
	app.Press("id:ws-row-" + wsID)
	app.Press("id:session-composer >> label:Stop")
	sessionStops(t, cl, sessionID, "Stop")
}

func EscapeInterruptsSessionOnDesktop(t *testing.T) {
	app, cl, res := startEscapeBackApp(t, core.IdiomDesktop, 1280, 820)
	wsID, sessionID := res.Workspace.ID, res.Session.ID
	fixture.RevealRow(app, wsID)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:session-conversation", 5*time.Second)
	app.WaitFor("id:session-composer >> text:Stop", 5*time.Second)

	// With a menu open, Escape closes the menu and leaves the session running.
	app.RightClick("id:ws-row-" + wsID)
	app.WaitFor("id:ws-menu-rename-"+wsID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-rename-"+wsID, 3*time.Second)
	fixture.SessionKeepsRunning(t, cl, sessionID, "escape over the menu")

	// With nothing open, Escape interrupts the session.
	app.Key("escape")
	sessionStops(t, cl, sessionID, "escape")
}
