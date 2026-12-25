//go:build !js

package server

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/yldm-ai/kaji/packages/daemon/boards"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleBoardsRPC serves the Kanban boards that dispatch work: boards and their cards, starting a card in its own workspace and session, sending it back, accepting it and auto-run. Every change reaches all clients as a board.changed event.
func (d *Daemon) handleBoardsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	var respType string
	var run func() (any, error)
	decode := func(v any) error { return json.Unmarshal(sm.Data, v) }
	switch sm.Type {
	case protocol.MsgBoardListReq:
		respType = protocol.MsgBoardListResp
		run = func() (any, error) {
			var req protocol.BoardListRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			list, err := d.boards.ListBoards(req.ProjectID)
			return protocol.BoardListResponse{Boards: list}, err
		}
	case protocol.MsgBoardUpsertReq:
		respType = protocol.MsgBoardUpsertResp
		run = func() (any, error) {
			var req protocol.BoardUpsertRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.boards.UpsertBoard(req.Board)
		}
	case protocol.MsgBoardDeleteReq:
		respType = protocol.MsgBoardDeleteResp
		run = func() (any, error) {
			var req protocol.BoardDeleteRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, d.boards.DeleteBoard(req.BoardID)
		}
	case protocol.MsgBoardCardListReq:
		respType = protocol.MsgBoardCardListResp
		run = func() (any, error) {
			var req protocol.BoardCardListRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			b, cards, err := d.boards.Cards(req.BoardID)
			return protocol.BoardCardListResponse{Board: b, Cards: cards}, err
		}
	case protocol.MsgBoardCardUpsertReq:
		respType = protocol.MsgBoardCardUpsertResp
		run = func() (any, error) {
			var req protocol.BoardCardUpsertRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.boards.UpsertCard(req.Card)
		}
	case protocol.MsgBoardCardDeleteReq:
		respType = protocol.MsgBoardCardDeleteResp
		run = func() (any, error) {
			var req protocol.BoardCardDeleteRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, d.boards.DeleteCard(req.CardID)
		}
	case protocol.MsgBoardCardMoveReq:
		respType = protocol.MsgBoardCardMoveResp
		run = func() (any, error) {
			var req protocol.BoardCardMoveRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.boards.MoveCard(req)
		}
	case protocol.MsgBoardCardStartReq:
		respType = protocol.MsgBoardCardStartResp
		run = func() (any, error) {
			var req protocol.BoardCardStartRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.boards.StartCard(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBoardCardSendBackReq:
		respType = protocol.MsgBoardCardSendBackResp
		run = func() (any, error) {
			var req protocol.BoardCardSendBackRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.boards.SendBack(req)
		}
	case protocol.MsgBoardCardAcceptReq:
		respType = protocol.MsgBoardCardAcceptResp
		run = func() (any, error) {
			var req protocol.BoardCardAcceptRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.boards.Accept(req)
		}
	case protocol.MsgBoardAutoRunSetReq:
		respType = protocol.MsgBoardAutoRunSetResp
		run = func() (any, error) {
			var req protocol.BoardAutoRunSetRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.boards.SetAutoRun(req)
		}
	default:
		return false
	}
	out, err := run()
	if err != nil {
		d.sendSessionReply(client, respType, sm.RequestID, nil, err)
		return true
	}
	d.sendSessionReply(client, respType, sm.RequestID, out, nil)
	return true
}

// newBoardDispatcher builds the board dispatcher on the daemon's store and subsystems; Start in Daemon.Start runs its auto-run.
func (d *Daemon) newBoardDispatcher() *boards.Dispatcher {
	return boards.New(d.store, boardOps{d: d})
}

// boardOps adapts the daemon to the board dispatcher.
type boardOps struct{ d *Daemon }

var _ boards.Ops = boardOps{}

func (o boardOps) ProjectExists(projectID string) bool {
	_, ok, err := o.d.store.GetProject(projectID)
	return err == nil && ok
}

// StartWorkspace creates the card's workspace the way workspace.create does, as a worktree of the board's project when it is a git repository, then its session with the card's prompt and attachments. A workspace whose session cannot start is archived again, keeping its worktree.
func (o boardOps) StartWorkspace(ctx context.Context, b protocol.Board, c protocol.BoardCard) error {
	proj, ok, err := o.d.store.GetProject(b.ProjectID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("project %q not found", b.ProjectID)
	}
	ws, err := o.d.provisionWorkspace(ctx, protocol.CreateWorkspaceRequest{
		ProjectID:      proj.ID,
		Cwd:            proj.Path,
		Title:          c.Title,
		CreateWorktree: proj.IsGitRepo,
		BaseBranch:     b.BaseBranch,
	}, c.WorkspaceID)
	if err != nil {
		return err
	}
	ws.BoardCardID, ws.BoardStatus = c.ID, protocol.BoardInProgress
	if saved, err := o.d.store.SaveWorkspace(ws); err == nil {
		ws = saved
		o.d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	}
	cfg := protocol.BoardCardSessionConfig(b, c, o.DefaultProvider())
	if _, err := o.d.sessions.Create(protocol.CreateSessionRequest{
		SessionID:   c.SessionID,
		WorkspaceID: ws.ID,
		Cwd:         ws.Cwd,
		Config:      cfg,
		Prompt:      protocol.BoardCardRunPrompt(c),
		Attachments: c.Attachments,
	}); err != nil {
		if _, aerr := o.d.archiveWorkspace(ws, false, false); aerr != nil {
			o.d.logger().Warn("archive card workspace after failed start", "workspace", ws.ID, "err", aerr)
		}
		return err
	}
	return nil
}

func (o boardOps) Session(sessionID string) (protocol.SessionSnapshot, bool) {
	return o.d.sessions.Get(sessionID)
}

func (o boardOps) SendMessage(sessionID, text string, attachments []protocol.SessionAttachment) error {
	_, err := o.d.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text, Attachments: attachments})
	return err
}

func (o boardOps) LastReply(sessionID string) string {
	return o.d.sessions.LastReply(sessionID)
}

func (o boardOps) ArchiveWorkspace(workspaceID string) error {
	ws, ok, err := o.d.store.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}
	if !ok || ws.Archived {
		return nil
	}
	_, err = o.d.archiveWorkspace(ws, false, false)
	return err
}

func (o boardOps) MirrorWorkspaceStatus(workspaceID, cardID string, status protocol.WorkspaceBoardStatus) {
	saved, ok, err := o.d.store.UpdateWorkspace(workspaceID, func(ws *protocol.Workspace) bool {
		if ws.BoardCardID != cardID || ws.BoardStatus == status {
			return false
		}
		ws.BoardStatus = status
		return true
	})
	if err == nil && ok {
		o.d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	}
}

func (o boardOps) DefaultProvider() string { return o.d.cfgMgr.Config().DefaultProvider }

func (o boardOps) ProviderModes(providerID string) []protocol.SessionMode {
	p, ok := o.d.providers.Get(providerID)
	if !ok {
		return nil
	}
	return p.Snapshot(context.Background()).Modes
}

func (o boardOps) ScheduleCapReached() bool {
	rt := o.d.schedules.Runtime()
	return rt.MaxConcurrentRuns > 0 && rt.SlotsInUse >= rt.MaxConcurrentRuns
}

func (o boardOps) Changed(ev protocol.BoardChanged) {
	o.d.broadcastSessionEvent(protocol.MsgBoardChangedEvent, ev)
}
