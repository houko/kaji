//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleForgeSessionRPC serves forge-neutral RPCs: forge detection, issue/change-request search and lookup for composer attachments, auto-merge, review thread replies and resolution, review submission, and the change requests linked to sessions.
func (d *Daemon) handleForgeSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgForgeInfoReq:
		var req protocol.ForgeInfoRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgForgeInfoResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgForgeInfoResp, sm.RequestID, d.git.ForgeInfo(ctx, req.Cwd), nil)
		return true

	case protocol.MsgForgeAccountsReq:
		accounts, err := d.git.GitHubAccounts(ctx)
		d.sendSessionReply(client, protocol.MsgForgeAccountsResp, sm.RequestID, accounts, err)
		return true

	case protocol.MsgForgeSearchReq:
		var req protocol.ForgeSearchRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgForgeSearchResp, sm.RequestID, nil, err)
			return true
		}
		items, err := d.git.SearchForgeItems(ctx, req)
		d.sendSessionReply(client, protocol.MsgForgeSearchResp, sm.RequestID, items, err)
		return true

	case protocol.MsgForgeItemReq:
		var req protocol.ForgeItemRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgForgeItemResp, sm.RequestID, nil, err)
			return true
		}
		// git would only say that it finds no forge.
		if err := requireDirectory(req.Cwd); err != nil {
			d.sendSessionReply(client, protocol.MsgForgeItemResp, sm.RequestID, nil, err)
			return true
		}
		item, err := d.git.GetForgeItem(ctx, req)
		d.sendSessionReply(client, protocol.MsgForgeItemResp, sm.RequestID, item, err)
		return true

	case protocol.MsgForgeAutoMergeReq:
		var req protocol.ForgeAutoMergeRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgForgeAutoMergeResp, sm.RequestID, nil, err)
			return true
		}
		err := d.git.SetChangeRequestAutoMerge(ctx, req.Cwd, req.Number, req.Method, req.Enabled)
		d.sendSessionReply(client, protocol.MsgForgeAutoMergeResp, sm.RequestID, map[string]bool{"enabled": err == nil && req.Enabled}, err)
		return true

	case protocol.MsgForgePRThreadReplyReq:
		var req protocol.ForgePRThreadReplyRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgForgePRThreadReplyResp, sm.RequestID, nil, err)
			return true
		}
		err := d.git.ReplyToChangeRequestThread(ctx, req)
		d.sendSessionReply(client, protocol.MsgForgePRThreadReplyResp, sm.RequestID, map[string]bool{"ok": err == nil}, err)
		return true

	case protocol.MsgForgePRThreadResolveReq:
		var req protocol.ForgePRThreadResolveRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgForgePRThreadResolveResp, sm.RequestID, nil, err)
			return true
		}
		err := d.git.SetChangeRequestThreadResolved(ctx, req)
		d.sendSessionReply(client, protocol.MsgForgePRThreadResolveResp, sm.RequestID, map[string]bool{"resolved": err == nil && req.Resolved}, err)
		return true

	case protocol.MsgForgePRReviewSubmitReq:
		var req protocol.ForgePRReviewRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgForgePRReviewSubmitResp, sm.RequestID, nil, err)
			return true
		}
		err := d.git.SubmitChangeRequestReview(ctx, req)
		d.sendSessionReply(client, protocol.MsgForgePRReviewSubmitResp, sm.RequestID, map[string]bool{"ok": err == nil}, err)
		return true

	case protocol.MsgSessionPRRefListReq:
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		if d.cr == nil {
			d.sendSessionReply(client, protocol.MsgSessionPRRefListResp, sm.RequestID, nil, errors.New("change request tracking is unavailable"))
			return true
		}
		refs, err := d.cr.listSessionPRRefs(req.SessionID)
		d.sendSessionReply(client, protocol.MsgSessionPRRefListResp, sm.RequestID, refs, err)
		return true
	}
	return false
}
