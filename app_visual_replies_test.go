package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/daemon/server"
	"github.com/yldm/kaji/pkg/protocol"
)

// seedVisualReplies runs demo turns that publish charts through render_visual and returns the workspace and the visual IDs in order.
func seedVisualReplies(t *testing.T, d *server.Daemon, prompts ...string) (protocol.CreateWorkspaceResponse, []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "visuals-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:           dir,
		Title:         "Test timing",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Test timing review"},
		InitialPrompt: prompts[0],
	})
	if err != nil || res.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Agent.ID, 20000); err != nil {
		t.Fatal(err)
	}
	for _, p := range prompts[1:] {
		if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: res.Agent.ID, Text: p}); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Agent.ID, 20000); err != nil {
			t.Fatal(err)
		}
	}
	page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{AgentID: res.Agent.ID, Direction: protocol.TimelineDirectionTail, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range page.Rows {
		if r.Item.Type == protocol.TimelineVisual {
			ids = append(ids, r.Item.VisualID)
		}
	}
	if len(ids) != len(prompts) {
		t.Fatalf("expected %d visuals in the timeline, got %d", len(prompts), len(ids))
	}
	return res, ids
}

func TestKajiVisualRepliesVisualAcceptance(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	res, ids := seedVisualReplies(t, d, "Show a chart of test time by package", "Chart it again")
	shown, gone := ids[0], ids[1]

	// The second visual's page is gone, as when its worktree was archived and removed.
	if err := os.Remove(filepath.Join(res.Workspace.Cwd, filepath.FromSlash(protocol.VisualPath(gone)))); err != nil {
		t.Fatal(err)
	}

	app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:agent-conversation", 5*time.Second)
	app.WaitFor("id:timeline-visual-"+shown, 5*time.Second)
	app.WaitFor("id:visual-webview-"+shown, 5*time.Second)
	app.WaitFor("id:visual-unavailable-"+gone, 5*time.Second)
	app.ScrollIntoView("id:timeline-visual-" + shown)
	time.Sleep(800 * time.Millisecond)
	app.Settle()
	app.Screenshot("visual-replies/chat-card")

	// Copy HTML hands over the stored page, CSP included.
	app.Press("id:visual-copy-" + shown)
	app.WaitUntil(3*time.Second, func() bool {
		return strings.Contains(app.Clipboard, "Content-Security-Policy") && strings.Contains(app.Clipboard, "Test time by package")
	})

	// Expand opens the visual in a large dialog.
	app.Press("id:visual-expand-" + shown)
	app.WaitFor("id:visual-expanded-"+shown, 3*time.Second)
	app.WaitFor("id:visual-expanded-webview-"+shown, 3*time.Second)
	time.Sleep(800 * time.Millisecond)
	app.Settle()
	app.Screenshot("visual-replies/expanded")
	app.Key("escape")
	app.WaitForGone("id:visual-expanded-webview-"+shown, 3*time.Second)

	// The visuals tool group can be switched off for every agent.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-hosts")
	app.WaitFor("id:settings-tool-group-visuals", 3*time.Second)
	app.Press("id:settings-tool-group-visuals")
	deadline := time.Now().Add(5 * time.Second)
	for d.Config().KajiToolGroupEnabled(protocol.KajiToolGroupVisuals) {
		if time.Now().After(deadline) {
			t.Fatal("visuals tool group was not disabled in the daemon config")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
