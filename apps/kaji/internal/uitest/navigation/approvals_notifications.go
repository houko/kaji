//go:build !js

package navigation

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func hasNotification(app *nsgotest.App, id string) bool {
	for _, n := range app.Notifications {
		if n.ID == id {
			return true
		}
	}
	return false
}

// ChildApprovalsInParent checks that a child session's permission request shows in the attention slot of its parent's chat, labelled with the child, that the child's row says it awaits approval, and that answering from the parent unblocks the child.
func ChildApprovalsInParent(t *testing.T) {
	app, cl, parent := fixture.StartApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	child, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: parent.WorkspaceID, Cwd: parent.Cwd, Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parent.ID, Title: "Write release notes"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}

	approval := "id:attention-slot"
	app.WaitFor(approval+" >> id:permission-card", 8*time.Second)
	app.WaitFor("id:attention-header >> text:Write release notes", 3*time.Second)
	app.WaitFor(approval+" >> text:git status --short", 3*time.Second)

	// The parent's subagent list marks the child as waiting.
	app.Press("id:track-pill-subagents")
	app.WaitFor("id:subagent-row-"+child.ID+" >> text:Awaiting approval", 3*time.Second)
	app.Settle()
	app.Screenshot("approvals-01-child-approval-in-parent")

	app.Press(approval + " >> id:perm-allow-once")
	app.WaitForGone(approval+" >> id:permission-card", 8*time.Second)
	if _, err := cl.WaitForFinish(ctx, child.ID, 10000); err != nil {
		t.Fatal(err)
	}
	if a := fixture.SessionAttention(t, cl, child.ID); len(a.PendingPermissions) != 0 || a.Status == protocol.SessionStatusError {
		t.Fatalf("child not unblocked: %+v", a)
	}
}

// NotificationActionsAndRetirement checks that another session's permission notification carries Allow once and Deny where the platform shows a notification's buttons, that choosing Allow once re-reads the request and answers it without an in-app toast, and that answering retires the OS notification.
func NotificationActionsAndRetirement(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("a platform target shows no notification the test can act on")
	}
	app, cl, first := fixture.StartApprovalsTestApp(t, nsgotest.Environment(core.Environment{Locale: "en", NotificationActions: true}))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	other, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: first.WorkspaceID, Cwd: first.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: "Deploy preview"}})
	if err != nil {
		t.Fatal(err)
	}
	// The user stays on the first session, so this app is told to notify about the other one.
	app.Press("id:session-tab-" + first.ID)
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: other.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	noteID := protocol.SessionNotificationID(other.ID)
	app.WaitUntil(8*time.Second, func() bool { return hasNotification(app, noteID) })
	for _, n := range app.Notifications {
		if n.ID != noteID {
			continue
		}
		want := []core.NotificationAction{{ID: string(protocol.PermissionAllowOnce), Title: "Allow once"}, {ID: string(protocol.PermissionDeny), Title: "Deny", Destructive: true}}
		if !slices.Equal(n.Actions, want) {
			t.Fatalf("notification actions %+v, want %+v", n.Actions, want)
		}
	}
	if app.Exists("id:notify-action-allow") {
		t.Fatal("the in-app toast showed beside a notification that carries the buttons")
	}

	app.ChooseNotificationAction(noteID, string(protocol.PermissionAllowOnce), "")
	app.WaitUntil(10*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, other.ID).PendingPermissions) == 0 })
	app.WaitUntil(8*time.Second, func() bool { return !hasNotification(app, noteID) })
}

