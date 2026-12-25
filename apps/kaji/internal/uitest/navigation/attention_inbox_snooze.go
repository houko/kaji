//go:build !js

package navigation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AttentionInboxSnooze drives the sidebar grouped by status: unread finishes under Ready, snoozing from the row menu and the custom dialog into the collapsed Snoozed group, Done opening the next row that waits on the user, and the quiet all-clear state of Needs you.
func AttentionInboxSnooze(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	type demo struct{ title, prompt string }
	demos := []demo{
		{"Release notes", "Draft the release notes for the inbox and snooze work"},
		{"Flaky checkout test", "Find out why the checkout test fails on every third run"},
		{"Docs refresh", "Refresh the getting started guide for the new sidebar"},
	}
	ws := make([]protocol.CreateWorkspaceResponse, 0, len(demos))
	for _, dm := range demos {
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
			Cwd:            t.TempDir(),
			Title:          dm.title,
			InitialSession: &protocol.SessionConfig{Provider: "demo"},
			InitialPrompt:  dm.prompt,
		})
		if err != nil || res.Session == nil {
			t.Fatalf("create %s: %v", dm.title, err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 15000); err != nil {
			t.Fatal(err)
		}
		ws = append(ws, res)
	}
	release, flaky, docs := ws[0], ws[1], ws[2]
	for _, w := range ws {
		app.WaitFor("id:ws-row-"+w.Workspace.ID, 5*time.Second)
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

	// Home shares the sidebar's ranking: an unread finish is ready for review.
	app.Press("id:nav-home")
	app.WaitFor("id:home-surface", 3*time.Second)
	app.WaitFor("id:home-section-ready >> id:home-row-"+docs.Workspace.ID, 5*time.Second)
	app.Screenshot("inbox-00-home")

	app.WaitFor("id:sidebar-group-inbox:ready >> id:ws-row-"+docs.Workspace.ID, 3*time.Second)
	app.WaitFor("id:sidebar-section-inbox:needs", 3*time.Second)
	app.WaitFor("id:inbox-all-clear", 3*time.Second)
	app.Screenshot("inbox-01-ready")

	// Snooze from the row's context menu: the menu shows each choice's wake time, and the row moves to Snoozed with it.
	app.RightClick("id:ws-row-" + flaky.Workspace.ID)
	app.Press("id:ws-menu-snooze-" + flaky.Workspace.ID)
	app.WaitFor("id:ws-snooze-tomorrow-"+flaky.Workspace.ID, 3*time.Second)
	app.Screenshot("inbox-02-snooze-menu")
	app.Press("id:ws-snooze-tomorrow-" + flaky.Workspace.ID)
	app.WaitUntil(5*time.Second, func() bool { return workspace(flaky.Workspace.ID).IsSnoozed(time.Now()) })
	app.WaitFor("id:sidebar-section-inbox:snoozed", 3*time.Second)
	// Snoozed is collapsed until opened; its row says when it wakes.
	app.WaitForGone("id:ws-row-"+flaky.Workspace.ID, 3*time.Second)
	app.Press("id:sidebar-section-inbox:snoozed")
	app.WaitUntil(3*time.Second, func() bool {
		st := "id:ws-state-" + flaky.Workspace.ID
		return app.Exists(st) && strings.Contains(app.Find(st).Text, "Tomorrow")
	})
	if got := workspace(flaky.Workspace.ID).SnoozedUntil.Local(); got.Hour() != 9 || got.Minute() != 0 || !got.After(time.Now()) {
		t.Fatalf("snoozed until %v, want tomorrow at 09:00", got)
	}
	app.Screenshot("inbox-03-snoozed")

	// Done on the open workspace keeps its checkout and opens the other row that needs the user, which reads it.
	app.Press("id:ws-row-" + release.Workspace.ID)
	app.WaitUntil(5*time.Second, func() bool { return !fixture.SessionAttention(t, cl, release.Session.ID).AttentionRequired })
	// The workspace opened as a tab, which its row's menu offers to close (the tab row itself is hidden by default).
	app.RightClick("id:ws-row-" + release.Workspace.ID)
	app.Press("id:ws-menu-more-" + release.Workspace.ID)
	app.WaitFor("id:ws-menu-tab-"+release.Workspace.ID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-tab-"+release.Workspace.ID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-rename-"+release.Workspace.ID, 3*time.Second)
	if !fixture.SessionAttention(t, cl, docs.Session.ID).AttentionRequired {
		t.Fatal("the docs workspace was read before Done opened it")
	}
	app.Hover("id:ws-row-" + release.Workspace.ID)
	app.WaitFor("id:ws-done-"+release.Workspace.ID, 3*time.Second)
	app.Press("id:ws-done-" + release.Workspace.ID)
	if workspace(release.Workspace.ID).Archived {
		t.Fatal("completion archived the checkout")
	}
	app.WaitUntil(5*time.Second, func() bool { return !fixture.SessionAttention(t, cl, docs.Session.ID).AttentionRequired })
	// Show the diff rather than the chat, whose demo reply names the host's temp directory.
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.HoverOut()
	app.Press("id:sidebar-section-inbox:done")
	app.WaitFor("id:ws-row-"+release.Workspace.ID, 3*time.Second)
	app.Screenshot("inbox-04-done-next")
	// Completed work remains open.
	app.RightClick("id:ws-row-" + release.Workspace.ID)
	app.WaitFor("id:ws-menu-rename-"+release.Workspace.ID, 3*time.Second)
	app.Press("id:ws-menu-more-" + release.Workspace.ID)
	app.WaitFor("id:ws-menu-regenerate-title-"+release.Workspace.ID, 3*time.Second)
	if !app.Exists("id:ws-menu-tab-" + release.Workspace.ID) {
		t.Fatal("Done closed the workspace tab")
	}
	app.Key("escape")
	app.WaitForGone("id:ws-menu-regenerate-title-"+release.Workspace.ID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-rename-"+release.Workspace.ID, 3*time.Second)

	// A custom wake time within a year empties Ready, while Needs you stays quiet.
	app.RightClick("id:ws-row-" + docs.Workspace.ID)
	app.Press("id:ws-menu-snooze-" + docs.Workspace.ID)
	app.WaitFor("id:ws-snooze-custom-"+docs.Workspace.ID, 3*time.Second)
	app.Press("id:ws-snooze-custom-" + docs.Workspace.ID)
	app.WaitFor("id:snooze-custom-dialog", 3*time.Second)
	app.Screenshot("inbox-05-custom-snooze")
	app.Press("id:snooze-custom-save")
	app.WaitUntil(5*time.Second, func() bool { return workspace(docs.Workspace.ID).IsSnoozed(time.Now()) })
	app.WaitForGone("id:sidebar-section-inbox:ready", 3*time.Second)
	app.WaitFor("id:inbox-all-clear", 3*time.Second)
	app.Screenshot("inbox-06-all-clear")

	// Wake now brings a snoozed workspace back at once.
	app.RightClick("id:ws-row-" + docs.Workspace.ID)
	app.Press("id:ws-menu-snooze-" + docs.Workspace.ID)
	app.WaitFor("id:ws-wake-"+docs.Workspace.ID, 3*time.Second)
	app.Press("id:ws-wake-" + docs.Workspace.ID)
	app.WaitUntil(5*time.Second, func() bool { return workspace(docs.Workspace.ID).SnoozedUntil == nil })
	app.WaitFor("id:sidebar-group-inbox:ready >> id:ws-row-"+docs.Workspace.ID, 3*time.Second)
}
