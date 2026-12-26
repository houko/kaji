//go:build !js

package server

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// boardTestRepo is a git repository with one commit, registered as a project of d.
func boardTestRepo(t *testing.T, ctx context.Context, cl *client.Client) protocol.Project {
	t.Helper()
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "--allow-empty", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	return proj
}

// TestBoardCardDispatch covers a card's run through the daemon: starting it creates a worktree workspace and a demo agent with the card's prompt, the finished turn moves it to review with the session's last words and every client hears board.changed, send back runs another turn, accept archives the workspace when the board says so, and a card whose session cannot start goes back to To do.
func TestBoardCardDispatch(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	events := make(chan protocol.BoardChanged, 64)
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "boards"}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			var ev protocol.BoardChanged
			if sm.Type == protocol.MsgBoardChangedEvent && json.Unmarshal(sm.Data, &ev) == nil {
				events <- ev
			}
		},
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	proj := boardTestRepo(t, ctx, cl)

	boards, err := cl.ListBoards(ctx, proj.ID)
	if err != nil || len(boards) != 1 {
		t.Fatalf("default board: %+v %v", boards, err)
	}
	b := boards[0]
	b.Provider, b.Model = "demo", "kaji-fast"
	if b, err = cl.UpsertBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	card, err := cl.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: b.ID, Title: "Summarize readme", Prompt: "Summarize the readme"})
	if err != nil {
		t.Fatal(err)
	}
	waitCard := func(what string, ok func(protocol.BoardCard) bool) protocol.BoardCard {
		t.Helper()
		for {
			res, err := cl.ListBoardCards(ctx, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range res.Cards {
				if c.ID == card.ID && ok(c) {
					return c
				}
			}
			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %s: %+v", what, res.Cards)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}

	started, err := cl.StartBoardCard(ctx, protocol.BoardCardStartRequest{CardID: card.ID})
	if err != nil || started.Status != protocol.BoardInProgress || started.WorkspaceID == "" || started.SessionID == "" {
		t.Fatalf("start: %+v %v", started, err)
	}
	ag, err := cl.GetSession(ctx, started.SessionID)
	if err != nil || ag.WorkspaceID != started.WorkspaceID || ag.Provider != "demo" || ag.Model != "kaji-fast" || ag.Title != "Summarize readme" {
		t.Fatalf("card session: %+v %v", ag, err)
	}
	ws, ok, _ := d.store.GetWorkspace(started.WorkspaceID)
	if !ok || ws.Kind != protocol.WorkspaceKindWorktree || ws.Title != "Summarize readme" || ws.BoardCardID != card.ID || ws.ProjectID != proj.ID {
		t.Fatalf("card workspace: %+v", ws)
	}

	review := waitCard("review", func(c protocol.BoardCard) bool { return c.Status == protocol.BoardInReview })
	if !strings.Contains(review.LastMessage, "Summarize the readme") {
		t.Fatalf("last message: %q", review.LastMessage)
	}
	sawReview := false
	for !sawReview {
		select {
		case ev := <-events:
			for _, c := range ev.Cards {
				sawReview = sawReview || (c.ID == card.ID && c.Status == protocol.BoardInReview)
			}
		case <-ctx.Done():
			t.Fatal("no board.changed event for the card entering review")
		}
	}
	// The event goes out once the workspace shows the card's column.
	if ws, _, _ := d.store.GetWorkspace(started.WorkspaceID); ws.BoardStatus != protocol.BoardInReview {
		t.Fatalf("workspace column not mirrored: %q", ws.BoardStatus)
	}

	if _, err := cl.SendBackBoardCard(ctx, card.ID, "Add a table of contents"); err != nil {
		t.Fatal(err)
	}
	again := waitCard("review after send back", func(c protocol.BoardCard) bool {
		return c.Status == protocol.BoardInReview && strings.Contains(c.LastMessage, "table of contents")
	})
	if again.Error != "" {
		t.Fatalf("send back: %+v", again)
	}

	b.ArchiveOnAccept = true
	if _, err := cl.UpsertBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	done, err := cl.AcceptBoardCard(ctx, card.ID)
	if err != nil || done.Status != protocol.BoardDone {
		t.Fatalf("accept: %+v %v", done, err)
	}
	if ws, _, _ := d.store.GetWorkspace(started.WorkspaceID); !ws.Archived || ws.BoardStatus != protocol.BoardDone {
		t.Fatalf("accepted card's workspace: archived=%v status=%q", ws.Archived, ws.BoardStatus)
	}
	if _, err := os.Stat(ws.Cwd); err != nil {
		t.Fatalf("accept removed the worktree: %v", err)
	}

	// A card whose session cannot start returns to To do with the error, and its workspace is archived again.
	broken, err := cl.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: b.ID, Title: "Broken", Provider: "no-such-provider"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.StartBoardCard(ctx, protocol.BoardCardStartRequest{CardID: broken.ID}); err == nil || !strings.Contains(err.Error(), "no-such-provider") {
		t.Fatalf("start with an unknown provider: %v", err)
	}
	res, _ := cl.ListBoardCards(ctx, b.ID)
	for _, c := range res.Cards {
		if c.ID == broken.ID && (c.Status != protocol.BoardTodo || !strings.Contains(c.Error, "no-such-provider") || c.WorkspaceID != "") {
			t.Fatalf("failed card: %+v", c)
		}
	}
	list, _ := cl.ListWorkspaces(ctx, false)
	for _, w := range list {
		if w.Title == "Broken" {
			t.Fatalf("workspace of a failed start left active: %+v", w)
		}
	}
}

// TestBoardCardErrorTurn keeps a card whose session's turn fails in progress with the error.
func TestBoardCardErrorTurn(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "boards-error"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	proj := boardTestRepo(t, ctx, cl)
	boards, err := cl.ListBoards(ctx, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The demo agent answers a prompt that mentions its usage limit with a usage-limit error.
	card, err := cl.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: boards[0].ID, Title: "Limited", Prompt: "Run until the usage limit", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.StartBoardCard(ctx, protocol.BoardCardStartRequest{CardID: card.ID}); err != nil {
		t.Fatal(err)
	}
	for {
		res, err := cl.ListBoardCards(ctx, boards[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if c := res.Cards[0]; c.Error != "" {
			if c.Status != protocol.BoardInProgress || !strings.Contains(c.Error, "limit") {
				t.Fatalf("failed turn: %+v", c)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("card never showed the turn error: %+v", res.Cards)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// A daemon that was killed cannot tell the board that a card's turn is over, so the next one does.
func TestBoardCardShowsTheTurnACrashCut(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-time.Minute).UTC()
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-cut", Title: "Cut", Cwd: t.TempDir(), BoardCardID: "card-cut"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-cut", WorkspaceID: ws.ID, Cwd: ws.Cwd, Provider: "demo", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-cut", TurnStartedAt: &started}); err != nil {
		t.Fatal(err)
	}
	board, err := st.SaveBoard(protocol.Board{ID: "brd-cut", ProjectID: "proj-cut", Name: "Board"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBoardCard(protocol.BoardCard{ID: "card-cut", BoardID: board.ID, Title: "Cut", Status: protocol.BoardInProgress, StartedAt: &started, WorkspaceID: ws.ID, SessionID: "se-cut"}); err != nil {
		t.Fatal(err)
	}
	st.Close()

	d := startTestDaemon(t, home)
	card, err := d.boards.Card("card-cut")
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != protocol.BoardInProgress || card.Error != protocol.TurnCutByExitText {
		t.Fatalf("the card is %s with the error %q", card.Status, card.Error)
	}
}

// TestBoardPermissions keeps starting a card, which creates a workspace and session, behind workspace.manage, and auto-run behind automation.manage, for outside clients and MCP principals.
func TestBoardPermissions(t *testing.T) {
	writer := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite})
	for _, msg := range []string{protocol.MsgBoardListReq, protocol.MsgBoardCardListReq, protocol.MsgBoardCardUpsertReq, protocol.MsgBoardCardMoveReq, protocol.MsgBoardCardSendBackReq, protocol.MsgBoardCardAcceptReq} {
		if !writer.allowsInbound(msg) {
			t.Errorf("workspace.write cannot %s", msg)
		}
	}
	if writer.allowsInbound(protocol.MsgBoardCardStartReq) {
		t.Error("starting a card needs workspace.manage")
	}
	if writer.allowsInbound(protocol.MsgBoardAutoRunSetReq) {
		t.Error("auto-run needs automation.manage")
	}
	manager := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite, protocol.PermWorkspaceManage})
	if !manager.allowsInbound(protocol.MsgBoardCardStartReq) || !manager.allowsOutbound(protocol.MsgBoardChangedEvent) {
		t.Error("workspace.manage starts cards and hears board changes")
	}

	d := startTestDaemon(t, t.TempDir())
	tools := []string{"list_board_cards", "create_board_card", "update_board_card", "move_board_card", "start_board_card"}
	full := d.mcp.PrincipalToolNames(protocol.AccessPrincipal{ID: "pr-full", Kind: protocol.PrincipalKindMCPClient, Permissions: protocol.AllDaemonPermissions})
	for _, name := range tools {
		if !slices.Contains(full, name) {
			t.Errorf("%s is not classified for principals", name)
		}
	}
	supervised := d.mcp.PrincipalToolNames(protocol.AccessPrincipal{ID: "pr-sup", Kind: protocol.PrincipalKindMCPClient, Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite}})
	if !slices.Contains(supervised, "create_board_card") || !slices.Contains(supervised, "move_board_card") {
		t.Errorf("workspace.write principal cannot plan cards: %v", supervised)
	}
	if slices.Contains(supervised, "start_board_card") {
		t.Error("start_board_card needs workspace.manage")
	}
}
