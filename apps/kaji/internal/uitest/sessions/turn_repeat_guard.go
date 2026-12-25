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

// TurnRepeatGuard stops a demo turn that runs one failing command over and over and shows what it repeated, in every language of the app.
func TurnRepeatGuard(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "repeat-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Repeat demo\n"), 0o644)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Nightly build",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Build fixer"},
		InitialPrompt:  "Keep retrying the build",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)

	wait, err := cl.WaitForFinish(ctx, res.Session.ID, int(time.Minute.Milliseconds()))
	if err != nil {
		t.Fatal(err)
	}
	if wait.TimedOut || wait.Session.Status != protocol.SessionStatusError {
		t.Fatalf("turn was not stopped: timedOut=%v status=%s", wait.TimedOut, wait.Session.Status)
	}
	msgs := locales.In("en")
	app.WaitFor("text:"+msgs.SessionTurnRepeated(), 5*time.Second)
	app.WaitFor("text:"+msgs.SessionTurnRepeatedCall("Bash", "20"), 5*time.Second)
	app.Settle()
	app.Screenshot("turn-repeat-error-row")
}
