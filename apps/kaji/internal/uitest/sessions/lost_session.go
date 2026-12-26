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

// LostSession sends a message to a demo agent that no longer has the conversation: the chat says that it starts over with the history and the message is answered.
func LostSession(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "lost-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Lost session demo\n"), 0o644)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Release notes",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release notes"},
		InitialPrompt:  "Draft the release notes",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	finish := func() {
		t.Helper()
		wait, err := cl.WaitForFinish(ctx, res.Session.ID, int(time.Minute.Milliseconds()))
		if err != nil {
			t.Fatal(err)
		}
		if wait.TimedOut || wait.Session.Status != protocol.SessionStatusIdle {
			t.Fatalf("the turn did not finish: timedOut=%v status=%s", wait.TimedOut, wait.Session.Status)
		}
	}
	finish()
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: res.Session.ID, Text: "Pick this up after a long break"}); err != nil {
		t.Fatal(err)
	}
	finish()
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:compaction-card", 10*time.Second)
	app.ScrollIntoView("id:compaction-card")
	app.WaitFor("text:"+locales.In("en").CompactionHandoff(), 5*time.Second)
	app.WaitFor("text:"+locales.In("en").CompactionSessionLost(), 5*time.Second)
	app.Screenshot("lost-session-starts-over")
}
