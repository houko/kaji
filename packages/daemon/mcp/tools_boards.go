//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type listBoardCardsInput struct {
	BoardID   string `json:"boardId,omitempty" jsonschema:"Board to list; omitted: the first board of projectId, else of your workspace's project"`
	ProjectID string `json:"projectId,omitempty" jsonschema:"Project whose first board to list when boardId is omitted"`
	Status    string `json:"status,omitempty" jsonschema:"Only cards in this column: todo, in_progress, review or done"`
}

type createBoardCardInput struct {
	BoardID   string `json:"boardId,omitempty" jsonschema:"Board to add the card to; omitted: the first board of projectId, else of your workspace's project"`
	ProjectID string `json:"projectId,omitempty" jsonschema:"Project whose first board gets the card when boardId is omitted"`
	Title     string `json:"title,omitempty" jsonschema:"Card title, also the title of the workspace the card starts; required unless issue is given"`
	Prompt    string `json:"prompt,omitempty" jsonschema:"What the card's session is asked to do (up to 20000 characters); omitted: the title, or the text of the issue"`
	Issue     int    `json:"issue,omitempty" jsonschema:"Number of an issue of the project's repository to make the card from"`
	Provider  string `json:"provider,omitempty" jsonschema:"Agent provider for this card; omitted: the board's"`
	Model     string `json:"model,omitempty" jsonschema:"Model for this card; omitted: the board's"`
	Mode      string `json:"mode,omitempty" jsonschema:"Session mode for this card; omitted: the board's"`
}

type updateBoardCardInput struct {
	CardID   string  `json:"cardId"`
	Title    *string `json:"title,omitempty" jsonschema:"New title"`
	Prompt   *string `json:"prompt,omitempty" jsonschema:"New prompt"`
	Provider *string `json:"provider,omitempty" jsonschema:"New provider override; empty uses the board's"`
	Model    *string `json:"model,omitempty" jsonschema:"New model override; empty uses the board's"`
	Mode     *string `json:"mode,omitempty" jsonschema:"New mode override; empty uses the board's"`
}

type moveBoardCardInput struct {
	CardID string   `json:"cardId"`
	Status string   `json:"status" jsonschema:"Column to move to: todo, in_progress, review or done; a card that has not started goes to in_progress through start_board_card"`
	Order  *float64 `json:"order,omitempty" jsonschema:"Position in the column, lower first; omitted: last"`
}

type startBoardCardInput struct {
	CardID string `json:"cardId"`
}

