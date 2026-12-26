//go:build !js

package navigation

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AttentionSlot covers the one attention slot above the composer: a parent's permission and its child's question show as one card at a time with a 1/N stepper naming the session that asks; the tray counts the parent's queue and opens its drawer; with the composer focused a letter is text and mod+shift+a focuses the slot; the sidebar row focuses the slot so a, digits and Enter decide the cards and then open the next workspace that needs the user; and there Tab hands the keyboard to the composer, where text sent while a permission waits, with Return or mod+enter, denies it with that reason.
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
		Cwd:            dir,
		Title:          "Release checklist",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Publish the release"},
		InitialPrompt:  "Run shell verification with permission",
	})
	if err != nil || other.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	app.WaitUntil(10*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, other.Session.ID).PendingPermissions) == 1 })

	// 1. The parent's permission and its child's question share one slot, the permission first.
	child, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: wsID, Cwd: parent.Cwd, Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parent.ID, Title: "Pick the storage"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "Ask me a question about storage"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, child.ID).PendingQuestions) == 1 })
	app.Press("id:session-tab-" + parent.ID)
	app.Type("id:session-composer", "Run shell verification with permission")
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
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: parent.ID, Text: "Then summarize the diff"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:tray-queue >> text:1 queued message", 5*time.Second)
	app.Press("id:tray-queue")
	app.WaitFor("id:session-queue-drawer", 3*time.Second)
	app.WaitFor("id:session-queue-drawer >> text:Then summarize the diff", 3*time.Second)
	app.Settle()
	app.Screenshot("attention-slot/after-tray")
	app.Press("id:tray-queue")
	app.WaitForGone("id:session-queue-drawer", 3*time.Second)

	// 3. A plan from a side session makes three cards; the stepper walks them and comes back.
	planner, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: wsID, Cwd: parent.Cwd, Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parent.ID, Title: "Plan the migration"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: planner.ID, Text: "Draft a plan for the migration"}); err != nil {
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
	app.Focus("id:session-composer-input")
	app.Key("a")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Text == "a" })
	if n := len(fixture.SessionAttention(t, cl, parent.ID).PendingPermissions); n != 1 {
		t.Fatalf("a typed into the composer answered the permission (%d pending)", n)
	}
	app.Key("backspace")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Text == "" })

	// 4b. attention.focus's mod+shift+a is no text editing: from the composer it moves the keyboard to the slot, which shows its keys, and types nothing.
	app.Focus("id:session-composer-input")
	app.Key("mod+shift+a")
	app.WaitFor("id:attention-key-attention.approve", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return !app.Find("id:session-composer-input").Focused })
	if got := app.Find("id:session-composer-input").Text; got != "" {
		t.Fatalf("mod+shift+a typed %q into the composer", got)
	}
	if n := len(fixture.SessionAttention(t, cl, parent.ID).PendingPermissions); n != 1 {
		t.Fatalf("focusing the slot answered the permission (%d pending)", n)
	}

	// 5. The workspace's sidebar row focuses the slot, so a approves the permission at once and the question shows next.
	app.Press("id:ws-row-" + wsID)
	app.Key("a")
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, parent.ID).PendingPermissions) == 0 })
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
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Focused })
	app.Type("id:session-composer", "Not before the changelog is merged")
	app.Key("enter")
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, other.Session.ID).PendingPermissions) == 0 })
	if got := fixture.SessionAttention(t, cl, other.Session.ID).LastUserText; got == "Not before the changelog is merged" {
		t.Fatal("the reason went to the session as a prompt")
	}
	app.WaitForGone("id:attention-slot >> id:permission-card", 5*time.Second)

	// 8. mod+enter denies the next permission with a reason too, instead of steering the waiting turn with the text.
	if _, err := cl.WaitForFinish(ctx, other.Session.ID, 10000); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: other.Session.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:attention-slot >> id:permission-card", 8*time.Second)
	app.Type("id:session-composer", "Not on a Friday")
	app.Focus("id:session-composer-input")
	app.Key("mod+enter")
	app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, other.Session.ID).PendingPermissions) == 0 })
	if got := fixture.SessionAttention(t, cl, other.Session.ID).LastUserText; got == "Not on a Friday" {
		t.Fatal("mod+enter sent the reason to the session as a prompt")
	}
	app.WaitForGone("id:attention-slot >> id:permission-card", 5*time.Second)

	if _, err := cl.WaitForFinish(ctx, child.ID, 10000); err != nil {
		t.Fatal(err)
	}
	if reply := lastAssistantText(t, cl, child.ID); !strings.Contains(reply, "PostgreSQL") {
		t.Fatalf("the child's answer missed the digit choice: %q", reply)
	}
}