// NotificationReplies checks that another session's question is answered with an option on its notification or in the user's own words, and that the notification of its finish takes the next message.
func NotificationReplies(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("a platform target shows no notification the test can act on")
	}
	app, cl, first := fixture.StartApprovalsTestApp(t, nsgotest.Environment(core.Environment{Locale: "en", NotificationActions: true, NotificationReply: true}))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Finished sessions notify only once the user opts in.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-notifications")
	app.Press("id:settings-notify-session-finished")
	app.Press("id:nav-settings")

	other, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: first.WorkspaceID, Cwd: first.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: "Deploy preview"}})
	if err != nil {
		t.Fatal(err)
	}
	noteID := protocol.SessionNotificationID(other.ID)
	// action waits for the session's notification to offer title and returns the action's ID.
	action := func(title string, reply bool) string {
		t.Helper()
		id := ""
		app.WaitUntil(10*time.Second, func() bool {
			for _, n := range app.Notifications {
				for _, a := range n.Actions {
					if n.ID == noteID && a.Title == title && a.Reply == reply {
						id = a.ID
						return true
					}
				}
			}
			return false
		})
		return id
	}
	ask := func() {
		t.Helper()
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: other.ID, Text: "Ask me a question about storage"}); err != nil {
			t.Fatal(err)
		}
		app.WaitUntil(8*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, other.ID).PendingQuestions) == 1 })
	}
	answered := func(want string) {
		t.Helper()
		app.WaitUntil(10*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, other.ID).PendingQuestions) == 0 })
		if _, err := cl.WaitForFinish(ctx, other.ID, 10000); err != nil {
			t.Fatal(err)
		}
		if reply := lastAssistantText(t, cl, other.ID); !strings.Contains(reply, want) {
			t.Fatalf("the answer from the notification did not arrive: %q", reply)
		}
	}

	ask()
	app.ChooseNotificationAction(noteID, action("PostgreSQL", false), "")
	answered("PostgreSQL")

	ask()
	// The finish of the turn before may still show; the question's notification is the one with options.
	action("PostgreSQL", false)
	app.ChooseNotificationAction(noteID, action("Reply", true), "DuckDB, in one file")
	answered("DuckDB, in one file")

	app.WaitUntil(10*time.Second, func() bool {
		return slices.ContainsFunc(app.Notifications, func(n core.Notification) bool { return n.ID == noteID && len(n.Actions) == 1 })
	})
	app.ChooseNotificationAction(noteID, action("Reply", true), "  Now write the release notes  ")
	app.WaitUntil(10*time.Second, func() bool {
		res, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: other.ID, Limit: 500})
		return err == nil && slices.ContainsFunc(res.Rows, func(r protocol.TimelineRow) bool {
			return r.Item.Type == protocol.TimelineUserMessage && r.Item.Text == "Now write the release notes"
		})
	})
}

// NotificationActionsToastFallback checks that where a notification shows no buttons, another session's permission notification offers Allow once / Deny on an in-app toast, that Allow once re-reads the request and answers it, and that answering retires the OS notification and the toast.
func NotificationActionsToastFallback(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("a platform target shows a notification's buttons, so the app shows no toast")
	}
	app, cl, first := fixture.StartApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	other, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: first.WorkspaceID, Cwd: first.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: "Deploy preview"}})
	if err != nil {
		t.Fatal(err)
	}
	// The user stays on the first session, so this app is told to notify about the other one.
	app.Press("id:session-tab-" + first.ID)
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: other.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	noteID := protocol.SessionNotificationID(other.ID)
	app.WaitUntil(8*time.Second, func() bool { return hasNotification(app, noteID) })
	app.WaitFor("id:notify-action-allow", 8*time.Second)
	app.WaitFor("text:Bash - git status --short", 3*time.Second)
	app.Settle()
	app.Screenshot("approvals-02-notification-actions")

	app.Press("id:notify-action-allow")
	app.WaitUntil(10*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, other.ID).PendingPermissions) == 0 })
	// The permission is answered, so the notification goes; the session's later finish may notify again only once the user opts into finishes.
	app.WaitForGone("id:notify-action-allow", 5*time.Second)
	app.WaitUntil(8*time.Second, func() bool { return !hasNotification(app, noteID) })
}

// lastAssistantText returns the session's latest assistant message.
func lastAssistantText(t *testing.T, cl *client.Client, sessionID string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for i := len(res.Rows) - 1; i >= 0; i-- {
		if res.Rows[i].Item.Type == protocol.TimelineAssistantMessage {
			return res.Rows[i].Item.Text
		}
	}
	return ""
}

