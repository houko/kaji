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

// sessionWorkerStatus describes the process that runs the session's sessions. A worker this daemon knows is attached to it, as nobody else can reach that worker.
func (d *Daemon) sessionWorkerStatus(sessionID string) protocol.AgentWorkerStatus {
	st := protocol.AgentWorkerStatus{SessionID: sessionID}
	if d.agentWorkers == nil {
		return st
	}
	w, ok := d.agentWorkers.Status(sessionID)
	if !ok {
		return st
	}
	w.DaemonPID, w.DaemonVersion = os.Getpid(), Version
	if snap, ok := d.sessions.Get(sessionID); ok && w.TurnID != "" && snap.ActiveTurnID == w.TurnID {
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
	// The session may be locked where the worker changed, so the status is read elsewhere. The lock keeps the updates in the order in which they were read.
	d.agentWorkers.OnChange(func(sessionID string) {
		go func() {
			u := &d.workerUpdates
			u.mu.Lock()
			defer u.mu.Unlock()
			st := d.sessionWorkerStatus(sessionID)
			if reflect.DeepEqual(u.sent[sessionID], st) {
				return
			}
			if st.Worker == nil {
				delete(u.sent, sessionID)
			} else {
				u.sent[sessionID] = st
			}
			d.broadcastSessionEvent(protocol.MsgAgentWorkerEvent, st)
		}()
	})
}

// handleAgentWorkerRPC serves session.worker.get.
func (d *Daemon) handleAgentWorkerRPC(client *wsClient, sm protocol.SessionMessage) bool {
	if sm.Type != protocol.MsgAgentWorkerReq {
		return false
	}
	var req protocol.AgentWorkerRequest
	err := json.Unmarshal(sm.Data, &req)
	if _, ok := d.sessions.Get(req.SessionID); err == nil && !ok {
		err = errors.New("session not found")
	}
	d.sendSessionReply(client, protocol.MsgAgentWorkerResp, sm.RequestID, d.sessionWorkerStatus(req.SessionID), err)
	return true
}
