//go:build !js

package server

import (
	"context"
	"encoding/json"
	"log"

	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/agent/locks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (d *Daemon) newLockTable() *locks.Table {
	t := locks.New(locks.Deps{
		Load:     d.store.ListAgentLocks,
		Save:     d.store.SaveAgentLock,
		Delete:   d.store.DeleteAgentLock,
		Agent:    d.agents.Get,
		Deliver:  d.agents.NotifyLock,
		RepoRoot: d.git.MainRepoRoot,
		Logf:     log.Printf,
	})
	d.agents.SetLockWaits(func(agentID string) bool {
		_, waits := t.Waiting(agentID)
		return waits
	})
	return t
}

// startLocks restores the saved locks and follows the agents that hold them.
func (d *Daemon) startLocks() {
	d.agents.Subscribe("agent-locks", agent.Listener{
		OnAgentUpdate: d.locks.AgentUpdated,
		OnDeleted:     d.locks.Drop,
	})
	if err := d.locks.Start(); err != nil {
		log.Printf("agent locks could not recover: %v", err)
	}
}

// handleLockSessionRPC implements the agent lock RPCs.
func (d *Daemon) handleLockSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	var req protocol.AgentLockRequest
	switch sm.Type {
	case protocol.MsgAgentLockListReq:
		d.sendSessionReply(client, protocol.MsgAgentLockListResp, sm.RequestID, d.locks.List(), nil)
	case protocol.MsgAgentLockAcquireReq:
		err := json.Unmarshal(sm.Data, &req)
		var res protocol.AgentLockAcquireResult
		if err == nil {
			res, err = d.locks.Acquire(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgAgentLockAcquireResp, sm.RequestID, res, err)
	case protocol.MsgAgentLockReleaseReq:
		// A request that does not parse must not pass for the user's release, which names no agent.
		err := json.Unmarshal(sm.Data, &req)
		var res protocol.AgentLockReleaseResult
		if err == nil {
			res, err = d.locks.Release(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgAgentLockReleaseResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}
