//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/daemon/review"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleReviewRPC serves the review session: start or join a review, list a workspace's reviews and checks, send a finished review's findings to the reviewed session and dismiss its card.
func (d *Daemon) handleReviewRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgReviewRunReq:
		var req protocol.ReviewRunRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgReviewRunResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.reviews.Request(ctx, req, review.RequestOptions{})
		d.sendSessionReply(client, protocol.MsgReviewRunResp, sm.RequestID, resp, err)
	case protocol.MsgReviewListReq:
		var req protocol.ReviewListRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgReviewListResp, sm.RequestID, nil, err)
			return true
		}
		runs, err := d.reviews.List(req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgReviewListResp, sm.RequestID, protocol.ReviewListResponse{Runs: runs}, err)
	case protocol.MsgReviewChecksReq:
		var req protocol.ReviewChecksRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgReviewChecksResp, sm.RequestID, nil, err)
			return true
		}
		checks, repoErr, err := d.reviews.Checks(req.WorkspaceID)
		resp := protocol.ReviewChecksResponse{Checks: checks}
		if repoErr != nil {
			resp.RepoError = repoErr.Error()
		}
		d.sendSessionReply(client, protocol.MsgReviewChecksResp, sm.RequestID, resp, err)
	case protocol.MsgReviewSendReq:
		var req protocol.ReviewRunTarget
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgReviewSendResp, sm.RequestID, nil, err)
			return true
		}
		run, err := d.reviews.Send(ctx, req.ReviewID)
		d.sendSessionReply(client, protocol.MsgReviewSendResp, sm.RequestID, run, err)
	case protocol.MsgReviewAckReq:
		var req protocol.ReviewRunTarget
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgReviewAckResp, sm.RequestID, nil, err)
			return true
		}
		run, err := d.reviews.Acknowledge(req.ReviewID)
		d.sendSessionReply(client, protocol.MsgReviewAckResp, sm.RequestID, run, err)
	default:
		return false
	}
	return true
}

// reviewHost is the daemon side of the review runner: notes go through the same store, anchoring and push as the diff pane's.
type reviewHost struct{ d *Daemon }

var _ review.Host = reviewHost{}

func (h reviewHost) ListReviewNotes(workspaceID string) ([]protocol.ReviewNote, error) {
	update, err := h.d.listReviewNotes(workspaceID)
	return update.Notes, err
}

func (h reviewHost) SaveSessionReviewNotes(workspaceID string, notes []protocol.ReviewNote) error {
	update, err := h.d.saveReviewNotes(protocol.ReviewNoteUpsertRequest{WorkspaceID: workspaceID, Notes: notes}, true)
	if err != nil {
		return err
	}
	h.d.broadcastSessionEvent(protocol.MsgReviewNotesEvent, update)
	return nil
}

func (h reviewHost) MarkReviewNotesSent(workspaceID string, ids []string) error {
	update, err := h.d.markReviewNotesSent(workspaceID, ids)
	if err != nil {
		return err
	}
	h.d.broadcastSessionEvent(protocol.MsgReviewNotesEvent, update)
	return nil
}

func (h reviewHost) ProviderModes(ctx context.Context, provider string) []protocol.SessionMode {
	p, ok := h.d.providers.Get(provider)
	if !ok {
		return nil
	}
	return p.Snapshot(ctx).Modes
}

func (h reviewHost) ReviewUpdated(run protocol.ReviewRun) {
	h.d.broadcastSessionEvent(protocol.MsgReviewUpdatedEvent, run)
}
