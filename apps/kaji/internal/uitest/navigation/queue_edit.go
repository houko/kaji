//go:build !js

package navigation

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// QueueEditJoinsDraft edits queued messages while a draft waits in their composer, in the main view and in the split: the message goes ahead of the draft, and that composer takes the keyboard with the caret at the end.
func QueueEditJoinsDraft(t *testing.T) {
	app, cl, parent := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// busy starts a session whose turn waits for a permission, with messages queued behind it.
	busy := func(title string, messages ...string) protocol.SessionSnapshot {
		t.Helper()
		ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: parent.WorkspaceID, Cwd: parent.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: title}})
		if err != nil {
			t.Fatal(err)
		}
		app.WaitFor("id:session-tab-"+ag.ID, 8*time.Second)
		app.Press("id:session-tab-" + ag.ID)
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Run shell verification with permission"}); err != nil {
			t.Fatal(err)
		}
		app.WaitUntil(10*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, ag.ID).PendingPermissions) == 1 })
		for _, msg := range messages {
			if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: msg}); err != nil {
				t.Fatal(err)
			}
		}
		snap := fixture.SessionAttention(t, cl, ag.ID)
		if len(snap.QueuedMessages) != len(messages) {
			t.Fatalf("%d messages are queued, want %d", len(snap.QueuedMessages), len(messages))
		}
		return snap
	}
	review := busy("Review the changes", "Check the links in the guide")
	task := busy("Release checklist", "Summarize the release notes", "Run the unit tests")

	// 1. The first queued message joins the draft in the main composer; the other one stays queued.
	app.WaitFor("id:tray-queue >> text:2 queued messages", 8*time.Second)
	app.Press("id:tray-queue")
	app.WaitFor("id:queue-row-"+task.QueuedMessages[0].ID, 5*time.Second)
	app.Type("id:session-composer", "Then open the pull request")
	app.Settle()
	app.Screenshot("queue-edit/before")
	app.Press("id:queue-row-" + task.QueuedMessages[0].ID + " >> id:queue-edit")
	want := "Summarize the release notes\n\nThen open the pull request"
	app.WaitUntil(5*time.Second, func() bool {
		in := app.Find("id:session-composer-input")
		return in.Text == want && in.Focused
	})
	app.WaitForGone("id:queue-row-"+task.QueuedMessages[0].ID, 5*time.Second)
	app.WaitFor("id:queue-row-"+task.QueuedMessages[1].ID, 3*time.Second)
	if app.Exists("id:queue-recovered") {
		t.Fatal("the edited message was put aside")
	}
	app.Settle()
	app.Screenshot("queue-edit/after")
	app.Key("s")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Text == want+"s" })

	// 2. The split does the same in its own composer and leaves the main one alone.
	app.Key("mod+shift+\\")
	app.WaitFor("id:split-pane-host >> id:pane-session-split", 5*time.Second)
	app.WaitFor("id:queue-row-"+review.QueuedMessages[0].ID, 5*time.Second)
	app.Type("id:session-split-composer", "Then list the open questions")
	app.Focus("id:session-composer-input")
	app.Press("id:queue-row-" + review.QueuedMessages[0].ID + " >> id:queue-edit")
	app.WaitUntil(5*time.Second, func() bool {
		in := app.Find("id:session-split-composer-input")
		return in.Text == "Check the links in the guide\n\nThen list the open questions" && in.Focused
	})
	if got := app.Find("id:session-composer-input").Text; got != want+"s" {
		t.Fatalf("the main composer holds %q", got)
	}
	app.Settle()
	app.Screenshot("queue-edit/split")
}
