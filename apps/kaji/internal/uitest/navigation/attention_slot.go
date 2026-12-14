//go:build !js

package navigation

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm/kaji/packages/protocol"
)

// AttentionSlot covers the one attention slot above the composer: a parent's permission and its child's question show as one card at a time with a 1/N stepper naming the agent that asks; the tray counts the parent's queue and opens its drawer; with the composer focused a letter is text and mod+shift+a focuses the slot; the sidebar row focuses the slot so a, digits and Enter decide the cards and then open the next workspace that needs the user; and there Tab hands the keyboard to the composer, where text sent while a permission waits denies it with that reason.
func AttentionSlot(t *testing.T) {
	app, cl, parent := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	wsID := parent.WorkspaceID

	// Another workspace waits on a permission, so the emptied slot has a next workspace to offer. A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "slot-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	other, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:           dir,
		Title:         "Release checklist",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo", Title: "Publish the release"},
		InitialPrompt: "Run shell verification with permission",
	})
	if err != nil || other.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	app.WaitUntil(10*time.Second, func() bool { return len(fixture.AgentAttention(t, cl, other.Agent.ID).PendingPermissions) == 1 })

	// 1. The parent's permission and its child's question share one slot, the permission first.
	child, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: wsID, Cwd: parent.Cwd, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parent.ID, Title: "Pick the storage"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: child.ID, Text: "Ask me a question about storage"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool { return len(fixture.AgentAttention(t, cl, child.ID).PendingQuestions) == 1 })
	app.Press("id:agent-tab-" + parent.ID)
	app.Type("id:agent-composer", "Run shell verification with permission")
	app.Key("enter")
	app.WaitFor("id:attention-slot >> id:permission-card", 8*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:attention-counter").Text == "1/2" })
	if n := len(app.Query("id:attention-slot")); n != 1 {
		t.Fatalf("%d attention slots, want one", n)
	}
	if got := app.Find("id:attention-source").Text; got != parent.Title {
		t.Fatalf("the permission names %q, want the parent %q", got, parent.Title)
	}

	// 2. A follow-up queued behind the waiting turn shows as a tray chip that opens the queue drawer.
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: parent.ID, Text: "Then summarize the diff"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:tray-queue >> text:1 queued message", 5*time.Second)
	app.Press("id:tray-queue")
	app.WaitFor("id:agent-queue-drawer", 3*time.Second)
	app.WaitFor("id:agent-queue-drawer >> text:Then summarize the diff", 3*time.Second)
	app.Settle()
	app.Screenshot("attention-slot/after-tray")
	app.Press("id:tray-queue")
	app.WaitForGone("id:agent-queue-drawer", 3*time.Second)

	// 3. A plan from a side agent makes three cards; the stepper walks them and comes back.
	planner, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: wsID, Cwd: parent.Cwd, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parent.ID, Title: "Plan the migration"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: planner.ID, Text: "Draft a plan for the migration"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool { return app.Find("id:attention-counter").Text == "1/3" })
	app.Press("id:attention-step-next")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:attention-counter").Text == "2/3" })
	app.WaitFor("id:attention-header >> text:Pick the storage", 3*time.Second)
	app.Press("id:attention-step-prev")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:attention-counter").Text == "1/3" })
	app.Settle()
	app.Screenshot("attention-slot/after-slot-1of3")

	// 4. With the composer focused, a is text and leaves the permission waiting.
	app.Focus("id:agent-composer-input")
	app.Key("a")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:agent-composer-input").Text == "a" })
	if n := len(fixture.AgentAttention(t, cl, parent.ID).PendingPermissions); n != 1 {
		t.Fatalf("a typed into the composer answered the permission (%d pending)", n)
	}
	app.Key("backspace")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:agent-composer-input").Text == "" })

	// 4b. attention.focus's mod+shift+a is no text editing: from the composer it moves the keyboard to the slot, which shows its keys, and types nothing.
	app.Focus("id:agent-composer-input")
	app.Key("mod+shift+a")
	app.WaitFor("id:attention-key-attention.approve", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return !app.Find("id:agent-composer-input").Focused })
	if got := app.Find("id:agent-composer-input").Text; got != "" {
		t.Fatalf("mod+shift+a typed %q into the composer", got)
	}
	if n := len(fixture.AgentAttention(t, cl, parent.ID).PendingPermissions); n != 1 {
		t.Fatalf("focusing the slot answered the permission (%d pending)", n)
	}

	// 5. The workspace's sidebar row focuses the slot, so a approves the permission at once and the question shows next.
	app.Press("id:ws-row-" + wsID)
	app.Key("a")
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.AgentAttention(t, cl, parent.ID).PendingPermissions) == 0 })
	app.WaitFor("id:attention-slot >> id:question-form-card", 5*time.Second)
	app.WaitFor("id:attention-header >> text:Pick the storage", 3*time.Second)

	// 6. 2 answers the single-choice question, a approves the plan, and the emptied slot offers the other workspace.
	app.Key("2")
	app.WaitFor("id:attention-slot >> id:plan-approval-card", 8*time.Second)
	app.Key("a")
	app.WaitFor("id:attention-next >> text:Next: Release checklist", 8*time.Second)
	app.Settle()
	app.Screenshot("attention-slot/after-next")

	// 7. Enter, within the few seconds the offer lasts, opens it on its permission; Tab hands the keyboard to the composer, where text sent denies the permission with that reason.
	app.Key("enter")
	app.WaitFor("id:attention-header >> text:Publish the release", 5*time.Second)
	app.WaitFor("id:attention-slot >> id:permission-card", 3*time.Second)
	app.WaitFor("id:attention-key-attention.approve", 3*time.Second)
	app.Key("tab")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:agent-composer-input").Focused })
	app.Type("id:agent-composer", "Not before the changelog is merged")
	app.Key("enter")
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.AgentAttention(t, cl, other.Agent.ID).PendingPermissions) == 0 })
	if got := fixture.AgentAttention(t, cl, other.Agent.ID).LastUserText; got == "Not before the changelog is merged" {
		t.Fatal("the reason went to the agent as a prompt")
	}
	app.WaitForGone("id:attention-slot >> id:permission-card", 5*time.Second)

	if _, err := cl.WaitForFinish(ctx, child.ID, 10000); err != nil {
		t.Fatal(err)
	}
	if reply := lastAssistantText(t, cl, child.ID); !strings.Contains(reply, "PostgreSQL") {
		t.Fatalf("the child's answer missed the digit choice: %q", reply)
	}
}
