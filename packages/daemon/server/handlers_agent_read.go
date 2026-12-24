//go:build !js

package server

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireAgentReader gives read_agent its model: one-shot structured generations through the metadata generation path and its configured models, with the asking agent's own model tried first when it is one of the candidates. Config and provider reloads apply to the next read.
func (d *Daemon) wireAgentReader() {
	d.agents.SetAgentReader(func(ctx context.Context, req agent.AgentReadModelRequest) (agent.AgentReadReply, error) {
		var current *metadata.Candidate
		if req.Provider != "" {
			current = &metadata.Candidate{Provider: req.Provider, Model: req.Model}
		}
		src := d.providers
		candidates := preferCandidate(metadata.ResolveCandidates(src.Snapshots(ctx), d.cfgMgr.Config().MetadataGeneration, current), current)
		return metadata.GenerateWithFallback(ctx, src, req.Cwd, req.Prompt, agent.AgentReadSchema, agent.ValidateAgentReadReply, candidates, metadata.DefaultTimeout)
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

// handleAgentReadRPC serves read_agent, get_agent_activity and what an agent was told at its start for clients and connected hosts. Only owner sessions may name an agent on another host, since the read travels over this daemon's host link with the owner's credentials there.
func (d *Daemon) handleAgentReadRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgAgentReadReq:
		var req protocol.AgentReadRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentReadResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.agents.ReadAgent(ctx, req, client.permissions().isOwner())
		d.sendSessionReply(client, protocol.MsgAgentReadResp, sm.RequestID, res, err)
	case protocol.MsgAgentActivityReq:
		var req protocol.AgentActivityRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentActivityResp, sm.RequestID, nil, err)
			return true
		}
		act, err := d.agents.ReadActivity(ctx, req, client.permissions().isOwner())
		d.sendSessionReply(client, protocol.MsgAgentActivityResp, sm.RequestID, act, err)
	case protocol.MsgAgentBriefReq:
		var req protocol.AgentBriefRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentBriefResp, sm.RequestID, nil, err)
			return true
		}
		brief, err := d.agents.Brief(req.AgentID)
		d.sendSessionReply(client, protocol.MsgAgentBriefResp, sm.RequestID, brief, err)
	default:
		return false
	}
	return true
}
