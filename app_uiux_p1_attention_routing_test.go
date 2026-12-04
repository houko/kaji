//go:build !js

package main

import (
	"context"
	"testing"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// TestKajiOpenAttention covers the "go handle it" entries: with the user on the Diff pane of one agent while its sibling waits on a permission, the sidebar row, workspace.navigate.next_attention and the Bots Open button each land on the sibling's chat with its permission card; a workspace with nothing pending opens as it was left; Bots' New starts a new-agent draft; and the row's menu and drag still reference the agent and open the split.
func TestKajiOpenAttention(t *testing.T) {
	app, cl, impl := startApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	wsID := impl.WorkspaceID

	review, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: wsID, Cwd: impl.Cwd, Config: protocol.AgentConfig{Provider: "demo", Title: "Review the analysis"}})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:agent-tab-"+review.ID, 5*time.Second)

	// onImplDiff puts the user where the sibling's request finds them: the first agent selected, on the Diff pane.
	onImplDiff := func() {
		t.Helper()
		app.Press("id:tab-chat")
		app.WaitFor("id:pane-chat", 3*time.Second)
		app.Press("id:agent-tab-" + impl.ID)
		app.WaitFor("id:agent-conversation >> text:/Analysis for/ >> nth=0", 3*time.Second)
		app.Press("id:tab-diff")
		app.WaitFor("id:pane-diff", 3*time.Second)
	}
	// landsOnCard asserts the sibling's chat is on screen with its permission card.
	landsOnCard := func(via string) {
		t.Helper()
		app.WaitFor("id:pane-chat", 3*time.Second)
		app.WaitFor("id:attention-slot >> id:permission-card", 3*time.Second)
		app.WaitFor("id:agent-conversation >> text:Run shell verification with permission >> nth=0", 3*time.Second)
		if app.Exists("id:pane-diff") {
			t.Fatalf("%s left the Diff pane on screen", via)
		}
		if app.Exists("id:agent-conversation >> text:/Analysis for/") {
			t.Fatalf("%s opened the first agent, not the one waiting on the user", via)
		}
	}

	// 1. Two agents; the user sits on the Diff pane while the sibling asks for a permission.
	onImplDiff()
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: review.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(8*time.Second, func() bool { return len(agentAttention(t, cl, review.ID).PendingPermissions) == 1 })
	app.Settle()
	app.Screenshot("open-attention/before-diff-pane")

	// 2. The sidebar row lands on the sibling's permission card.
	app.Press("id:ws-row-" + wsID)
	landsOnCard("the sidebar row")
	app.Settle()
	app.Screenshot("open-attention/after-lands-on-card")

	// workspace.navigate.next_attention does too.
	onImplDiff()
	app.Key("mod+shift+u")
	landsOnCard("mod+shift+u")

	// So does the Bots screen's Open.
	onImplDiff()
	app.Press("id:nav-bots")
	app.WaitFor("id:bots-open-"+review.ID, 3*time.Second)
	app.Press("id:bots-open-" + review.ID)
	app.WaitFor("id:workspace-surface", 3*time.Second)
	landsOnCard("Bots Open")

	// 3. With nothing pending, the row opens the workspace as it was left.
	app.Press("id:attention-slot >> id:perm-allow-once")
	app.WaitForGone("id:attention-slot >> id:permission-card", 8*time.Second)
	readWorkspaceFinish(t, app, cl, wsID)
	onImplDiff()
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:pane-diff", 3*time.Second)
	if app.Exists("id:pane-chat") {
		t.Fatal("a workspace with nothing pending opened on its chat, not the Diff pane it was left on")
	}

	// The Bots screen's New starts the same new-agent draft as the chat's New: the chat, with no agent selected.
	app.Press("id:nav-bots")
	app.WaitFor("id:bots-new-chat", 3*time.Second)
	app.Press("id:bots-new-chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.WaitFor("id:agent-composer", 3*time.Second)
	app.WaitForGone("id:btn-archive-agent", 3*time.Second)
	app.Press("id:agent-tab-" + impl.ID)
	app.WaitFor("id:btn-archive-agent", 3*time.Second)

	// 4. The row's menu references the agent and opens the split; the row dragged onto the chat's edge opens the split as well.
	app.Press("id:tab-chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.RightClick("id:ws-row-" + wsID)
	app.WaitFor("id:ws-menu-reference-"+wsID, 3*time.Second)
	app.WaitFor("id:ws-menu-split-"+wsID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-split-"+wsID, 3*time.Second)
	app.DragTo("id:ws-row-"+wsID, "id:agent-split-drop-zone")
	app.WaitFor("id:split-pane-host >> id:pane-agent-split", 3*time.Second)
}
