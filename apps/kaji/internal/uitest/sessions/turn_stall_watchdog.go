//go:build !js

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnStallWatchdog stops a demo turn whose shell command never returns and shows the localized stall error with the tool that was still running.
func TurnStallWatchdog(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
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
		Cwd:            dir,
		Title:          "Nightly build",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Build watcher"},
		InitialPrompt:  "Tail the build log and hang forever",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}

	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)

	// With no progress for the one-minute limit (counted in one-minute slices), the watchdog stops the turn.
	wait, err := cl.WaitForFinish(ctx, res.Session.ID, int((3 * time.Minute).Milliseconds()))
	if err != nil {
		t.Fatal(err)
	}
	if wait.TimedOut || wait.Session.Status != protocol.SessionStatusError {
		t.Fatalf("turn was not stopped: timedOut=%v status=%s", wait.TimedOut, wait.Session.Status)
	}
	msgs := locales.In("en")
	app.WaitFor("text:"+msgs.SessionTurnStalled("1"), 5*time.Second)
	app.WaitFor("text:"+msgs.SessionTurnStalledTools("Bash"), 5*time.Second)
	app.Settle()
	app.Screenshot("turn-stall-error-row")

	// The stopped session takes the next prompt right away instead of queueing it behind the hung turn.
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: res.Session.ID, Text: "Summarize the build status"}); err != nil {
		t.Fatal(err)
	}
	if wait, err = cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil || wait.Session.Status != protocol.SessionStatusIdle {
		t.Fatalf("follow-up turn: status=%s err=%v", wait.Session.Status, err)
	}
}
