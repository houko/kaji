//go:build !js

package gitops

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BoardIssues makes a board follow the issues of its repository: they become cards, the board writes nothing there until it may, a card says that it closes its issue before it does, a reopened issue brings its card back, and a card opens an issue after it said who will see it.
func BoardIssues(t *testing.T) {
	repo := fixture.UseDemoGitHubIssues(t)
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	workspaces, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(workspaces) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	boards, err := cl.ListBoards(ctx, workspaces[0].ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	card := func(title string) protocol.BoardCard {
		t.Helper()
		res, err := cl.ListBoardCards(ctx, boards[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Cards {
			if c.Title == title {
				return c
			}
		}
		return protocol.BoardCard{}
	}
	const engine = "Engine overheats on ascent"

	// 1. The board follows the issues and only reads.
	app.Press("id:nav-fleet")
	app.Press("id:fleet-tab-kanban")
	app.WaitFor("id:board-settings", 5*time.Second)
	app.Press("id:board-settings")
	app.WaitFor("id:board-issues", 3*time.Second)
	app.Settle()
	app.Screenshot("board-issues/before")
	app.Press("id:board-issues")
	app.WaitFor("id:board-issues-write", 3*time.Second)
	if app.Find("id:board-issues-write").Props.Checked {
		t.Fatal("a board that follows issues may change them without being asked")
	}
	app.Settle()
	app.Screenshot("board-issues/settings")
	app.Press("id:board-settings-save")
	app.WaitFor("id:kanban-col-todo >> text:"+engine, 15*time.Second)
	app.WaitFor("id:kanban-col-todo >> text:Support my own rocket", 5*time.Second)
	id := card(engine).ID
	if app.Exists("id:board-card-closes-" + id) {
		t.Error("a card says that it closes its issue on a board that may not")
	}
	if !card("Support my own rocket").ByHand {
		t.Error("auto-run may start what an outsider wrote")
	}

	// 2. With leave to write the card says what will happen, and it happens when the card is done.
	app.Press("id:board-settings")
	app.WaitFor("id:board-issues-write", 3*time.Second)
	app.Press("id:board-issues-write")
	app.Press("id:board-settings-save")
	app.WaitFor("id:board-card-closes-"+id, 15*time.Second)
	app.Settle()
	app.Screenshot("board-issues/board")
	if repo.Closed(4) {
		t.Fatal("the issue was closed before its card was done")
	}
	if _, err := cl.MoveBoardCard(ctx, protocol.BoardCardMoveRequest{CardID: id, Status: protocol.BoardDone}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(20*time.Second, func() bool { return repo.Closed(4) })
	app.WaitUntil(10*time.Second, func() bool { return card(engine).Issue.State == "closed" })
	app.WaitForGone("id:board-card-closes-"+id, 5*time.Second)

	// 3. Somebody reopens it: the card comes back and the issue stays open.
	repo.Reopen(t)
	app.Press("id:board-issues-sync")
	app.WaitFor("id:kanban-col-todo >> text:"+engine, 15*time.Second)
	if repo.Closed(4) {
		t.Error("a reopened issue was closed again")
	}

	// 4. A card opens an issue, and asks before.
	added, err := cl.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: boards[0].ID, Title: "Refuel the tank"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:board-card-menu-"+added.ID, 5*time.Second)
	app.Press("id:board-card-menu-" + added.ID)
	app.WaitFor("id:board-card-to-issue-"+added.ID, 3*time.Second)
	app.Press("id:board-card-to-issue-" + added.ID)
	app.WaitFor("id:board-card-to-issue-confirm-"+added.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("board-issues/open")
	if repo.Exists(9) {
		t.Fatal("the issue was opened before the user agreed")
	}
	app.Press("id:board-card-to-issue-confirm-" + added.ID)
	app.WaitFor("id:board-card-issue-"+added.ID+" >> text:#9", 15*time.Second)
	app.WaitForGone("id:board-card-to-issue-confirm-"+added.ID, 5*time.Second)

	// 5. A phone shows the same.
	phone := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(phone, "tab-spaces")
	phone.WaitFor("id:spaces-view-board", 5*time.Second)
	phone.Press("id:spaces-view-board")
	phone.WaitFor("id:board-card-closes-"+id, 10*time.Second)
	phone.Settle()
	phone.Screenshot("board-issues/phone")

	// 6. A sync that fails says why until one works again.
	repo.SetReachable(t, false)
	app.Press("id:board-issues-sync")
	app.WaitFor("text:/^The issues were not synced: .*error connecting to api.github.com/", 15*time.Second)
	repo.SetReachable(t, true)
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:board-issues-sync") })
	app.Press("id:board-issues-sync")
	app.WaitForGone("id:board-issues-error", 15*time.Second)
}
