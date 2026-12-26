package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListBoards lists a project's Kanban boards; the daemon creates the project's default board on first use.
func (c *Client) ListBoards(ctx context.Context, projectID string) ([]protocol.Board, error) {
	var out protocol.BoardListResponse
	err := c.Call(ctx, protocol.MsgBoardListReq, protocol.BoardListRequest{ProjectID: projectID}, &out)
	return out.Boards, err
}

// UpsertBoard creates a board (no ID) or saves a board's settings.
func (c *Client) UpsertBoard(ctx context.Context, b protocol.Board) (protocol.Board, error) {
	var out protocol.Board
	err := c.Call(ctx, protocol.MsgBoardUpsertReq, protocol.BoardUpsertRequest{Board: b}, &out)
	return out, err
}

// DeleteBoard deletes a board and its cards.
func (c *Client) DeleteBoard(ctx context.Context, boardID string) error {
	return c.Call(ctx, protocol.MsgBoardDeleteReq, protocol.BoardDeleteRequest{BoardID: boardID}, nil)
}

// ListBoardCards fetches a board with its cards in column order.
func (c *Client) ListBoardCards(ctx context.Context, boardID string) (protocol.BoardCardListResponse, error) {
	var out protocol.BoardCardListResponse
	err := c.Call(ctx, protocol.MsgBoardCardListReq, protocol.BoardCardListRequest{BoardID: boardID}, &out)
	return out, err
}

// UpsertBoardCard adds a card to To do (no ID) or edits one.
func (c *Client) UpsertBoardCard(ctx context.Context, card protocol.BoardCard) (protocol.BoardCard, error) {
	var out protocol.BoardCard
	err := c.Call(ctx, protocol.MsgBoardCardUpsertReq, protocol.BoardCardUpsertRequest{Card: card}, &out)
	return out, err
}

// AddIssueCard adds a card for issue to card.BoardID, or returns the one a board of its project already has. What card leaves empty comes from the issue and the project's issue prompt.
func (c *Client) AddIssueCard(ctx context.Context, card protocol.BoardCard, issue protocol.ForgeIssue) (protocol.BoardCard, error) {
	var out protocol.BoardCard
	err := c.Call(ctx, protocol.MsgBoardCardUpsertReq, protocol.BoardCardUpsertRequest{Card: card, Issue: &issue}, &out)
	return out, err
}

// DeleteBoardCard deletes a card.
func (c *Client) DeleteBoardCard(ctx context.Context, cardID string) error {
	return c.Call(ctx, protocol.MsgBoardCardDeleteReq, protocol.BoardCardDeleteRequest{CardID: cardID}, nil)
}

// MoveBoardCard moves a card to another column or position.
func (c *Client) MoveBoardCard(ctx context.Context, req protocol.BoardCardMoveRequest) (protocol.BoardCard, error) {
	var out protocol.BoardCard
	err := c.Call(ctx, protocol.MsgBoardCardMoveReq, req, &out)
	return out, err
}

// StartBoardCard starts a To do card in its own workspace and session, or in an existing session's chat.
func (c *Client) StartBoardCard(ctx context.Context, req protocol.BoardCardStartRequest) (protocol.BoardCard, error) {
	var out protocol.BoardCard
	err := c.Call(ctx, protocol.MsgBoardCardStartReq, req, &out)
	return out, err
}

// SendBackBoardCard sends a card's session a message and returns the card to in progress.
func (c *Client) SendBackBoardCard(ctx context.Context, cardID, message string) (protocol.BoardCard, error) {
	var out protocol.BoardCard
	err := c.Call(ctx, protocol.MsgBoardCardSendBackReq, protocol.BoardCardSendBackRequest{CardID: cardID, Message: message}, &out)
	return out, err
}

// AcceptBoardCard moves a card to done.
func (c *Client) AcceptBoardCard(ctx context.Context, cardID string) (protocol.BoardCard, error) {
	var out protocol.BoardCard
	err := c.Call(ctx, protocol.MsgBoardCardAcceptReq, protocol.BoardCardAcceptRequest{CardID: cardID}, &out)
	return out, err
}

// SetBoardAutoRun turns a board's auto-run on or off; concurrency 0 keeps the current number.
func (c *Client) SetBoardAutoRun(ctx context.Context, boardID string, enabled bool, concurrency int) (protocol.Board, error) {
	return c.UpdateBoardAutoRun(ctx, protocol.BoardAutoRunSetRequest{BoardID: boardID, Enabled: enabled, Concurrency: concurrency})
}

// UpdateBoardAutoRun is SetBoardAutoRun with the hours in which the board starts nothing.
func (c *Client) UpdateBoardAutoRun(ctx context.Context, req protocol.BoardAutoRunSetRequest) (protocol.Board, error) {
	var out protocol.Board
	err := c.Call(ctx, protocol.MsgBoardAutoRunSetReq, req, &out)
	return out, err
}

// SetBoardIssues makes a board follow the issues of its repository, or ends that.
func (c *Client) SetBoardIssues(ctx context.Context, req protocol.BoardIssuesSetRequest) (protocol.Board, error) {
	var out protocol.Board
	err := c.Call(ctx, protocol.MsgBoardIssuesSetReq, req, &out)
	return out, err
}

// SyncBoardIssues syncs a board with the issues it follows now.
func (c *Client) SyncBoardIssues(ctx context.Context, boardID string) (protocol.Board, error) {
	var out protocol.Board
	err := c.Call(ctx, protocol.MsgBoardIssuesSyncReq, protocol.BoardIssuesSyncRequest{BoardID: boardID}, &out)
	return out, err
}

// OpenBoardIssue opens an issue from a card.
func (c *Client) OpenBoardIssue(ctx context.Context, cardID string) (protocol.BoardCard, error) {
	var out protocol.BoardCard
	err := c.Call(ctx, protocol.MsgBoardIssueOpenReq, protocol.BoardIssueOpenRequest{CardID: cardID}, &out)
	return out, err
}

// BoardProjects lists the open GitHub projects of owner, or of the owner of the board's repository when that is empty.
func (c *Client) BoardProjects(ctx context.Context, boardID, owner string) ([]protocol.BoardProject, error) {
	var out protocol.BoardProjectListResponse
	err := c.Call(ctx, protocol.MsgBoardProjectListReq, protocol.BoardProjectListRequest{BoardID: boardID, Owner: owner}, &out)
	return out.Projects, err
}

// SetBoardProject puts a board in step with a GitHub project, or ends that when req names none.
func (c *Client) SetBoardProject(ctx context.Context, req protocol.BoardProjectSetRequest) (protocol.Board, error) {
	var out protocol.Board
	err := c.Call(ctx, protocol.MsgBoardProjectSetReq, req, &out)
	return out, err
}

// SyncBoardProject syncs a board with its GitHub project now.
func (c *Client) SyncBoardProject(ctx context.Context, boardID string) (protocol.Board, error) {
	var out protocol.Board
	err := c.Call(ctx, protocol.MsgBoardProjectSyncReq, protocol.BoardProjectSyncRequest{BoardID: boardID}, &out)
	return out, err
}

// AddBoardCardToProject adds a card to the GitHub project of its board.
func (c *Client) AddBoardCardToProject(ctx context.Context, cardID string) (protocol.BoardCard, error) {
	var out protocol.BoardCard
	err := c.Call(ctx, protocol.MsgBoardProjectAddReq, protocol.BoardProjectAddRequest{CardID: cardID}, &out)
	return out, err
}
