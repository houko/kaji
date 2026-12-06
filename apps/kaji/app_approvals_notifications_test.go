//go:build !js

package main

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
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
)

// startApprovalsTestApp starts the demo workspace in English, so selectors and screenshots stay stable, and returns a client of its daemon and the demo agent.
func startApprovalsTestApp(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *client.Client, protocol.AgentSnapshot) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, append([]nsgotest.Option{nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil)}, opts...)...)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cl := dialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	agents, err := cl.ListAgents(ctx, "", false)
	if err != nil || len(agents) != 1 {
		t.Fatalf("demo agent: %v %+v", err, agents)
	}
	return app, cl, agents[0]
}

// focusingViews starts a headless app on macOS, whose views other than text fields take the keyboard focus, as the attention slot does; under -target the platform's focus holds.
func focusingViews() nsgotest.Option {
	return nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})
}

// headless reports whether the test runs headless, where it sees the OS notifications the app shows and toasts leave at once; a platform target over SSH has no notification center to read and animates toasts out on its own clock.
func headless() bool { return nsgotest.Target() == "" }

func hasNotification(app *nsgotest.App, id string) bool {
	for _, n := range app.Notifications {
		if n.ID == id {
			return true
		}
	}
	return false
}

// TestKajiChildApprovalsInParent checks that a child agent's permission request shows in the attention slot of its parent's chat, labelled with the child, that the child's row says it awaits approval, and that answering from the parent unblocks the child.
func TestKajiChildApprovalsInParent(t *testing.T) {
	app, cl, parent := startApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	child, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: parent.WorkspaceID, Cwd: parent.Cwd, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parent.ID, Title: "Write release notes"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: child.ID, Text: "Run shell verification with permission"}); err != nil {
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
	if a := agentAttention(t, cl, child.ID); len(a.PendingPermissions) != 0 || a.Status == protocol.AgentStatusError {
		t.Fatalf("child not unblocked: %+v", a)
	}
}

// TestKajiNotificationActionsAndRetirement checks that another agent's permission notification carries Allow once and Deny where the platform shows a notification's buttons, that choosing Allow once re-reads the request and answers it without an in-app toast, and that answering retires the OS notification.
func TestKajiNotificationActionsAndRetirement(t *testing.T) {
	if !headless() {
		t.Skip("a platform target shows no notification the test can act on")
	}
	app, cl, first := startApprovalsTestApp(t, nsgotest.Environment(core.Environment{Locale: "en", NotificationActions: true}))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	other, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: first.WorkspaceID, Cwd: first.Cwd, Config: protocol.AgentConfig{Provider: "demo", Title: "Deploy preview"}})
	if err != nil {
		t.Fatal(err)
	}
	// The user stays on the first agent, so this app is told to notify about the other one.
	app.Press("id:agent-tab-" + first.ID)
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: other.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	noteID := protocol.AgentNotificationID(other.ID)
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
	app.WaitUntil(10*time.Second, func() bool { return len(agentAttention(t, cl, other.ID).PendingPermissions) == 0 })
	app.WaitUntil(8*time.Second, func() bool { return !hasNotification(app, noteID) })
}

