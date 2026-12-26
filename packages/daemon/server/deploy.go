//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleDeployRPC serves the deploy.* requests.
func (d *Daemon) handleDeployRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgDeployProjectReq:
		deployReply(d, client, sm, protocol.MsgDeployProjectResp, func(req protocol.DeployProjectRequest) (protocol.DeployProject, error) {
			return d.deploys.Project(req.WorkspaceID)
		})
	case protocol.MsgDeployStatusReq:
		deployReply(d, client, sm, protocol.MsgDeployStatusResp, func(req protocol.DeployTargetRequest) (protocol.DeployStatus, error) {
			return d.deploys.Status(ctx, req)
		})
	case protocol.MsgDeployReleasesReq:
		deployReply(d, client, sm, protocol.MsgDeployReleasesResp, func(req protocol.DeployTargetRequest) (protocol.DeployReleases, error) {
			return d.deploys.Releases(ctx, req)
		})
	case protocol.MsgDeployPlanReq:
		deployReply(d, client, sm, protocol.MsgDeployPlanResp, func(req protocol.DeployPlanRequest) (protocol.DeployPlan, error) {
			return d.deploys.Plan(ctx, req)
		})
	case protocol.MsgDeployApplyReq:
		deployReply(d, client, sm, protocol.MsgDeployApplyResp, func(req protocol.DeployApplyRequest) (protocol.DeployPart, error) {
			return d.deploys.Apply(ctx, req)
		})
	case protocol.MsgDeployLogsReq:
		deployReply(d, client, sm, protocol.MsgDeployLogsResp, func(req protocol.DeployLogsRequest) (protocol.DeployPart, error) {
			return d.deploys.Logs(ctx, req)
		})
	case protocol.MsgDeployReadReq:
		deployReply(d, client, sm, protocol.MsgDeployReadResp, func(req protocol.DeployRunID) (protocol.DeployPart, error) {
			return d.deploys.Read(ctx, req)
		})
	case protocol.MsgDeployCancelReq:
		deployReply(d, client, sm, protocol.MsgDeployCancelResp, func(req protocol.DeployRunID) (struct{}, error) {
			d.deploys.Cancel(req.RunID)
			return struct{}{}, nil
		})
	case protocol.MsgDeployAppliesReq:
		deployReply(d, client, sm, protocol.MsgDeployAppliesResp, func(req protocol.DeployProjectRequest) (protocol.DeployApplies, error) {
			return d.deploys.Applies(req.WorkspaceID), nil
		})
	case protocol.MsgDeployFollowReq:
		deployReply(d, client, sm, protocol.MsgDeployFollowResp, func(req protocol.DeployFollowRequest) (protocol.DeployPart, error) {
			return d.deploys.Follow(ctx, req)
		})
	default:
		return false
	}
	return true
}

// deployReply decodes a request, has it served and sends the answer.
func deployReply[Req, Resp any](d *Daemon, client *wsClient, sm protocol.SessionMessage, respType string, serve func(Req) (Resp, error)) {
	var req Req
	var resp Resp
	err := json.Unmarshal(sm.Data, &req)
	if err == nil {
		resp, err = serve(req)
	}
	d.sendSessionReply(client, respType, sm.RequestID, resp, err)
}
