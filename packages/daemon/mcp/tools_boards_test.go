//go:build !js

package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/boards"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// boardToolOps is the daemon surface the board tools need when no card starts: every project exists and nothing else happens.
type boardToolOps struct{}

func (boardToolOps) ProjectExists(string) bool { return true }
func (boardToolOps) StartWorkspace(context.Context, protocol.Board, protocol.BoardCard) error {
	return nil
}
func (boardToolOps) Session(string) (protocol.SessionSnapshot, bool) {
	return protocol.SessionSnapshot{}, false
}
func (boardToolOps) SendMessage(string, string, []protocol.SessionAttachment) error {
	return nil
}
func (boardToolOps) LastReply(string) string       { return "" }
func (boardToolOps) ArchiveWorkspace(string) error { return nil }
func (boardToolOps) IssuePrompt(_ context.Context, _ protocol.Board, issue protocol.ForgeIssue) string {
	return "Resolve: " + issue.Title
}
func (boardToolOps) MirrorWorkspaceStatus(string, string, protocol.WorkspaceBoardStatus) {}
func (boardToolOps) DefaultProvider() string                                             { return "" }
func (boardToolOps) ProviderModes(string) []protocol.SessionMode                         { return nil }
func (boardToolOps) ScheduleCapReached() bool                                            { return false }
func (boardToolOps) ParseProject(context.Context, protocol.Board, string) (protocol.BoardProject, error) {
	return protocol.BoardProject{}, nil
}
func (boardToolOps) ReadProject(context.Context, protocol.Board, protocol.BoardProject) (git.GitHubProject, error) {
	return git.GitHubProject{}, nil
}
func (boardToolOps) SetItemStatus(context.Context, protocol.Board, git.GitHubProject, string, string) error {
	return nil
}
func (boardToolOps) AddItem(context.Context, protocol.Board, git.GitHubProject, protocol.BoardCard) (string, error) {
	return "", nil
}
func (boardToolOps) ReadIssues(context.Context, protocol.Board, string, time.Time) (git.IssueFeed, error) {
	return git.IssueFeed{}, nil
}
func (boardToolOps) NewestIssues(context.Context, protocol.Board) ([]git.FeedIssue, error) {
	return nil, nil
}
func (boardToolOps) ReadIssue(context.Context, protocol.Board, int) (protocol.ForgeIssue, error) {
	return protocol.ForgeIssue{}, nil
}
func (boardToolOps) OpenIssue(context.Context, protocol.Board, string, string, string) (protocol.ForgeIssue, error) {
	return protocol.ForgeIssue{}, nil
}
func (boardToolOps) CloseIssue(context.Context, protocol.Board, int) error { return nil }
func (boardToolOps) Changed(protocol.BoardChanged)                         {}

// TestBoardCardModeCeiling checks that a supervised client cannot plant a card whose session would run above the client's mode ceiling once auto-run or a person starts it.
func TestBoardCardModeCeiling(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	bd := boards.New(srv.st, boardToolOps{})
	srv.deps.Boards = bd
	cs := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))

	var created boardCardView
	call(t, cs, "create_board_card", map[string]any{"projectId": "proj-1", "title": "Ship it", "mode": "full-access"}, &created)
	card, err := bd.Card(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if card.ModeID != protocol.SessionModeDefault {
		t.Fatalf("a supervised client's card mode should clamp to default, got %q", card.ModeID)
	}

	call(t, cs, "update_board_card", map[string]any{"cardId": created.ID, "mode": "bypassPermissions"}, nil)
	if card, _ = bd.Card(created.ID); card.ModeID != protocol.SessionModeDefault {
		t.Fatalf("an edited card mode should clamp too, got %q", card.ModeID)
	}

	call(t, cs, "create_board_card", map[string]any{"projectId": "proj-1", "title": "Follow the board"}, &created)
	if card, _ = bd.Card(created.ID); card.ModeID != "" {
		t.Fatalf("a card without a mode follows the board's, got %q", card.ModeID)
	}

	full := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	call(t, full, "create_board_card", map[string]any{"projectId": "proj-1", "title": "Trusted", "mode": "full-access"}, &created)
	if card, _ = bd.Card(created.ID); card.ModeID != protocol.SessionModeFullAccess {
		t.Fatalf("a full access client keeps full-access, got %q", card.ModeID)
	}
}
