//go:build !js

package chat

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnElapsed covers how long a turn has run: the working line at the end of the chat counts it by the second and the sidebar row says what the session does and the time in minutes, and both are gone once the turn ends.
func TurnElapsed(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "turn-elapsed-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir, elsewhere := filepath.Join(root, "app"), filepath.Join(root, "elsewhere")
	for _, d := range []string{dir, elsewhere} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Watch the build", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Watch the build"}, InitialPrompt: "Follow the build log, hang forever"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation >> text:/tail -f build.log/ >> nth=0", 8*time.Second)
	// The session's last updates arrive before the clock moves, as each compares the host's clock with the app's.
	time.Sleep(time.Second)
	app.Settle()

	app.FastForward(12*time.Minute + 30*time.Second)
	app.Screenshot("turn-elapsed/01-working")
	elapsed := app.WaitFor("id:session-conversation >> id:turn-elapsed", 3*time.Second).Text
	if !regexp.MustCompile(`^12m [3-5]\ds$`).MatchString(elapsed) {
		t.Fatalf("the working line says the turn has run %q, want a little over 12m 30s", elapsed)
	}
	app.Advance(3 * time.Second)
	if later := app.Find("id:turn-elapsed").Text; later <= elapsed {
		t.Fatalf("three seconds after %q the working line says %q", elapsed, later)
	}

	// The selected row and the one under the pointer show their actions in place of the time.
	other, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: elsewhere, Title: "Elsewhere"})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, other.Workspace.ID)
	app.Press("id:ws-row-" + other.Workspace.ID)
	app.HoverOut()
	if row := app.WaitFor("id:ws-state-"+res.Workspace.ID, 3*time.Second).Text; row != "12m" {
		t.Fatalf("the sidebar says %q, want 12m", row)
	}
	if doing := app.WaitFor("id:ws-activity-"+res.Workspace.ID, 3*time.Second).Text; doing != "Waiting" {
		t.Fatalf("the sidebar says the session is %q, want Waiting", doing)
	}
	app.Settle()
	app.Screenshot("turn-elapsed/02-sidebar")
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:turn-elapsed", 3*time.Second)

	if err := cl.AbortSession(ctx, res.Session.ID); err != nil {
		t.Fatal(err)
	}
	app.WaitForGone("id:turn-elapsed", 8*time.Second)
}
