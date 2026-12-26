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

// TurnRetry shows the wait of a demo turn whose model service is overloaded: the session goes on running and says when it tries again.
func TurnRetry(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "retry-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Retry demo\n"), 0o644)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Nightly build",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Test fixer"},
		InitialPrompt:  "Fix the failing test during an outage",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:turn-retry-notice", 10*time.Second)
	app.WaitFor("text:"+locales.In("en").TurnRetrySeconds("15", "1", "5"), 5*time.Second)
	app.WaitFor("text:API Error: 529 Overloaded", 5*time.Second)
	if snap, err := cl.GetSession(ctx, res.Session.ID); err != nil || snap.Status != protocol.SessionStatusRunning {
		t.Fatalf("while waiting: status %s, %v", snap.Status, err)
	}
	app.Screenshot("turn-retry-notice")

	wait, err := cl.WaitForFinish(ctx, res.Session.ID, int(time.Minute.Milliseconds()))
	if err != nil {
		t.Fatal(err)
	}
	if wait.TimedOut || wait.Session.Status != protocol.SessionStatusIdle {
		t.Fatalf("the turn did not recover: timedOut=%v status=%s", wait.TimedOut, wait.Session.Status)
	}
}
