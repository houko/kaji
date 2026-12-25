//go:build !js

package server

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/power"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Lease key prefixes of the work that keeps the host awake in agent mode.
const (
	awakeLeaseAgent       = "agent:"
	awakeLeaseScheduleRun = "schedule-run:"
	awakeLeaseWorkflowRun = "workflow-run:"
)

// newKeepAwake creates the host sleep assertion holder, whose changes go to every client. It starts off, so a daemon that fails to start before Close holds nothing; wireKeepAwake applies the configured mode.
func (d *Daemon) newKeepAwake() *power.Holder {
	return power.NewHolder(protocol.KeepAwakeOff, func(st protocol.KeepAwakeStatus) {
		d.logger().Info("keep awake changed", "mode", string(st.Mode), "active", st.Active, "error", st.Error)
		d.broadcastSessionEvent(protocol.MsgKeepAwakeChanged, st)
	})
}

// wireKeepAwake feeds the holder the agents that are working and the schedule runs in flight, then applies the configured mode; workflow runs report through the workflow update callback.
func (d *Daemon) wireKeepAwake() {
	var mu sync.Mutex
	setAgent := func(snap protocol.AgentSnapshot) {
		// An older snapshot can arrive last, as in wireUpdateGate; the agent's current one decides.
		mu.Lock()
		defer mu.Unlock()
		now, _ := d.agents.Get(snap.ID)
		d.awake.Set(awakeLeaseAgent+snap.ID, protocol.AgentHasOwnWork(now))
	}
	d.unsubAwake = d.agents.Subscribe("keep-awake", agent.Listener{
		OnAgentUpdate: setAgent,
		OnDeleted:     func(agentID string) { d.awake.Set(awakeLeaseAgent+agentID, false) },
	})
	for _, snap := range d.agents.List("", false) {
		setAgent(snap)
	}
	d.schedules.SetRunActivity(func(runID string, active bool) {
		d.awake.Set(awakeLeaseScheduleRun+runID, active)
		d.busyChanged()
	})
	d.awake.SetMode(d.cfgMgr.Config().KeepAwakeMode())
}

// keepAwakeWorkflowRun holds the host awake while a workflow run executes; a run waiting at a gate waits for a person, not for the machine.
func (d *Daemon) keepAwakeWorkflowRun(run protocol.WorkflowRun) {
	d.awake.Set(awakeLeaseWorkflowRun+run.ID, run.Status == "running")
}

// handleKeepAwakeRPC serves the keep-awake get and set requests.
func (d *Daemon) handleKeepAwakeRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgKeepAwakeGetReq:
		d.sendSessionReply(client, protocol.MsgKeepAwakeGetResp, sm.RequestID, d.awake.Status(), nil)
		return true
	case protocol.MsgKeepAwakeSetReq:
		var req protocol.KeepAwakeSetRequest
		_ = json.Unmarshal(sm.Data, &req)
		mode, ok := protocol.ParseKeepAwakeMode(string(req.Mode))
		if !ok {
			d.sendSessionReply(client, protocol.MsgKeepAwakeSetResp, sm.RequestID, nil, fmt.Errorf("unknown keep-awake mode %q (want off, on or agent)", req.Mode))
			return true
		}
		_, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.KeepAwake = mode })
		if err == nil {
			d.awake.SetMode(mode)
		}
		d.sendSessionReply(client, protocol.MsgKeepAwakeSetResp, sm.RequestID, d.awake.Status(), err)
		return true
	}
	return false
}

func (d *Daemon) diagKeepAwakeSection() string {
	st := d.awake.Status()
	rows := [][2]string{
		{"Mode", string(st.Mode)},
		{"Active", fmt.Sprint(st.Active)},
		{"Supported", fmt.Sprint(st.Supported)},
		{"Leases", fmt.Sprint(d.awake.Leases())},
		{"On battery or low power", fmt.Sprint(power.Constrained())},
	}
	if st.Error != "" {
		rows = append(rows, [2]string{"Error", st.Error})
	}
	return formatDiagSection("Keep awake", rows)
}
