//go:build !js

package server

import (
	"context"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// fleetMaxAge is how long an answer serves everyone who asks, so that open pages do not add up to load on the hosts.
	fleetMaxAge = 2 * time.Second
	// fleetTimeout bounds what one host may take to answer.
	fleetTimeout = 4 * time.Second
)

// fleetState keeps the last FleetStatus.
type fleetState struct {
	mu   sync.Mutex
	last protocol.FleetStatus
}

// fleetHostStatus is daemon.status with the part a balancer adds.
type fleetHostStatus struct {
	protocol.DaemonStatus
	Cluster *protocol.ClusterStatus `json:"cluster"`
}

// fleetStatus lists this daemon and every connected host.
func (d *Daemon) fleetStatus() protocol.FleetStatus {
	d.fleet.mu.Lock()
	defer d.fleet.mu.Unlock()
	if time.Since(d.fleet.last.CollectedAt) < fleetMaxAge {
		return d.fleet.last
	}
	known := map[string]protocol.ConnectedHost{}
	if hosts, err := d.listHosts(); err == nil {
		for _, h := range hosts {
			known[h.ID] = h
		}
	}
	// The answer is for everyone who waits, so it does not end with the request that asked first. The placer bounds its own questions.
	placed := d.conn.placer.Status(context.Background()).Hosts
	ctx, cancel := context.WithTimeout(context.Background(), fleetTimeout)
	defer cancel()
	st := protocol.FleetStatus{Nodes: make([]protocol.FleetNode, len(placed))}
	var wg sync.WaitGroup
	for i, p := range placed {
		wg.Go(func() {
			h := known[p.ID]
			n := protocol.FleetNode{ID: p.ID, ServerID: p.ServerID, Name: p.Name, Version: h.Version, Load: p.Load, Reason: p.Reason, Next: p.Next}
			var s fleetHostStatus
			var err error
			switch {
			case p.ID == "":
				s = d.ownFleetStatus()
			case p.Reason == protocol.PlacementOffline:
				n.State, n.Error, n.Load = protocol.FleetOffline, h.Error, nil
			default:
				err = d.conn.links.Call(ctx, p.ID, protocol.MsgDaemonStatusReq, nil, &s)
			}
			switch {
			case n.State == protocol.FleetOffline:
			case err != nil:
				n.State, n.Error, n.Load = protocol.FleetFailed, err.Error(), nil
			default:
				n.Status, n.Version, n.State = &s.DaemonStatus, s.Version, protocol.FleetActive
				if s.Cluster != nil && s.Cluster.BalancerPID != 0 {
					n.Cluster = s.Cluster
				}
				if s.Draining {
					n.State = protocol.FleetDraining
				}
				if n.Cluster != nil && n.Cluster.Rollout != nil && n.Cluster.Rollout.State == protocol.RolloutRunning {
					n.State = protocol.FleetUpdating
				}
			}
			st.Nodes[i] = n
		})
	}
	wg.Wait()
	st.CollectedAt = time.Now().UTC()
	d.fleet.last = st
	return st
}

func (d *Daemon) ownFleetStatus() fleetHostStatus {
	s := fleetHostStatus{DaemonStatus: protocol.DaemonStatus{
		ServerID: d.cfgMgr.ServerID(), Version: Version, UptimeSec: int64(time.Since(d.startedAt).Seconds()), StartedAt: d.startedAt,
		Sessions: len(d.sessions.List("", false)), RunningSessions: d.runningSessionCount(), Terminals: len(d.terminals.List("")), Draining: d.restartHeld(),
	}}
	if d.agentWorkers != nil {
		workers := d.agentWorkers.Count()
		s.Workers = &workers
	}
	if d.opts.ClusterStatus != nil {
		cluster := d.clusterStatus()
		s.Cluster = &cluster
	}
	return s
}
