//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// clusterStatus lists the daemons behind this daemon's address, or this one alone without a balancer.
func (d *Daemon) clusterStatus() protocol.ClusterStatus {
	st := protocol.ClusterStatus{Members: []protocol.ClusterMember{{PID: os.Getpid(), Version: Version, State: protocol.ClusterActive}}}
	if d.opts.ClusterStatus != nil {
		st = d.opts.ClusterStatus()
	}
	for i := range st.Members {
		m := &st.Members[i]
		if m.PID != os.Getpid() {
			continue
		}
		m.StartedAt = d.startedAt
		m.RunningSessions = d.runningSessionCount()
		m.Terminals = len(d.terminals.List(""))
		// A balancer counts the workers it routes to this daemon.
		if d.opts.ClusterStatus == nil && d.agentWorkers != nil {
			m.Workers = d.agentWorkers.Count()
		}
		if d.opts.ClusterStatus == nil && d.terminals.SurvivesRestart() {
			m.Workers += m.Terminals
		}
		m.Scripts = 0
		for _, s := range d.scripts.Own() {
			if s.Status.Running {
				m.Scripts++
			}
		}
	}
	return st
}

// handleClusterRPC serves daemon.cluster.*.
func (d *Daemon) handleClusterRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgClusterStatusReq:
		// It asks other processes, so it runs off the client's read loop.
		go func() {
			d.sendSessionReply(client, protocol.MsgClusterStatusResp, sm.RequestID, d.clusterStatus(), nil)
		}()
		return true
	case protocol.MsgClusterActionReq:
		var req protocol.ClusterActionRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil && d.opts.ClusterAction == nil {
			err = errors.New("this daemon does not run behind a balancer")
			if d.opts.DesktopManaged {
				err = errors.New("the desktop app manages and updates this daemon")
			}
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgClusterActionResp, sm.RequestID, nil, err)
			return true
		}
		d.logger().Info("cluster action requested", "action", req.Action, "pid", req.PID)
		go func() {
			d.sendSessionReply(client, protocol.MsgClusterActionResp, sm.RequestID, struct{}{}, d.opts.ClusterAction(req))
		}()
		return true
	}
	return false
}
