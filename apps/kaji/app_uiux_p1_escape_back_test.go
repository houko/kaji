//go:build !js

package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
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
		return RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(w, h), nsgotest.Idiom(idiom), englishStorage(nil))
	app.WaitFor("id:home-surface", 3*time.Second)
	cl := dialTestDaemon(t, d)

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

// agentKeepsRunning fails the test unless the agent's turn is still going a moment later: a stop would end it at once.
func agentKeepsRunning(t *testing.T, cl *client.Client, agentID, after string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wait, err := cl.WaitForFinish(ctx, agentID, 1500)
	if err != nil {
		t.Fatal(err)
	}
	if !wait.TimedOut || wait.Agent.Status != protocol.AgentStatusRunning {
		t.Fatalf("after %s the agent stopped: timedOut=%v status=%s", after, wait.TimedOut, wait.Agent.Status)
	}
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

func TestKajiBackGestureKeepsAgentRunningOnPhone(t *testing.T) {
	app, cl, res := startEscapeBackApp(t, core.IdiomPhone, 390, 844)
	wsID, agentID := res.Workspace.ID, res.Agent.ID

	// The workspace list is the Spaces tab; choosing a row opens the running agent's chat, which covers the tab bar.
	app.Press("id:tab-spaces")
	app.WaitFor("id:spaces-surface", 3*time.Second)
	revealRow(app, wsID)
	app.Press("id:ws-row-" + wsID)
	app.WaitForGone("id:spaces-surface", 3*time.Second)
	app.WaitFor("id:agent-conversation", 5*time.Second)
	app.WaitForGone("id:tabbar", 3*time.Second)
	// The composer's Stop is the phone's way to interrupt, so it shows while the agent runs.
	app.WaitFor("id:agent-composer >> text:Stop", 5*time.Second)

	// Back only goes up to the list.
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	agentKeepsRunning(t, cl, agentID, "back")

	// Back again goes on to Home, still without stopping the agent; the workspace's Stop interrupts it.
	app.Back()
	app.WaitFor("id:home-surface", 3*time.Second)
	if !app.Find("id:tab-home").Props.Selected {
		t.Fatal("back from Spaces did not land on Home")
	}
	agentKeepsRunning(t, cl, agentID, "back to Home")
	app.Press("id:tab-spaces")
	revealRow(app, wsID)
	app.Press("id:ws-row-" + wsID)
	app.Press("id:agent-composer >> text:Stop")
	agentStops(t, cl, agentID, "Stop")
}

func TestKajiEscapeInterruptsAgentOnDesktop(t *testing.T) {
	app, cl, res := startEscapeBackApp(t, core.IdiomDesktop, 1280, 820)
	wsID, agentID := res.Workspace.ID, res.Agent.ID
	revealRow(app, wsID)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:agent-conversation", 5*time.Second)
	app.WaitFor("id:agent-composer >> text:Stop", 5*time.Second)

	// With a menu open, Escape closes the menu and leaves the agent running.
	app.RightClick("id:ws-row-" + wsID)
	app.WaitFor("id:ws-menu-rename-"+wsID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-rename-"+wsID, 3*time.Second)
	agentKeepsRunning(t, cl, agentID, "escape over the menu")

	// With nothing open, Escape interrupts the agent.
	app.Key("escape")
	agentStops(t, cl, agentID, "escape")
}
