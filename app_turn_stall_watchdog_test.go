//go:build !js

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// TestKajiTurnStallWatchdog stops a demo turn whose shell command never returns and shows the localized stall error with the tool that was still running.
func TestKajiTurnStallWatchdog(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := dialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TurnStallMinutes != protocol.DefaultTurnStallMinutes {
		t.Fatalf("default turn stall limit = %d", cfg.TurnStallMinutes)
	}
	cfg.TurnStallMinutes = 1
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "stall-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Stall demo\n"), 0o644)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:           dir,
		Title:         "Nightly build",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Build watcher"},
		InitialPrompt: "Tail the build log and hang forever",
	})
	if err != nil || res.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}

	app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:agent-conversation", 5*time.Second)

	// With no progress for the one-minute limit (counted in one-minute slices), the watchdog stops the turn.
	wait, err := cl.WaitForFinish(ctx, res.Agent.ID, int((3 * time.Minute).Milliseconds()))
	if err != nil {
		t.Fatal(err)
	}
	if wait.TimedOut || wait.Agent.Status != protocol.AgentStatusError {
		t.Fatalf("turn was not stopped: timedOut=%v status=%s", wait.TimedOut, wait.Agent.Status)
	}
	// The row is in the app's language, which follows the test machine's system language.
	app.WaitUntil(5*time.Second, func() bool {
		for _, lang := range []string{"en", "zh-Hans", "ja"} {
			msgs := locales.In(lang)
			if app.Exists("text:"+msgs.AgentTurnStalled("1")) && app.Exists("text:"+msgs.AgentTurnStalledTools("Bash")) {
				return true
			}
		}
		return false
	})
	app.Settle()
	app.Screenshot("turn-stall-error-row")

	// The stopped agent takes the next prompt right away instead of queueing it behind the hung turn.
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: res.Agent.ID, Text: "Summarize the build status"}); err != nil {
		t.Fatal(err)
	}
	if wait, err = cl.WaitForFinish(ctx, res.Agent.ID, 20000); err != nil || wait.Agent.Status != protocol.AgentStatusIdle {
		t.Fatalf("follow-up turn: status=%s err=%v", wait.Agent.Status, err)
	}
}