// QuestionDigitKeysAndAttachments checks that digits pick a pending question's options while the attention slot holds the keyboard, and that a file pasted into the answer reaches the session as a saved path.
func QuestionDigitKeysAndAttachments(t *testing.T) {
	app, cl, session := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: session.ID, Text: "Ask me a question about storage"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:question-form-card", 8*time.Second)

	// A file pasted into the custom answer joins this question's draft; there a digit is text.
	app.Paste("id:question-other-input", core.PasteEvent{Files: []core.PastedFile{{Name: "schema-notes.txt", MIME: "text/plain", Data: []byte("tables: users, sessions\n")}}})
	app.WaitFor("id:question-attachments-0 >> text:schema-notes.txt", 5*time.Second)
	app.Settle()
	app.Screenshot("approvals-03-question-attachment")

	// From the session's tab, mod+shift+a gives the attention slot the keyboard; there 2 picks the second option, and on the last single-choice question that answers it.
	app.Focus("id:session-tab-" + session.ID)
	app.Key("mod+shift+a")
	app.Settle()
	app.Screenshot("approvals-03-question-digits")
	app.Key("2")
	app.WaitForGone("id:question-form-card", 8*time.Second)
	if _, err := cl.WaitForFinish(ctx, session.ID, 10000); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(session.Cwd, ".kaji", "uploads", "schema-notes.txt")
	if b, err := os.ReadFile(saved); err != nil || !strings.Contains(string(b), "users") {
		t.Fatalf("pasted attachment not uploaded: %v", err)
	}
	reply := lastAssistantText(t, cl, session.ID)
	if !strings.Contains(reply, "PostgreSQL") || strings.Contains(reply, "**Notes**") || !strings.Contains(reply, filepath.Join(".kaji", "uploads", "schema-notes.txt")) {
		t.Fatalf("the answer missed the digit choice or the attachment: %q", reply)
	}
}

// NotificationSoundSettings checks the sound picker, the volume slider it reveals where the app plays a built-in sound itself and the test notification.
func NotificationSoundSettings(t *testing.T) {
	app, _, _ := fixture.StartApprovalsTestApp(t)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-notifications")
	app.WaitFor("id:settings-notify-sound-picker", 3*time.Second)
	if len(app.Query("id:settings-notify-volume")) != 0 {
		t.Fatal("the system sound has no volume of the app's")
	}
	app.Press("id:settings-notify-sound-picker")
	app.Press("id:settings-notify-sound-picker-1")
	app.WaitFor("id:settings-notify-sound-preview", 3*time.Second)
	if fixture.Headless() {
		// The headless platform plays none of the app's sounds with a notification, so the app plays the chime at its own volume.
		app.WaitFor("id:settings-notify-volume", 3*time.Second)
	}

	app.Press("id:settings-notify-test")
	if !fixture.Headless() {
		app.Settle()
		app.Screenshot("approvals-04-notification-sound-settings")
		return
	}
	app.WaitUntil(5*time.Second, func() bool {
		for _, n := range app.Notifications {
			// The app plays its own sound, so the notification itself is silent.
			if n.ID == "kaji:test-notification" && n.Silent {
				return true
			}
		}
		return false
	})
	app.WaitFor("text:Sent", 3*time.Second)
	app.Settle()
	app.Screenshot("approvals-04-notification-sound-settings")
}

// NotificationSoundBundled checks that where the platform plays an app's own notification sounds, a built-in sound goes with the notification as the bundled file and the app shows no volume of its own for it.
func NotificationSoundBundled(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("pins the platform's notification sound support")
	}
	app, _, _ := fixture.StartApprovalsTestApp(t, nsgotest.Environment(core.Environment{Locale: "en", NotificationSound: true}))
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-notifications")
	app.WaitFor("id:settings-notify-sound-picker", 3*time.Second)
	app.Press("id:settings-notify-sound-picker")
	app.Press("id:settings-notify-sound-picker-1")
	app.WaitFor("id:settings-notify-sound-preview", 3*time.Second)
	app.Settle()
	if len(app.Query("id:settings-notify-volume")) != 0 {
		t.Fatal("a sound the notification plays shows the app's volume")
	}
	app.Press("id:settings-notify-test")
	app.WaitUntil(5*time.Second, func() bool {
		for _, n := range app.Notifications {
			if n.ID == "kaji:test-notification" {
				if n.Silent || n.Sound.File != "sounds/chime.wav" {
					t.Fatalf("the test notification is silent %v with sound %+v, want the bundled chime", n.Silent, n.Sound)
				}
				return true
			}
		}
		return false
	})
}
