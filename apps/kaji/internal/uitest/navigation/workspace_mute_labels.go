//go:build !js

package navigation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceMuteLabels drives mute, tint and labels from the sidebar and the workspace header: muting a row from its menu shows the bell-off glyph and its finish notifies nobody while unmuting brings notifications back, a session tab mutes one session, the Color menu tints the row and the header, and pressing a label chip on a row or in the header filters the sidebar behind a clearable chip.
func WorkspaceMuteLabels(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	// Finishes notify on this install, so a muted workspace's silence shows.
	prefs := map[string]string{"kaji.notificationPreferences": `{"version":0,"value":"{\"events\":{\"sessionFinished\":true}}"}`}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(prefs))
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	newWorkspace := func(title, sessionTitle string) (protocol.Workspace, protocol.SessionSnapshot) {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: res.Workspace.ID, Cwd: res.Workspace.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: sessionTitle}})
		if err != nil {
			t.Fatal(err)
		}
		return res.Workspace, ag
	}
	pay, paySession := newWorkspace("Payments API", "Fix refunds")
	docs, docsSession := newWorkspace("Docs site", "Refresh guides")
	edit, err := cl.EditWorkspaceLabels(ctx, protocol.WorkspaceLabelsEditRequest{WorkspaceID: pay.ID, Add: []string{"Backend", "urgent"}})
	if err != nil || len(edit.Created) != 2 {
		t.Fatalf("labels: %+v %v", edit, err)
	}
	backendID, urgentID := edit.Workspace.LabelIDs[0], edit.Workspace.LabelIDs[1]
	if _, err := cl.EditWorkspaceLabels(ctx, protocol.WorkspaceLabelsEditRequest{WorkspaceID: docs.ID, Add: []string{"docs"}}); err != nil {
		t.Fatal(err)
	}
	workspace := func(id string) protocol.Workspace {
		list, err := cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if w.ID == id {
				return w
			}
		}
		t.Fatalf("workspace %s not found", id)
		return protocol.Workspace{}
	}
	runTurn := func(sessionID, prompt string) {
		t.Helper()
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Text: prompt}); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitForFinish(ctx, sessionID, 15000); err != nil {
			t.Fatal(err)
		}
		app.WaitUntil(5*time.Second, func() bool { return fixture.SessionAttention(t, cl, sessionID).AttentionRequired })
	}
	payNote := protocol.SessionNotificationID(paySession.ID)

	// The user works in the docs workspace, so the payments session's finishes would notify this app.
	app.WaitFor("id:ws-row-"+docs.ID, 5*time.Second)
	app.Press("id:ws-row-" + docs.ID)
	app.WaitFor("id:session-tab-"+docsSession.ID, 5*time.Second)
	app.WaitFor("id:ws-label-"+pay.ID+"-"+backendID, 5*time.Second)

	// Mute the payments workspace from its row menu: the menu says it stays listed, and the row shows the bell-off glyph.
	app.RightClick("id:ws-row-" + pay.ID)
	app.Press("id:ws-menu-more-" + pay.ID)
	app.Press("id:ws-menu-mute-" + pay.ID)
	app.WaitFor("id:ws-menu-mute-"+pay.ID+"-always", 3*time.Second)
	app.WaitFor("text:Stays in the list, without notifications", 3*time.Second)
	app.Screenshot("mute-01-row-menu")
	app.Press("id:ws-menu-mute-" + pay.ID + "-always")
	app.WaitUntil(5*time.Second, func() bool { return workspace(pay.ID).IsMuted(time.Now()) })
	app.WaitFor("id:ws-muted-"+pay.ID, 3*time.Second)

	// Its finish raises the unread state but notifies nobody.
	runTurn(paySession.ID, "Check the refund retry once more")
	app.Settle()
	if fixture.Headless() && hasNotification(app, payNote) {
		t.Fatal("a muted workspace's finish notified")
	}
	app.WaitFor("id:ws-row-"+pay.ID, 3*time.Second)
	app.Screenshot("mute-02-muted-row")

	// A session tab mutes that session alone.
	app.RightClick("id:session-tab-" + docsSession.ID)
	app.Press("id:session-tab-mute-" + docsSession.ID)
	app.WaitFor("id:session-tab-mute-"+docsSession.ID+"-1h", 3*time.Second)
	app.Press("id:session-tab-mute-" + docsSession.ID + "-1h")
	app.WaitUntil(5*time.Second, func() bool { return fixture.SessionAttention(t, cl, docsSession.ID).IsMuted(time.Now()) })
	app.WaitFor("id:session-muted-"+docsSession.ID, 3*time.Second)
	if fixture.SessionAttention(t, cl, docsSession.ID).MutedUntil == nil {
		t.Fatal("the one-hour session mute has no end")
	}
	app.Screenshot("mute-03-session-muted")

	// Unmuting brings the notifications back, titled with the workspace and the session.
	app.RightClick("id:ws-row-" + pay.ID)
	app.Press("id:ws-menu-more-" + pay.ID)
	app.Press("id:ws-menu-mute-" + pay.ID + "-off")
	app.WaitUntil(5*time.Second, func() bool { return !workspace(pay.ID).Muted })
	app.WaitForGone("id:ws-muted-"+pay.ID, 3*time.Second)
	runTurn(paySession.ID, "And confirm the fix holds")
	if fixture.Headless() {
		app.WaitUntil(8*time.Second, func() bool { return hasNotification(app, payNote) })
		for _, n := range app.Notifications {
			if n.ID == payNote && (n.Title != "Payments API · Fix refunds" || strings.TrimSpace(n.Body) == "") {
				t.Fatalf("finish notification: %+v", n)
			}
		}
	}

	// The Color menu tints the row and the open workspace's header.
	app.RightClick("id:ws-row-" + pay.ID)
	app.Press("id:ws-menu-more-" + pay.ID)
	app.Press("id:ws-menu-color-" + pay.ID)
	app.WaitFor("id:ws-color-emerald-"+pay.ID, 3*time.Second)
	app.Screenshot("mute-04-color-menu")
	app.Press("id:ws-color-emerald-" + pay.ID)
	app.WaitUntil(5*time.Second, func() bool { return workspace(pay.ID).Color == "emerald" })
	app.Press("id:ws-row-" + pay.ID)
	app.WaitFor("id:ws-header-tint", 5*time.Second)
	// Show the diff rather than the chat, whose demo reply names the host's temp directory.
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.Screenshot("mute-05-tinted-header")

	// A row's label chip filters the sidebar behind a clearable chip.
	app.Press("id:ws-label-" + pay.ID + "-" + backendID)
	app.WaitFor("id:sidebar-label-filter", 3*time.Second)
	app.WaitForGone("id:ws-row-"+docs.ID, 3*time.Second)
	app.Screenshot("mute-06-label-filter")
	app.Press("id:sidebar-label-filter-clear")
	app.WaitFor("id:ws-row-"+docs.ID, 3*time.Second)
	app.WaitForGone("id:sidebar-label-filter", 3*time.Second)

	// So does a label in the workspace header's ⋯ menu.
	app.Press("id:ws-header-more")
	app.Press("id:ws-more-labels")
	app.Press("id:ws-header-label-" + urgentID)
	app.WaitFor("id:sidebar-label-filter", 3*time.Second)
	app.WaitForGone("id:ws-row-"+docs.ID, 3*time.Second)
	app.Press("id:sidebar-label-filter-clear")
	app.WaitFor("id:ws-row-"+docs.ID, 3*time.Second)

	// Settings keep prompts of muted workspaces on by default.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-notifications")
	app.WaitFor("id:settings-notify-muted-urgent", 3*time.Second)
	app.ScrollIntoView("id:settings-notify-muted-urgent")
	app.Settle()
	app.Screenshot("mute-07-settings")
}
