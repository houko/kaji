//go:build !js

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// KanbanDispatchVisualAcceptance covers the Fleet board's cards: a card added in To do starts its own worktree and demo agent, lands in Review with the session's last message when the session finishes, Accept moves it to Done, and a card dragged onto In progress starts too.
func KanbanDispatchVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "kanban-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	fixture.RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Payments service\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "payments"})
	if err != nil {
		t.Fatal(err)
	}
	boards, err := cl.ListBoards(ctx, proj.ID)
	if err != nil || len(boards) != 1 {
		t.Fatalf("default board: %+v %v", boards, err)
	}
	board := boards[0]
	board.Provider, board.Model = "demo", "kaji-fast"
	if board, err = cl.UpsertBoard(ctx, board); err != nil {
		t.Fatal(err)
	}
	// A workspace opened by hand keeps its place on the board beside the cards.
	mainWS, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: repo, Title: "Main checkout"})
	if err != nil {
		t.Fatal(err)
	}
	cardNamed := func(title string) (protocol.BoardCard, bool) {
		res, err := cl.ListBoardCards(ctx, board.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Cards {
			if c.Title == title {
				return c, true
			}
		}
		return protocol.BoardCard{}, false
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	// The app lands on Home once the workspaces are in; the board is visited after that.
	app.WaitFor("id:ws-row-"+mainWS.Workspace.ID, 5*time.Second)
	app.WaitFor("id:home-surface", 5*time.Second)
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 5*time.Second)
	app.Press("id:fleet-tab-kanban")
	app.WaitFor("id:board-header", 5*time.Second)
	app.WaitFor("id:board-add-card", 5*time.Second)

	// Add a card in To do.
	app.Press("id:board-add-card")
	app.WaitFor("id:board-card-form", 3*time.Second)
	app.Type("id:board-card-title", "Add a health check endpoint")
	app.Type("id:board-card-prompt", "Add a /healthz endpoint that reports the build version")
	app.Press("id:board-card-save")
	var card protocol.BoardCard
	app.WaitUntil(5*time.Second, func() bool {
		var ok bool
		card, ok = cardNamed("Add a health check endpoint")
		return ok
	})
	app.WaitFor("id:kanban-col-todo >> id:board-card-"+card.ID, 5*time.Second)
	app.WaitForGone("id:board-card-form", 3*time.Second)
	if _, err := cl.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: board.ID, Title: "Document the config flags", Prompt: "Document every config flag in the README"}); err != nil {
		t.Fatal(err)
	}
	second, _ := cardNamed("Document the config flags")
	app.WaitFor("id:kanban-col-todo >> id:board-card-"+second.ID, 5*time.Second)
	app.Settle()
	app.Screenshot("kanban-dispatch/01-todo-cards")

	// Start runs the card in its own worktree and session; the finished session puts it in Review with its last message.
	app.Press("id:board-card-start-" + card.ID)
	app.WaitUntil(30*time.Second, func() bool {
		c, _ := cardNamed(card.Title)
		return c.Status == protocol.BoardInReview
	})
	card, _ = cardNamed(card.Title)
	if card.WorkspaceID == "" || card.SessionID == "" || !strings.Contains(card.LastMessage, "/healthz") {
		t.Fatalf("card after its session finished: %+v", card)
	}
	app.WaitFor("id:kanban-col-in_review >> id:board-card-last-"+card.ID, 5*time.Second)
	if got := app.Find("id:board-card-last-" + card.ID).Text; !strings.Contains(got, "/healthz") {
		t.Fatalf("review shows %q", got)
	}
	app.WaitFor("id:board-card-accept-"+card.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("kanban-dispatch/02-review-last-message")

	// Dragging a To do card onto In progress starts it.
	app.DragTo("id:board-card-"+second.ID, "id:kanban-col-in_progress")
	app.WaitUntil(30*time.Second, func() bool {
		c, _ := cardNamed(second.Title)
		return c.Started() && c.SessionID != ""
	})
	app.WaitUntil(30*time.Second, func() bool {
		c, _ := cardNamed(second.Title)
		return c.Status == protocol.BoardInReview
	})
	app.WaitFor("id:kanban-col-in_review >> id:board-card-"+second.ID, 5*time.Second)

	// Accept moves the reviewed card to Done.
	app.Press("id:board-card-accept-" + card.ID)
	app.WaitUntil(5*time.Second, func() bool {
		c, _ := cardNamed(card.Title)
		return c.Status == protocol.BoardDone
	})
	app.WaitFor("id:kanban-col-done >> id:board-card-"+card.ID, 5*time.Second)
	app.Settle()
	app.Screenshot("kanban-dispatch/03-dragged-and-accepted")

	// New board adds a second board to the project and shows it, empty, with the board picker.
	app.Press("id:board-new")
	app.WaitFor("id:board-select", 5*time.Second)
	app.WaitForGone("id:board-card-"+card.ID, 5*time.Second)
	list, err := cl.ListBoards(ctx, board.ProjectID)
	if err != nil || len(list) != 2 || list[1].Name != "Board 2" {
		t.Fatalf("boards after New board: %+v, %v", list, err)
	}
}
