//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm/kaji/pkg/protocol"
)

// handleForgeSessionRPC serves forge-neutral RPCs: forge detection, issue/change-request search and lookup for composer attachments, and auto-merge.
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
	}
	return false
}
