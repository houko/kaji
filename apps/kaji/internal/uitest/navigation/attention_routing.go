//go:build !js

package navigation

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// OpenAttention covers the "go handle it" entries: with the user on the Diff pane of one session while its sibling waits on a permission, the sidebar row, workspace.navigate.next_attention and the Bots Open button each land on the sibling's chat with its permission card; a workspace with nothing pending opens as it was left; Bots' New starts a new-session draft; and the row's menu and drag still reference the session and open the split.
func OpenAttention(t *testing.T) {
	app, cl, impl := fixture.StartApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	wsID := impl.WorkspaceID

	review, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: wsID, Cwd: impl.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: "Review the analysis"}})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:session-tab-"+review.ID, 5*time.Second)

	// onImplDiff puts the user where the sibling's request finds them: the first session selected, on the Diff pane.
	onImplDiff := func() {
		t.Helper()
		fixture.ShowDocument(app, "chat")
		app.WaitFor("id:pane-chat", 3*time.Second)
		app.Press("id:session-tab-" + impl.ID)
		app.WaitFor("id:session-conversation >> text:/Analysis for/ >> nth=0", 3*time.Second)
		fixture.ShowDocument(app, "diff")
		app.WaitFor("id:pane-diff", 3*time.Second)
	}
	// landsOnCard asserts the sibling's chat is on screen with its permission card.
	landsOnCard := func(via string) {
		t.Helper()
		app.WaitFor("id:pane-chat", 3*time.Second)
		app.WaitFor("id:attention-slot >> id:permission-card", 3*time.Second)
		app.WaitFor("id:session-conversation >> text:Run shell verification with permission >> nth=0", 3*time.Second)
		if app.Exists("id:pane-diff") {
			t.Fatalf("%s left the Diff pane on screen", via)
		}
		if app.Exists("id:session-conversation >> text:/Analysis for/") {
			t.Fatalf("%s opened the first session, not the one waiting on the user", via)
		}
	}

	// 1. Two sessions; the user sits on the Diff pane while the sibling asks for a permission.
	onImplDiff()
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: review.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, review.ID).PendingPermissions) == 1 })
	app.Settle()
	app.Screenshot("open-attention/before-diff-pane")

	// 2. The sidebar row lands on the sibling's permission card. The row moves to Needs you once the app hears of the request, after the daemon has it.
	app.WaitFor("id:sidebar-group-inbox:needs >> id:ws-row-"+wsID, 8*time.Second)
	app.Press("id:ws-row-" + wsID)
	landsOnCard("the sidebar row")
	app.Settle()
	app.Screenshot("open-attention/after-lands-on-card")

	// workspace.navigate.next_attention does too.
	onImplDiff()
	app.Key("mod+shift+u")
	landsOnCard("mod+shift+u")

	// So does the row's Open on Home.
	onImplDiff()
	app.Press("id:nav-home")
	app.WaitFor("id:home-open-"+wsID, 3*time.Second)
	app.Press("id:home-open-" + wsID)
	app.WaitFor("id:workspace-surface", 3*time.Second)
	landsOnCard("Home Open")

	// 3. With nothing pending, the row opens the workspace as it was left.
	app.Press("id:attention-slot >> id:perm-allow-once")
	app.WaitForGone("id:attention-slot >> id:permission-card", 8*time.Second)
	fixture.ReadWorkspaceFinish(t, app, cl, wsID)
	onImplDiff()
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:pane-diff", 3*time.Second)
	if app.Exists("id:pane-chat") {
		t.Fatal("a workspace with nothing pending opened on its chat, not the Diff pane it was left on")
	}

	// session.new starts the new-session draft: the chat, with no session selected.
	app.Key("mod+o")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.WaitFor("id:session-composer", 3*time.Second)
	app.WaitForGone("id:chat-more", 3*time.Second)
	app.Press("id:session-tab-" + impl.ID)
	app.WaitFor("id:chat-more", 3*time.Second)

	// 4. The row's menu references the session and opens the split; the row dragged onto the chat's edge opens the split as well.
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.RightClick("id:ws-row-" + wsID)
	app.WaitFor("id:ws-menu-reference-"+wsID, 3*time.Second)
	app.WaitFor("id:ws-menu-split-"+wsID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-split-"+wsID, 3*time.Second)
	app.DragTo("id:ws-row-"+wsID, "id:session-split-drop-zone")
	app.WaitFor("id:split-pane-host >> id:pane-session-split", 3*time.Second)
}
