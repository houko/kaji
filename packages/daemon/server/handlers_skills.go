//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleSkillsSessionRPC serves the bundled orchestration skill installer (Paseo's agent.skills.* RPCs) and the skills from repositories.
func (d *Daemon) handleSkillsSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgAgentSkillsStatusReq:
		snap, err := d.skills.Status()
		d.sendSessionReply(client, protocol.MsgAgentSkillsStatusResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgAgentSkillsSaveReq:
		var req protocol.AgentSkillsSaveRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentSkillsSaveResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.skills.Save(req)
		d.sendSessionReply(client, protocol.MsgAgentSkillsSaveResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgAgentSkillsReconcileReq:
		snap, err := d.skills.Reconcile()
		d.sendSessionReply(client, protocol.MsgAgentSkillsReconcileResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgAgentSkillsUninstallReq:
		snap, err := d.skills.Uninstall()
		d.sendSessionReply(client, protocol.MsgAgentSkillsUninstallResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgRepositorySkillListReq:
		list, err := d.skills.RepositorySkills()
		d.sendSessionReply(client, protocol.MsgRepositorySkillListResp, sm.RequestID, protocol.RepositorySkillsResponse{Skills: list}, err)
		return true

	case protocol.MsgRepositorySkillReviewReq:
		var req protocol.RepositorySkillReviewRequest
		var res protocol.RepositorySkillReview
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res, err = d.skills.ReviewRepository(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgRepositorySkillReviewResp, sm.RequestID, res, err)
		return true

	case protocol.MsgRepositorySkillAddReq:
		var req protocol.RepositorySkillAddRequest
		var res protocol.RepositorySkillsResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res.Skills, err = d.skills.AddFromRepository(ctx, req)
		}
		if err == nil {
			d.logger().Info("skills installed from a repository", "repository", req.Repository, "commit", req.Commit, "paths", req.Paths)
		}
		d.sendSessionReply(client, protocol.MsgRepositorySkillAddResp, sm.RequestID, res, err)
		return true

	case protocol.MsgRepositorySkillRemoveReq:
		var req protocol.RepositorySkillRemoveRequest
		var res protocol.RepositorySkillsResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res.Skills, err = d.skills.RemoveRepositorySkill(req.Name)
		}
		d.sendSessionReply(client, protocol.MsgRepositorySkillRemoveResp, sm.RequestID, res, err)
		return true
	}
	return false
}
