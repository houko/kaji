//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// workerUpdates remembers what clients were last told about each agent's worker, so they only hear about changes.
type workerUpdates struct {
	mu   sync.Mutex
	sent map[string]protocol.AgentWorkerStatus
}

// agentWorkerStatus describes the process that runs the agent's sessions. A worker this daemon knows is attached to it, as nobody else can reach that worker.
func (d *Daemon) agentWorkerStatus(agentID string) protocol.AgentWorkerStatus {
	st := protocol.AgentWorkerStatus{AgentID: agentID}
	if d.agentWorkers == nil {
		return st
	}
	w, ok := d.agentWorkers.Status(agentID)
	if !ok {
		return st
	}
	w.DaemonPID, w.DaemonVersion = os.Getpid(), Version
	if snap, ok := d.agents.Get(agentID); ok && w.TurnID != "" && snap.ActiveTurnID == w.TurnID {
		w.TurnStartedAt = snap.TurnStartedAt
	}
	st.Worker = &w
	return st
}

// watchAgentWorkers tells clients when an agent's worker starts, ends or does something else.
func (d *Daemon) watchAgentWorkers() {
	if d.agentWorkers == nil {
		return
	}
	d.workerUpdates.sent = make(map[string]protocol.AgentWorkerStatus)
	// The agent may be locked where the worker changed, so the status is read elsewhere. The lock keeps the updates in the order in which they were read.
	d.agentWorkers.OnChange(func(agentID string) {
		go func() {
			u := &d.workerUpdates
			u.mu.Lock()
			defer u.mu.Unlock()
			st := d.agentWorkerStatus(agentID)
			if reflect.DeepEqual(u.sent[agentID], st) {
				return
			}
			if st.Worker == nil {
				delete(u.sent, agentID)
			} else {
				u.sent[agentID] = st
			}
			d.broadcastSessionEvent(protocol.MsgAgentWorkerEvent, st)
		}()
	})
}

// handleAgentWorkerRPC serves agent.worker.get.
func (d *Daemon) handleAgentWorkerRPC(client *wsClient, sm protocol.SessionMessage) bool {
	if sm.Type != protocol.MsgAgentWorkerReq {
		return false
	}
	var req protocol.AgentWorkerRequest
	err := json.Unmarshal(sm.Data, &req)
	if _, ok := d.agents.Get(req.AgentID); err == nil && !ok {
		err = errors.New("agent not found")
	}
	d.sendSessionReply(client, protocol.MsgAgentWorkerResp, sm.RequestID, d.agentWorkerStatus(req.AgentID), err)
	return true
}
