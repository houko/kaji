//go:build !js

package chat

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnEnds covers a turn that ends before it was done: one stopped with the composer's button says after how long, one the daemon's end cut off says that Kaji quit, and the working line is gone from both. A phone words the first the same way.
func TurnEnds(t *testing.T) {
	t.Run("stopped", func(t *testing.T) {
		app, d := fixture.StartTestApp(t, 1280, 820)
		app.WaitFor("id:welcome-start-demo", 3*time.Second)
		cl := fixture.DialTestDaemon(t, d)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: harborDir(t), Title: "Watch the build", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Watch the build"}, InitialPrompt: "Follow the build log, hang forever"})
		if err != nil || res.Session == nil {
			t.Fatalf("create workspace: %v", err)
		}
		fixture.RevealRow(app, res.Workspace.ID)
		app.Press("id:ws-row-" + res.Workspace.ID)
		app.WaitFor("id:session-conversation >> text:/tail -f build.log/ >> nth=0", 8*time.Second)
		app.Press("id:session-composer >> label:Stop")
		app.WaitFor("id:session-conversation >> id:turn-interrupted >> text:/^Stopped after /", 8*time.Second)
		app.WaitForGone("id:turn-elapsed", 8*time.Second)
		app.Settle()
		app.Screenshot("turn-ends/01-stopped")
	})
	t.Run("cut-off", func(t *testing.T) {
		d, err := server.Start(server.Options{HomeDir: cutOffHome(t), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
		fixture.RevealRow(app, "ws-harbor")
		app.Press("id:ws-row-ws-harbor")
		app.WaitFor("id:session-conversation >> id:turn-interrupted >> text:Kaji quit unexpectedly before this turn was done", 8*time.Second)
		if app.Exists("id:turn-elapsed") {
			t.Error("the turn that was cut off still counts its time")
		}
		app.Settle()
		app.Screenshot("turn-ends/02-cut-off")
	})
	t.Run("phone", func(t *testing.T) {
		app, cl, _ := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: harborDir(t), Title: "Watch the build", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Watch the build"}, InitialPrompt: "Follow the build log, hang forever"})
		if err != nil || res.Session == nil {
			t.Fatalf("create workspace: %v", err)
		}
		fixture.PressMobileTab(app, "tab-spaces")
		fixture.RevealRow(app, res.Workspace.ID)
		app.Press("id:ws-row-" + res.Workspace.ID)
		app.WaitFor("text:Follow the build log, hang forever", 10*time.Second)
		if err := cl.AbortSession(ctx, res.Session.ID); err != nil {
			t.Fatal(err)
		}
		app.WaitFor("text:/^Stopped after /", 8*time.Second)
		app.Settle()
		app.Screenshot("turn-ends/03-phone")
	})
}

// harborDir makes an empty project folder. Its short neutral path keeps the machine's temp directory out of screenshots.
func harborDir(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "turn-ends-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "harbor")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// cutOffHome writes the daemon home that is left when Kaji goes away in the middle of a turn: the agent runs, and so does its command.
func cutOffHome(t *testing.T) string {
	t.Helper()
	home, dir := t.TempDir(), harborDir(t)
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	started := time.Now().Add(-4 * time.Minute).UTC()
	_, err = st.SaveProject(protocol.Project{ID: "proj-harbor", Name: "harbor", Path: dir})
	must(err)
	_, err = st.SaveWorkspace(protocol.Workspace{ID: "ws-harbor", ProjectID: "proj-harbor", Title: "Run the tests", Cwd: dir})
	must(err)
	a, err := st.SaveSession(protocol.SessionSnapshot{ID: "ag-harbor", ProjectID: "proj-harbor", WorkspaceID: "ws-harbor", Cwd: dir, Title: "Run the tests", Provider: "demo", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", TurnStartedAt: &started})
	must(err)
	for _, it := range []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, Text: "Run the tests and fix what fails"},
		{Type: protocol.TimelineAssistantMessage, Text: "I start with the whole suite."},
		{Type: protocol.TimelineToolCall, CallID: "call-1", ToolName: "Bash", ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "npm test"}},
	} {
		it.TurnID = "turn-1"
		_, err := st.AppendTimelineRow(a.ID, a.Epoch, it)
		must(err)
	}
	return home
}