// boardCardView is a card as the board tools report it, without attachment contents.
type boardCardView struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Prompt      string `json:"prompt,omitempty"`
	Attachments int    `json:"attachments,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	NeedsYou    bool   `json:"needsYou,omitempty"`
	LastMessage string `json:"lastMessage,omitempty"`
	Error       string `json:"error,omitempty"`
	// Issue is the issue the card was made from.
	Issue *protocol.BoardCardIssue `json:"issue,omitempty"`
}

func boardCardSummary(c protocol.BoardCard) boardCardView {
	return boardCardView{Issue: c.Issue, ID: c.ID, Title: c.Title, Status: string(c.Status), Prompt: c.Prompt, Attachments: len(c.Attachments), WorkspaceID: c.WorkspaceID, SessionID: c.SessionID, NeedsYou: c.NeedsYou, LastMessage: c.LastMessage, Error: c.Error}
}

// projectIssue reads an issue of the repository a project is in.
func (s *Server) projectIssue(ctx context.Context, projectID string, number int) (protocol.ForgeIssue, error) {
	proj, ok, err := s.st.GetProject(projectID)
	if err != nil {
		return protocol.ForgeIssue{}, err
	}
	if !ok {
		return protocol.ForgeIssue{}, fmt.Errorf("project %q not found", projectID)
	}
	item, err := s.git.GetForgeItem(ctx, protocol.ForgeItemRequest{Cwd: proj.Path, Kind: protocol.ForgeItemIssue, Number: number})
	if err != nil {
		return protocol.ForgeIssue{}, err
	}
	return item.Issue(), nil
}

// registerBoardTools adds the Kanban board tools, so a lead session can plan work as cards and dispatch them to their own worktrees and sessions.
func (s *Server) registerBoardTools(c *catalog) {
	bd := s.deps.Boards
	if bd == nil {
		return
	}
	g := protocol.KajiToolGroupOrchestration
	resolveBoard := func(boardID, projectID string) (protocol.Board, error) {
		if boardID = strings.TrimSpace(boardID); boardID != "" {
			b, _, err := bd.Cards(boardID)
			return b, err
		}
		if projectID = strings.TrimSpace(projectID); projectID == "" {
			ws, ok := s.callerWorkspace(c)
			if !ok || ws.ProjectID == "" {
				return protocol.Board{}, errors.New("boardId or projectId is required")
			}
			projectID = ws.ProjectID
		}
		list, err := bd.ListBoards(projectID)
		if err != nil {
			return protocol.Board{}, err
		}
		return list[0], nil
	}
	// A card a supervised client writes keeps its mode within the client's ceiling, because the card may later start without the client: from the board's auto-run or by a person. An empty mode keeps following the board.
	cardMode := func(mode string) (string, error) {
		if mode = strings.TrimSpace(mode); mode == "" {
			return "", nil
		}
		return c.clampMode(mode)
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_board_cards",
		Description: "List a Kanban board's cards by column (todo, in_progress, review, done) with their workspace, session, whether they wait on the user, the session's last message and errors",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listBoardCardsInput) (*sdkmcp.CallToolResult, any, error) {
		b, err := resolveBoard(in.BoardID, in.ProjectID)
		if err != nil {
			return nil, nil, err
		}
		var status protocol.WorkspaceBoardStatus
		if strings.TrimSpace(in.Status) != "" {
			if status, err = protocol.ParseBoardCardStatus(in.Status); err != nil {
				return nil, nil, err
			}
		}
		_, cards, err := bd.Cards(b.ID)
		if err != nil {
			return nil, nil, err
		}
		views := []boardCardView{}
		for _, card := range cards {
			if status == "" || card.Status == status {
				views = append(views, boardCardSummary(card))
			}
		}
		return jsonTextResult(map[string]any{"board": b, "cards": views}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "create_board_card",
		Description: "Add a card to the bottom of a Kanban board's To do column. Starting it (start_board_card, or the board's auto-run) gives it its own worktree workspace and session. For an issue the project already has a card for, that card is returned and none is added",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createBoardCardInput) (*sdkmcp.CallToolResult, any, error) {
		b, err := resolveBoard(in.BoardID, in.ProjectID)
		if err != nil {
			return nil, nil, err
		}
		mode, err := cardMode(in.Mode)
		if err != nil {
			return nil, nil, err
		}
		card := protocol.BoardCard{BoardID: b.ID, Title: in.Title, Prompt: in.Prompt, Provider: in.Provider, Model: in.Model, ModeID: mode}
		if in.Issue == 0 {
			card, err = bd.UpsertCard(card)
		} else {
			var issue protocol.ForgeIssue
			if issue, err = s.projectIssue(ctx, b.ProjectID, in.Issue); err == nil {
				card, err = bd.AddIssueCard(ctx, card, issue)
			}
		}
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(boardCardSummary(card)), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "update_board_card",
		Description: "Change a board card's title, prompt or session overrides; fields left out stay as they are",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in updateBoardCardInput) (*sdkmcp.CallToolResult, any, error) {
		card, err := bd.Card(in.CardID)
		if err != nil {
			return nil, nil, err
		}
		for dst, src := range map[*string]*string{&card.Title: in.Title, &card.Prompt: in.Prompt, &card.Provider: in.Provider, &card.Model: in.Model, &card.ModeID: in.Mode} {
			if src != nil {
				*dst = strings.TrimSpace(*src)
			}
		}
		if in.Mode != nil {
			if card.ModeID, err = cardMode(card.ModeID); err != nil {
				return nil, nil, err
			}
		}
		saved, err := bd.UpsertCard(card)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(boardCardSummary(saved)), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "move_board_card",
		Description: "Move a board card to another column or position. Moving it to review or done does not message its session; start_board_card starts a To do card",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in moveBoardCardInput) (*sdkmcp.CallToolResult, any, error) {
		status, err := protocol.ParseBoardCardStatus(in.Status)
		if err != nil {
			return nil, nil, err
		}
		saved, err := bd.MoveCard(protocol.BoardCardMoveRequest{CardID: in.CardID, Status: status, Order: in.Order})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(boardCardSummary(saved)), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "start_board_card",
		Description: "Start a To do board card: Kaji creates its own worktree workspace titled after the card and a session that runs the card's prompt with the card's (else the board's) provider. The card moves to review with the session's last message when the session finishes",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in startBoardCardInput) (*sdkmcp.CallToolResult, any, error) {
		card, err := bd.Card(in.CardID)
		if err != nil {
			return nil, nil, err
		}
		b, _, err := bd.Cards(card.BoardID)
		if err != nil {
			return nil, nil, err
		}
		// The card's session runs in the card's or board's mode, which a supervised client's ceiling pins, as create_session does.
		mode := protocol.BoardCardSessionConfig(b, card, "").Mode
		clamped, err := c.clampMode(mode)
		if err != nil {
			return nil, nil, err
		}
		start := protocol.BoardCardStartRequest{CardID: card.ID}
		if clamped != mode {
			start.Mode = clamped
		}
		saved, err := bd.StartCard(context.WithoutCancel(ctx), start)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(boardCardSummary(saved)), nil, nil
	})
}
