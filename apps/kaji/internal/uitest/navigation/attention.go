//go:build !js

package navigation

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func AttentionVisualAcceptance(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wss, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(wss) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	wsID := wss[0].ID
	sessions, err := cl.ListSessions(ctx, wsID, false)
	if err != nil || len(sessions) == 0 {
		t.Fatalf("list sessions: %v", err)
	}
	sessionID := sessions[0].ID

	// The demo agent finished while it was on screen, so its finish stays unread until the user marks it read or comes back to it.
	app.WaitUntil(5*time.Second, func() bool { return fixture.SessionAttention(t, cl, sessionID).AttentionRequired })

	// Show a demo file rather than the chat, whose tool output names the host's temp directory.
	app.WaitFor("id:explorer-file-README.md", 3*time.Second)
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:pane-editor", 3*time.Second)
	app.Screenshot("attention-01-sidebar")

	app.RightClick("id:ws-row-" + wsID)
	app.Press("id:ws-menu-more-" + wsID)
	app.WaitFor("id:ws-mark-read-"+wsID, 3*time.Second)
	app.Screenshot("attention-02-context-menu")
	app.Press("id:ws-mark-read-" + wsID)
	app.WaitUntil(5*time.Second, func() bool { return !fixture.SessionAttention(t, cl, sessionID).AttentionRequired })

	app.RightClick("id:ws-row-" + wsID)
	app.Press("id:ws-menu-more-" + wsID)
	app.WaitFor("id:ws-mark-unread-"+wsID, 3*time.Second)
	app.Screenshot("attention-04-context-menu-read")
	app.Press("id:ws-mark-unread-" + wsID)
	app.WaitUntil(5*time.Second, func() bool {
		a := fixture.SessionAttention(t, cl, sessionID)
		return a.AttentionRequired && a.AttentionReason == protocol.AttentionFinished
	})

	// Coming back to the session reads it again.
	fixture.ShowDocument(app, "chat")
	app.WaitUntil(5*time.Second, func() bool { return !fixture.SessionAttention(t, cl, sessionID).AttentionRequired })
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:pane-editor", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-notifications")
	app.WaitFor("id:settings-notify-enabled", 3*time.Second)
	app.Screenshot("attention-03-settings")
}

// AttentionNotificationRouting checks that the daemon picks this app to notify when another session finishes while the user works elsewhere, that the preference gates it, and that pressing the notification opens the session.
func AttentionNotificationRouting(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	// The test grants notifications itself, so under -target the model answers the request and shows the notification instead of the system prompt, which nobody answers on an unattended machine.
	app.NotificationAnswer = core.NotificationsGranted
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	app.WaitFor("id:explorer-file-README.md", 3*time.Second)
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:pane-editor", 3*time.Second)

	// Finished sessions notify only once the user opts in, as in Paseo.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-notifications")
	app.Press("id:settings-notify-session-finished")

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wss, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(wss) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	// Back to the first workspace's editor: the user is present but not looking at the new session. With its finish read, the row restores the editor instead of landing on the session.
	fixture.ReadWorkspaceFinish(t, app, cl, wss[0].ID)
	app.Press("id:ws-row-" + wss[0].ID)
	app.WaitFor("id:pane-editor", 3*time.Second)

	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            t.TempDir(),
		Title:          "Second demo",
		InitialSession: &protocol.SessionConfig{Provider: "demo"},
		InitialPrompt:  "Review the attention flow",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	noteID := "session:" + res.Session.ID
	app.WaitUntil(8*time.Second, func() bool {
		for _, n := range app.Notifications {
			if n.ID == noteID {
				return true
			}
		}
		return false
	})

	// From the map the notification leads back to the page, though it was the app's page all along.
	app.Press("id:campus-explore")
	app.WaitForGone("id:campus-explore", 3*time.Second)
	app.PressNotification(noteID)
	app.WaitFor("id:campus-explore", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return len(app.Query("text:Review the attention flow")) > 0 })
	// Opening the session from the notification reads its finish.
	app.WaitUntil(5*time.Second, func() bool { return !fixture.SessionAttention(t, cl, res.Session.ID).AttentionRequired })
}
