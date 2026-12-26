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

// BoardProject puts a board in step with a GitHub project: its items become cards, a move on either side moves the other, what an outsider wrote waits for the user even with auto-run on, and a card goes into the project from its menu.
func BoardProject(t *testing.T) {
	project := fixture.UseDemoGitHubProject(t)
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

	// 1. The board's settings offer the projects of the repository's owner.
	app.Press("id:nav-fleet")
	app.Press("id:fleet-tab-kanban")
	app.WaitFor("id:board-header", 5*time.Second)
	app.WaitFor("id:board-settings", 5*time.Second)
	app.Settle()
	app.Screenshot("board-project/before")
	app.Press("id:board-settings")
	app.WaitFor("id:board-settings-panel", 3*time.Second)
	app.Press("id:board-github-project")
	app.WaitFor("id:board-github-project-0 >> text:Rocket roadmap", 10*time.Second)
	app.Press("id:board-github-project-0")
	app.Settle()
	app.Screenshot("board-project/settings")
	app.Press("id:board-settings-save")
	app.WaitForGone("id:board-settings-panel", 3*time.Second)
	app.WaitFor("id:board-project-link >> text:Rocket roadmap", 15*time.Second)
	app.WaitFor("id:kanban-col-todo >> text:Engine overheats on ascent", 10*time.Second)
	app.WaitFor("id:kanban-col-todo >> text:Support my own rocket", 5*time.Second)
	app.WaitFor("id:kanban-col-in_progress >> text:Paint the fins", 5*time.Second)
	app.Settle()
	app.Screenshot("board-project/board")

	// 2. A card that moves moves its item, and an item that moves its card.
	if _, err := cl.MoveBoardCard(ctx, protocol.BoardCardMoveRequest{CardID: card("Paint the fins").ID, Status: protocol.BoardInReview}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(20*time.Second, func() bool { return project.Status("paint") == "In Review" })
	project.SetStatus(t, "overheat", "Done")
	app.Press("id:board-project-sync")
	app.WaitFor("id:kanban-col-done >> text:Engine overheats on ascent", 15*time.Second)

	// 3. Auto-run leaves what an outsider wrote to the user.
	stranger := card("Support my own rocket")
	if app.Exists("id:board-card-by-hand-" + stranger.ID) {
		t.Error("a card says that it waits for the user while nothing starts by itself")
	}
	app.Press("id:board-autorun")
	app.WaitFor("id:board-card-by-hand-"+stranger.ID, 5*time.Second)
	app.Settle()
	app.Screenshot("board-project/auto-run")
	if c := card("Support my own rocket"); c.Started() || c.Status != protocol.BoardTodo {
		t.Errorf("auto-run started what an outsider wrote: %+v", c)
	}
	app.Press("id:board-autorun")
	app.WaitForGone("id:board-card-by-hand-"+stranger.ID, 5*time.Second)

	// 4. A card of the board goes into the project from its menu.
	added, err := cl.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: boards[0].ID, Title: "Refuel the tank"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:board-card-menu-"+added.ID, 5*time.Second)
	app.Press("id:board-card-menu-" + added.ID)
	app.WaitFor("id:board-card-to-project-"+added.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("board-project/menu")
	app.Press("id:board-card-to-project-" + added.ID)
	app.WaitUntil(15*time.Second, func() bool { return project.Status("refuel") == "Todo" })
	app.WaitUntil(10*time.Second, func() bool { return card("Refuel the tank").Item != nil })

	// 5. A phone shows the same board.
	phone := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(phone, "tab-spaces")
	phone.WaitFor("id:spaces-view-board", 5*time.Second)
	phone.Press("id:spaces-view-board")
	phone.WaitFor("id:board-project-link", 10*time.Second)
	phone.Settle()
	phone.Screenshot("board-project/phone")

	// 6. A sync that fails says why until one works again.
	project.SetReachable(t, false)
	app.Press("id:board-project-sync")
	app.WaitFor("text:/^The GitHub project was not synced: .*error connecting to api.github.com/", 15*time.Second)
	app.Settle()
	app.Screenshot("board-project/failed")
	project.SetReachable(t, true)
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:board-project-sync") })
	app.Press("id:board-project-sync")
	app.WaitForGone("id:board-project-error", 15*time.Second)
}
