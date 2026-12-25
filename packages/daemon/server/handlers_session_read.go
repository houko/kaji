//go:build !js

package server

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireSessionReader gives read_session its model: one-shot structured generations through the metadata generation path and its configured models, with the asking session's own model tried first when it is one of the candidates. Config and provider reloads apply to the next read.
func (d *Daemon) wireSessionReader() {
	d.sessions.SetSessionReader(func(ctx context.Context, req session.SessionReadModelRequest) (session.SessionReadReply, error) {
		var current *metadata.Candidate
		if req.Provider != "" {
			current = &metadata.Candidate{Provider: req.Provider, Model: req.Model}
		}
		src := d.providers
		candidates := preferCandidate(metadata.ResolveCandidates(src.Snapshots(ctx), d.cfgMgr.Config().MetadataGeneration, current), current)
		return metadata.GenerateWithFallback(ctx, src, req.Cwd, req.Prompt, session.SessionReadSchema, session.ValidateSessionReadReply, candidates, metadata.DefaultTimeout)
	})
}

// preferCandidate moves the candidate matching current (by provider, and by model when current names one) to the front, leaving the list alone when current is not among them.
func preferCandidate(candidates []metadata.Candidate, current *metadata.Candidate) []metadata.Candidate {
	if current == nil {
		return candidates
	}
	i := slices.IndexFunc(candidates, func(c metadata.Candidate) bool {
		return c.Provider == current.Provider && (current.Model == "" || c.Model == current.Model)
	})
	if i <= 0 {
		return candidates
	}
	out := append([]metadata.Candidate{candidates[i]}, candidates[:i]...)
	return append(out, candidates[i+1:]...)
}

// handleSessionReadRPC serves read_session, get_session_activity and what a session was told at its start for clients and connected hosts. Only owner sessions may name a session on another host, since the read travels over this daemon's host link with the owner's credentials there.
func (d *Daemon) handleSessionReadRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSessionReadReq:
		var req protocol.SessionReadRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionReadResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.sessions.ReadSession(ctx, req, client.permissions().isOwner())
		d.sendSessionReply(client, protocol.MsgSessionReadResp, sm.RequestID, res, err)
	case protocol.MsgSessionActivityReq:
		var req protocol.SessionActivityRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionActivityResp, sm.RequestID, nil, err)
			return true
		}
		act, err := d.sessions.ReadActivity(ctx, req, client.permissions().isOwner())
		d.sendSessionReply(client, protocol.MsgSessionActivityResp, sm.RequestID, act, err)
	case protocol.MsgSessionBriefReq:
		var req protocol.SessionBriefRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionBriefResp, sm.RequestID, nil, err)
			return true
		}
		brief, err := d.sessions.Brief(req.SessionID)
		d.sendSessionReply(client, protocol.MsgSessionBriefResp, sm.RequestID, brief, err)
	default:
		return false
	}
	return true
}