// TestKajiNotificationActionsToastFallback checks that where a notification shows no buttons, another agent's permission notification offers Allow once / Deny on an in-app toast, that Allow once re-reads the request and answers it, and that answering retires the OS notification and the toast.
func TestKajiNotificationActionsToastFallback(t *testing.T) {
	if !headless() {
		t.Skip("a platform target shows a notification's buttons, so the app shows no toast")
	}
	app, cl, first := startApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	other, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: first.WorkspaceID, Cwd: first.Cwd, Config: protocol.AgentConfig{Provider: "demo", Title: "Deploy preview"}})
	if err != nil {
		t.Fatal(err)
	}
	// The user stays on the first agent, so this app is told to notify about the other one.
	app.Press("id:agent-tab-" + first.ID)
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: other.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	noteID := protocol.AgentNotificationID(other.ID)
	app.WaitUntil(8*time.Second, func() bool { return hasNotification(app, noteID) })
	app.WaitFor("id:notify-action-allow", 8*time.Second)
	app.WaitFor("text:Bash - git status --short", 3*time.Second)
	app.Settle()
	app.Screenshot("approvals-02-notification-actions")

	app.Press("id:notify-action-allow")
	app.WaitUntil(10*time.Second, func() bool { return len(agentAttention(t, cl, other.ID).PendingPermissions) == 0 })
	// The permission is answered, so the notification goes; the agent's later finish may notify again only once the user opts into finishes.
	app.WaitForGone("id:notify-action-allow", 5*time.Second)
	app.WaitUntil(8*time.Second, func() bool { return !hasNotification(app, noteID) })
}

// lastAssistantText returns the agent's latest assistant message.
func lastAssistantText(t *testing.T, cl *client.Client, agentID string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{AgentID: agentID, Limit: 500})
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

// TestKajiQuestionDigitKeysAndAttachments checks that digits pick a pending question's options while the attention slot holds the keyboard, and that a file pasted into the answer reaches the agent as a saved path.
func TestKajiQuestionDigitKeysAndAttachments(t *testing.T) {
	app, cl, agent := startApprovalsTestApp(t, focusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: agent.ID, Text: "Ask me a question about storage"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:question-form-card", 8*time.Second)

	// A file pasted into the custom answer joins this question's draft; there a digit is text.
	app.Paste("id:question-other-input", core.PasteEvent{Files: []core.PastedFile{{Name: "schema-notes.txt", MIME: "text/plain", Data: []byte("tables: users, sessions\n")}}})
	app.WaitFor("id:question-attachments-0 >> text:schema-notes.txt", 5*time.Second)
	app.Settle()
	app.Screenshot("approvals-03-question-attachment")

	// From the agent's tab, mod+shift+a gives the attention slot the keyboard; there 2 picks the second option, and on the last single-choice question that answers it.
	app.Focus("id:agent-tab-" + agent.ID)
	app.Key("mod+shift+a")
	app.Settle()
	app.Screenshot("approvals-03-question-digits")
	app.Key("2")
	app.WaitForGone("id:question-form-card", 8*time.Second)
	if _, err := cl.WaitForFinish(ctx, agent.ID, 10000); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(agent.Cwd, ".kaji", "uploads", "schema-notes.txt")
	if b, err := os.ReadFile(saved); err != nil || !strings.Contains(string(b), "users") {
		t.Fatalf("pasted attachment not uploaded: %v", err)
	}
	reply := lastAssistantText(t, cl, agent.ID)
	if !strings.Contains(reply, "PostgreSQL") || strings.Contains(reply, "**Notes**") || !strings.Contains(reply, filepath.Join(".kaji", "uploads", "schema-notes.txt")) {
		t.Fatalf("the answer missed the digit choice or the attachment: %q", reply)
	}
}

// TestKajiNotificationSoundSettings checks the sound picker, the volume slider it reveals where the app plays a built-in sound itself and the test notification.
func TestKajiNotificationSoundSettings(t *testing.T) {
	app, _, _ := startApprovalsTestApp(t)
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
	if headless() {
		// The headless platform plays none of the app's sounds with a notification, so the app plays the chime at its own volume.
		app.WaitFor("id:settings-notify-volume", 3*time.Second)
	}

	app.Press("id:settings-notify-test")
	if !headless() {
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

// TestKajiNotificationSoundBundled checks that where the platform plays an app's own notification sounds, a built-in sound goes with the notification as the bundled file and the app shows no volume of its own for it.
func TestKajiNotificationSoundBundled(t *testing.T) {
	if !headless() {
		t.Skip("pins the platform's notification sound support")
	}
	app, _, _ := startApprovalsTestApp(t, nsgotest.Environment(core.Environment{Locale: "en", NotificationSound: true}))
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
