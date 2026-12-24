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
		Cwd:           dir,
		Title:         "Nightly build",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Build watcher"},
		InitialPrompt: "Tail the build log and hang forever",
	})
	if err != nil || res.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	return app, cl, res
}

// agentStops fails the test unless the agent's turn ends.
func agentStops(t *testing.T, cl *client.Client, agentID, after string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	wait, err := cl.WaitForFinish(ctx, agentID, 10000)
	if err != nil {
		t.Fatal(err)
	}
	if wait.TimedOut || wait.Agent.Status == protocol.AgentStatusRunning {
		t.Fatalf("after %s the agent kept running: timedOut=%v status=%s", after, wait.TimedOut, wait.Agent.Status)
	}
}

func BackGestureKeepsAgentRunningOnPhone(t *testing.T) {
	app, cl, res := startEscapeBackApp(t, core.IdiomPhone, 390, 844)
	wsID, agentID := res.Workspace.ID, res.Agent.ID

	// The workspace list is the Spaces tab; choosing a row opens the running agent's chat, which covers the tab bar.
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.RevealRow(app, wsID)
	app.Press("id:ws-row-" + wsID)
	app.WaitForGone("id:spaces-surface", 3*time.Second)
	app.WaitFor("id:agent-conversation", 5*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	// The composer's Stop is the phone's way to interrupt, so it shows while the agent runs.
	app.WaitFor("id:agent-composer >> label:Stop", 5*time.Second)

	// Back only goes up to the list.
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.AgentKeepsRunning(t, cl, agentID, "back")

	// Back again goes on to the control room, still without stopping the agent; the workspace's Stop interrupts it.
	app.Back()
	app.WaitFor("id:control-room-surface", 3*time.Second)
	if !app.Find(fixture.MobileTabSelector("tab-control")).Props.Selected {
		t.Fatal("back from Spaces did not land on the control room")
	}
	fixture.AgentKeepsRunning(t, cl, agentID, "back to the control room")
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, wsID)
	app.Press("id:ws-row-" + wsID)
	app.Press("id:agent-composer >> label:Stop")
	agentStops(t, cl, agentID, "Stop")
}

func EscapeInterruptsAgentOnDesktop(t *testing.T) {
	app, cl, res := startEscapeBackApp(t, core.IdiomDesktop, 1280, 820)
	wsID, agentID := res.Workspace.ID, res.Agent.ID
	fixture.RevealRow(app, wsID)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:agent-conversation", 5*time.Second)
	app.WaitFor("id:agent-composer >> text:Stop", 5*time.Second)

	// With a menu open, Escape closes the menu and leaves the agent running.
	app.RightClick("id:ws-row-" + wsID)
	app.WaitFor("id:ws-menu-rename-"+wsID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-rename-"+wsID, 3*time.Second)
	fixture.AgentKeepsRunning(t, cl, agentID, "escape over the menu")

	// With nothing open, Escape interrupts the agent.
	app.Key("escape")
	agentStops(t, cl, agentID, "escape")
}
