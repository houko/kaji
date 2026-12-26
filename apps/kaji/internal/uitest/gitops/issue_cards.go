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

// IssueCards puts an issue of the repository on the project's board from the issue list, on the desktop and on a phone: the list then says so and leads to the card, which links back to the issue.
func IssueCards(t *testing.T) {
	fixture.UseDemoGitLabForge(t)
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	workspaces, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(workspaces) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	ws := workspaces[0]
	boards, err := cl.ListBoards(ctx, ws.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	cards := func() []protocol.BoardCard {
		t.Helper()
		res, err := cl.ListBoardCards(ctx, boards[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return res.Cards
	}

	// 1. One press puts the issue on the board, and its row says so.
	app.Press("id:ws-header-more")
	app.Press("id:ws-more-tasks")
	app.Press("id:ws-more-tasks-github")
	app.WaitFor("id:git-issues-section >> id:btn-issue-to-board-#4", 10*time.Second)
	app.Press("id:btn-issue-to-board-#4")
	app.WaitFor("id:btn-issue-on-board-#4", 10*time.Second)
	app.WaitFor("id:btn-issue-to-board-#6", 3*time.Second)
	app.Settle()
	app.Screenshot("issue-cards/issues")
	list := cards()
	if len(list) != 1 || list[0].Title != "Engine overheats on ascent" || list[0].Status != protocol.BoardTodo || list[0].Issue == nil || list[0].Issue.URL != "https://gitlab.com/acme/rocket/-/issues/4" {
		t.Fatalf("cards: %+v", list)
	}

	// 2. The row leads to the board, where the card links to the issue.
	app.Press("id:btn-issue-on-board-#4")
	app.WaitFor("id:screen-fleet", 5*time.Second)
	app.WaitFor("id:kanban-col-todo >> id:board-card-"+list[0].ID, 10*time.Second)
	app.WaitFor("id:board-card-issue-"+list[0].ID+" >> text:#4", 3*time.Second)
	app.Settle()
	app.Screenshot("issue-cards/board")

	// 3. A phone knows of the card, and adds the other issue.
	phone := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, ws.ID)
	phone.Press("id:ws-row-" + ws.ID)
	phone.WaitFor("id:mobile-workspace-header", 5*time.Second)
	phone.Press("id:thread-contact")
	phone.WaitFor("id:phone-contact", 3*time.Second)
	phone.ScrollIntoView("id:contact-pane-git")
	phone.Press("id:contact-pane-git")
	phone.WaitFor("id:phone-pane-git", 3*time.Second)
	phone.Press("id:git-more")
	phone.WaitFor("id:ws-more-tasks-github", 3*time.Second)
	phone.ScrollIntoView("id:ws-more-tasks-github")
	phone.Press("id:ws-more-tasks-github")
	phone.WaitFor("id:git-issues-section >> id:btn-issue-on-board-#4", 10*time.Second)
	phone.Settle()
	phone.Screenshot("issue-cards/phone")
	phone.Press("id:btn-issue-to-board-#6")
	phone.WaitFor("id:btn-issue-on-board-#6", 10*time.Second)
	if list = cards(); len(list) != 2 {
		t.Fatalf("cards after the phone's: %+v", list)
	}
}