func QueueControls(t *testing.T) {
	app, cl, parent := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	task, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: parent.WorkspaceID, Cwd: parent.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: "Release checklist"}})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:session-tab-"+task.ID, 8*time.Second)
	app.Press("id:session-tab-" + task.ID)
	app.Type("id:session-composer", "Run shell verification with permission")
	app.Key("enter")
	app.WaitFor("id:permission-card", 10*time.Second)
	messages := []string{"Review the changes in the workspace", "Summarize the release notes", "Run the unit tests before reviewing the changes and report any failures with the file name and line number."}
	for _, msg := range messages {
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: task.ID, Text: msg}); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitFor("id:tray-queue >> text:3 queued messages", 8*time.Second)
	app.Press("id:tray-queue")
	app.WaitFor("id:session-queue-drawer", 5*time.Second)
	app.Settle()
	snap := fixture.SessionAttention(t, cl, task.ID)
	if len(snap.QueuedMessages) != 3 || len(snap.PendingPermissions) != 1 {
		t.Fatal("expected a waiting turn with three follow-ups")
	}
	a, b, c := snap.QueuedMessages[0].ID, snap.QueuedMessages[1].ID, snap.QueuedMessages[2].ID
	waitOrder := func(want ...string) {
		t.Helper()
		app.WaitUntil(6*time.Second, func() bool {
			current := fixture.SessionAttention(t, cl, task.ID)
			if current.ActiveTurnID != snap.ActiveTurnID || len(current.PendingPermissions) != 1 {
				t.Fatal("queue edit interrupted the running turn")
			}
			if len(current.QueuedMessages) != len(want) {
				return false
			}
			for i, id := range want {
				if current.QueuedMessages[i].ID != id || !app.Exists("id:queue-row-"+id) {
					return false
				}
				if i > 0 && app.Find("id:queue-row-"+want[i-1]).Frame.Origin.Y >= app.Find("id:queue-row-"+id).Frame.Origin.Y {
					return false
				}
			}
			return app.Enabled("id:queue-row-" + want[0] + " >> id:queue-edit")
		})
	}
	waitOrder(a, b, c)
	short := app.Find("id:queue-text-" + c).Frame.Size.Height
	app.Press("id:queue-preview-" + c)
	app.WaitUntil(4*time.Second, func() bool { return app.Find("id:queue-text-"+c).Frame.Size.Height > short })
	app.Settle()
	app.Screenshot("queue-controls/after")
	app.Press("id:queue-order-" + c)
	app.WaitFor("id:queue-first", 4*time.Second)
	if app.Enabled("id:queue-last") || app.Enabled("id:queue-down") {
		t.Fatal("last row can move farther down")
	}
	app.Settle()
	app.Screenshot("queue-controls/menu")
	app.Press("id:queue-first")
	waitOrder(c, a, b)
	app.DragTo("id:queue-grip-"+b, "id:queue-row-"+c)
	waitOrder(b, c, a)
	app.Press("id:queue-row-" + c + " >> id:queue-withdraw")
	waitOrder(b, a)
	app.WaitFor("id:queue-removed-"+c+" >> text:Restore to drafts", 4*time.Second)
	app.Press("id:queue-removed-" + c + "-action")
	app.WaitUntil(4*time.Second, func() bool { return app.Find("id:session-composer-input").Text == messages[2] })
	waitOrder(b, a)

	// A second recovery must keep the current draft until the user clears it.
	app.Press("id:queue-row-" + b + " >> id:queue-withdraw")
	waitOrder(a)
	app.WaitForGone("id:queue-grip-"+a, 4*time.Second)
	app.WaitFor("id:queue-removed-"+b+" >> text:Restore to drafts", 4*time.Second)
	app.Press("id:queue-removed-" + b + "-action")
	app.WaitFor("id:queue-recovered", 4*time.Second)
	if app.Enabled("id:queue-recovered") || app.Find("id:session-composer-input").Text != messages[2] {
		t.Fatal("restoring a second message should protect the existing draft")
	}
	app.Clear("id:session-composer")
	app.WaitUntil(4*time.Second, func() bool { return app.Enabled("id:queue-recovered") })
	app.Press("id:queue-recovered")
	app.WaitUntil(4*time.Second, func() bool { return app.Find("id:session-composer-input").Text == messages[1] })
	waitOrder(a)
}
