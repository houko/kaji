//go:build !js

package chat

import (
	"context"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnElapsed covers how long a turn has run: the working line at the end of the chat counts it by the second and the sidebar row says it in minutes, and both are gone once the turn ends.
func TurnElapsed(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "turn-elapsed-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Watch the build", InitialAgent: &protocol.AgentConfig{Provider: "demo", Title: "Watch the build"}, InitialPrompt: "Follow the build log, hang forever"})
	if err != nil || res.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	// A row under the pointer shows its actions in place of the time.
	app.HoverOut()
	app.WaitFor("id:agent-conversation >> text:/tail -f build.log/ >> nth=0", 8*time.Second)
	// The agent's last updates arrive before the clock moves, as each compares the host's clock with the app's.
	time.Sleep(time.Second)
	app.Settle()

	app.FastForward(12*time.Minute + 30*time.Second)
	app.Screenshot("turn-elapsed/01-working")
	elapsed := app.WaitFor("id:agent-conversation >> id:turn-elapsed", 3*time.Second).Text
	if !regexp.MustCompile(`^12m [3-5]\ds$`).MatchString(elapsed) {
		t.Fatalf("the working line says the turn has run %q, want a little over 12m 30s", elapsed)
	}
	if row := app.Find("id:ws-state-" + res.Workspace.ID).Text; row != "12m" {
		t.Fatalf("the sidebar says the turn has run %q, want 12m", row)
	}
	app.Advance(3 * time.Second)
	if later := app.Find("id:turn-elapsed").Text; later <= elapsed {
		t.Fatalf("three seconds after %q the working line says %q", elapsed, later)
	}

	if err := cl.AbortAgent(ctx, res.Agent.ID); err != nil {
		t.Fatal(err)
	}
	app.WaitForGone("id:turn-elapsed", 8*time.Second)
}
