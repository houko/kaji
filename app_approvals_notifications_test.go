//go:build !js

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/daemon/server"
	"github.com/yldm/kaji/pkg/protocol"
)

// startApprovalsTestApp starts the demo workspace in English, so selectors and screenshots stay stable, and returns a client of its daemon and the demo agent.
func startApprovalsTestApp(t *testing.T) (*nsgotest.App, *client.Client, protocol.AgentSnapshot) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		core.NewPersisted(cx, "kaji.language", "", core.PersistOptions{}).Set("en")
		return RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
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

func hasNotification(app *nsgotest.App, id string) bool {
	for _, n := range app.Notifications {
		if n.ID == id {
			return true
		}
	}
	return false
}

// TestKajiChildApprovalsInParent checks that a child agent's permission request shows in its parent's chat, labelled with the child, that the child's row says it awaits approval, that the notification offers Allow once / Deny in the app, and that answering from the parent unblocks the child and retires its notification.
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

	approval := "id:child-approval-" + child.ID
	app.WaitFor(approval, 8*time.Second)
	app.WaitFor(approval+" >> text:Approval from Write release notes · Bash", 3*time.Second)
	app.WaitFor(approval+" >> text:git status --short", 3*time.Second)

	// The parent's subagent list marks the child as waiting.
	app.Press("id:track-pill-subagents")
	app.WaitFor("id:subagent-row-"+child.ID+" >> text:Awaiting approval", 3*time.Second)

	// The user is present on the parent, so this app shows the child's notification, and its Allow once / Deny as a toast.
	noteID := protocol.AgentNotificationID(child.ID)
	app.WaitUntil(8*time.Second, func() bool { return hasNotification(app, noteID) })
	app.WaitFor("id:notify-action-deny", 3*time.Second)
	app.Settle()
	app.Screenshot("approvals-01-child-approval-in-parent")

	app.Press(approval + " >> id:perm-allow-once")
	app.WaitForGone(approval, 8*time.Second)
	app.WaitUntil(10*time.Second, func() bool {
		a := agentAttention(t, cl, child.ID)
		return len(a.PendingPermissions) == 0
	})
	// Answering anywhere retires the OS notification and the toast.
	app.WaitUntil(8*time.Second, func() bool { return !hasNotification(app, noteID) })
	app.WaitForGone("id:notify-action-deny", 3*time.Second)
}

// TestKajiNotificationToastAllowsOnce checks the in-app action toast: Allow once re-reads the request and answers it with its ID.
func TestKajiNotificationToastAllowsOnce(t *testing.T) {
	app, cl, parent := startApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	child, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: parent.WorkspaceID, Cwd: parent.Cwd, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parent.ID, Title: "Deploy preview"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: child.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:notify-action-deny", 8*time.Second)
	app.Press("id:notify-action-allow")
	app.WaitUntil(10*time.Second, func() bool { return len(agentAttention(t, cl, child.ID).PendingPermissions) == 0 })
	if _, err := cl.WaitForFinish(ctx, child.ID, 10000); err != nil {
		t.Fatal(err)
	}
	app.WaitForGone("id:notify-action-deny", 5*time.Second)
}

// TestKajiQuestionDigitKeysAndAttachments checks that digits pick a pending question's options while the composer does not hold the keyboard, and that a file pasted into the answer reaches the agent as a saved path.
func TestKajiQuestionDigitKeysAndAttachments(t *testing.T) {
	app, cl, agent := startApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: agent.ID, Text: "Ask me a question about storage"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:question-form-card", 8*time.Second)
	app.WaitFor("id:question-form-card >> text:1", 3*time.Second)
	app.WaitFor("id:question-form-card >> text:2", 3*time.Second)

	// A file pasted into the custom answer joins this question's draft.
	app.Paste("id:question-other-input", core.PasteEvent{Files: []core.PastedFile{{Name: "schema-notes.txt", MIME: "text/plain", Data: []byte("tables: users, sessions\n")}}})
	app.WaitFor("id:question-attachments-0 >> text:schema-notes.txt", 5*time.Second)

	// Pressing an option takes the keyboard from the composer; then 2 picks the second option.
	app.Press("id:question-opt-sqlite-wal")
	app.Key("2")
	app.Settle()
	app.Screenshot("approvals-02-question-digits-attachment")

	app.Press("id:question-submit-btn")
	app.WaitForGone("id:question-form-card", 8*time.Second)
	if _, err := cl.WaitForFinish(ctx, agent.ID, 10000); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(agent.Cwd, ".kaji", "uploads", "schema-notes.txt")
	if b, err := os.ReadFile(saved); err != nil || !strings.Contains(string(b), "users") {
		t.Fatalf("pasted attachment not uploaded: %v", err)
	}
	app.WaitUntil(8*time.Second, func() bool {
		return len(app.Query("text:PostgreSQL")) > 0 && len(app.Query("text:schema-notes.txt")) > 0
	})
}

// TestKajiNotificationSoundSettings checks the sound picker, the volume slider it reveals and the test notification.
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
	app.WaitFor("id:settings-notify-volume", 3*time.Second)
	app.WaitFor("id:settings-notify-sound-preview", 3*time.Second)

	app.Press("id:settings-notify-test")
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
	app.Screenshot("approvals-03-notification-sound-settings")
}
