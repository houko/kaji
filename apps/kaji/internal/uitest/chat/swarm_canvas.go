//go:build !js

package chat

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SwarmCanvas watches a demo swarm paint: the canvas opens from the lead's chat while it works, shows its painters and leads to their chats.
func SwarmCanvas(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 10*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SwarmMaxLoad = 1_000_000 // whatever else this computer does
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "canvas-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	prompt := "Paint a small sunset with a swarm"
	if os.Getenv("KAJI_CANVAS_FULL") != "" {
		prompt = "Paint a sunset with a swarm"
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Sunset", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Lead painter"}, InitialPrompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 15*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)
	app.WaitFor("id:station-canvas", 15*time.Second)
	app.Press("id:station-canvas")
	app.WaitFor("id:canvas-picture", 5*time.Second)
	app.WaitFor("id:canvas-painters", 10*time.Second)
	time.Sleep(2500 * time.Millisecond)
	app.Settle()
	app.Screenshot("swarm-canvas/painting")
	app.Press("id:canvas-names")
	app.Settle()

	// Everybody leaves when done, and the picture stays.
	app.WaitUntil(60*time.Second, func() bool {
		// The picture moves on with the frames of the app's clock, which stands still on a target.
		app.Advance(50 * time.Millisecond)
		return !app.Exists("id:canvas-painters")
	})
	app.Settle()
	app.Screenshot("swarm-canvas/finished")
	app.WaitFor("label:Canvas, 0 workers at work", 5*time.Second)

	fixture.ShowTools(app)
	sessions, err := cl.ListSessions(ctx, res.Workspace.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range sessions {
		if tab := "id:session-tab-" + a.ID; app.Exists(tab) != (a.Labels[protocol.LabelCanvas] == a.ID) {
			t.Errorf("tab of %s: shown is %v", a.Title, app.Exists(tab))
		}
	}
	// The tab closes, and opening it again brings the picture back.
	app.Press("id:tab-close-canvas")
	app.WaitForGone("id:canvas-picture", 5*time.Second)
	app.WaitFor("id:btn-canvas", 5*time.Second)
	app.Press("id:btn-canvas")
	app.WaitFor("id:canvas-picture", 5*time.Second)
	time.Sleep(500 * time.Millisecond)
	app.Settle()
	app.Screenshot("swarm-canvas/reopened")
}
