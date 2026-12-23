//go:build !js

package agents

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MultiAgentSplit covers the agent split: Open in split from a sidebar row's menu shows a second agent's chat beside the main one, its own composer sends to that agent, its permission card is answered in the attention slot, Swap and Ungroup work, a row dragged onto the chat's right edge opens the split, the keyboard toggles it, and a compact window shows no split and turns the shortcut into navigation.
func MultiAgentSplit(t *testing.T) {
	app, cl, impl := fixture.StartApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	wsID := impl.WorkspaceID

	review, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: wsID, Cwd: impl.Cwd, Config: protocol.AgentConfig{Provider: "demo", Title: "Review the analysis"}})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:agent-tab-"+review.ID, 5*time.Second)
	app.Press("id:agent-tab-" + impl.ID)

	// 1. The workspace row's menu opens its other agent beside the one on screen; both transcripts show.
	// The pointer on the row holds the list still, as a mouse does, so the row does not move to another group under its menu as the demo agent finishes.
	fixture.RevealRow(app, wsID)
	app.Hover("id:ws-row-" + wsID)
	app.RightClick("id:ws-row-" + wsID)
	app.WaitFor("id:ws-menu-split-"+wsID, 3*time.Second)
	app.Press("id:ws-menu-split-" + wsID)
	app.WaitFor("id:split-pane-host >> id:pane-agent-split", 3*time.Second)
	app.WaitFor("id:recipient-main", 3*time.Second)
	if app.Find("id:agent-split-title").Text != "Review the analysis" || !strings.Contains(app.Find("id:recipient-split").Text, "Review the analysis") || strings.Contains(app.Find("id:recipient-main").Text, "Review the analysis") {
		t.Fatal("split header or composer addresses the wrong agent")
	}
	app.WaitFor("id:agent-conversation >> text:/Analysis for/ >> nth=0", 3*time.Second)
	app.WaitFor("id:agent-split-conversation >> text:No messages yet.", 3*time.Second)

	// 2. The split composer sends to the split agent, whose permission card shows in the workspace's attention slot, named after it, and is answered there.
	app.Type("id:agent-split-composer", "Run shell verification with permission")
	app.Key("enter")
	app.WaitFor("id:attention-slot >> id:perm-allow-once", 8*time.Second)
	app.WaitFor("id:attention-header >> text:Review the analysis", 3*time.Second)
	if a := fixture.AgentAttention(t, cl, review.ID); len(a.PendingPermissions) != 1 {
		t.Fatalf("the reviewer has %d pending permissions, want the one its prompt asked for", len(a.PendingPermissions))
	}
	if a := fixture.AgentAttention(t, cl, impl.ID); a.LastUserText == "Run shell verification with permission" {
		t.Fatal("the split composer sent to the main agent")
	}
	app.Settle()
	app.Screenshot("multi-agent-split/01-split-permission")
	app.Press("id:attention-slot >> id:perm-allow-once")
	app.WaitForGone("id:attention-slot >> id:permission-card", 8*time.Second)
	if _, err := cl.WaitForFinish(ctx, review.ID, 10000); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:agent-split-conversation >> text:/Analysis for/ >> nth=0", 10*time.Second)
	app.Settle()
	app.Screenshot("multi-agent-split/02-split-answered")

	// 3. Swap puts the reviewer in the main view and the implementer beside it; Ungroup closes the split.
	app.Press("id:agent-split-swap")
	app.WaitFor("id:agent-conversation >> text:Run shell verification with permission >> nth=0", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return !app.Exists("id:pane-agent-split >> text:Review the analysis") })
	app.Press("id:agent-split-ungroup")
	app.WaitForGone("id:pane-agent-split", 3*time.Second)

	// 4. A sidebar row dropped on the chat's right edge opens the split.
	app.DragTo("id:ws-row-"+wsID, "id:agent-split-drop-zone")
	app.WaitFor("id:split-pane-host >> id:pane-agent-split", 3*time.Second)
	app.WaitFor("id:agent-split-conversation >> text:/Analysis for/ >> nth=0", 3*time.Second)
	app.Settle()
	app.Screenshot("multi-agent-split/03-drag-to-edge")

	// The keyboard toggle closes the split and opens the most recent other agent again.
	app.Key("mod+shift+\\")
	app.WaitForGone("id:pane-agent-split", 3*time.Second)
	app.Key("mod+shift+\\")
	app.WaitFor("id:split-pane-host >> id:pane-agent-split", 3*time.Second)

	// 5. A compact window keeps the split for later but does not show it; the shortcut there opens the other agent.
	app.Resize(520, 820)
	app.WaitForGone("id:pane-agent-split", 3*time.Second)
	// The first press drops the split that is kept, the second opens the other agent.
	app.Key("mod+shift+\\")
	app.Key("mod+shift+\\")
	app.WaitUntil(3*time.Second, func() bool {
		return !app.Exists("id:agent-conversation >> text:Run shell verification with permission")
	})
	app.WaitFor("id:agent-conversation >> text:/Analysis for/ >> nth=0", 3*time.Second)
	if app.Exists("id:pane-agent-split") {
		t.Fatal("a compact window shows the split")
	}
	app.Settle()
	app.Screenshot("multi-agent-split/04-compact")
}
