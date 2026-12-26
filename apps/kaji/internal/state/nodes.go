package state

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NodePhase is what a daemon is doing, as the nodes list shows it.
type NodePhase string

const (
	// NodeChecking is a daemon that has not answered yet since the app began to ask.
	NodeChecking NodePhase = "checking"
	NodeActive   NodePhase = "active"
	// NodeDraining holds new work to settle before a restart.
	NodeDraining NodePhase = "draining"
	NodeUpdating NodePhase = "updating"
	// NodeFailed answers with an error, refuses the link or could not be updated.
	NodeFailed  NodePhase = "failed"
	NodeOffline NodePhase = "offline"
)

// nodesTimeout bounds the requests to one daemon.
const nodesTimeout = 8 * time.Second

// Node is a daemon the app knows: a saved host, or one the active daemon links to (Hub).
type Node struct {
	ID, Name, ServerID string
	Hub                bool
	Phase              NodePhase
	// Version is the daemon's version, also when only the link or the handshake told it.
	Version string
	// Status and Machine are the last answers, nil for a daemon that is out of reach or did not give one.
	Status  *protocol.DaemonStatus
	Machine *protocol.MachineStatus
	// CPU, Memory and Load are the latest readings, oldest first: percent, percent used and the one-minute load average.
	CPU, Memory, Load []float64
	// NeedsUpdate marks a daemon that predates machine.status.
	NeedsUpdate bool
	// Placement is what the active daemon knows about placing work on this one. A saved host it has no link to has the reason NodeNotLinked and its own load. It is nil while nothing is known.
	Placement *protocol.PlacementHost
	// Cluster has the daemons behind the node's address, nil before the first answer and for a daemon that predates it.
	Cluster *protocol.ClusterStatus
	// CanManage is whether the app may drain and replace them.
	CanManage bool
	// Error says why the phase is NodeFailed, "" when the app does not know.
	Error string
}

// nodeReading is one daemon's answer.
type nodeReading struct {
	status  *protocol.DaemonStatus
	machine *protocol.MachineStatus
	// outdated marks a daemon that predates machine.status.
	outdated          bool
	cpu, memory, load []float64
	// failures counts the requests in a row without an answer; err is set once they are nodeFailures.
	failures int
	err      string
}

// NodeHistory is how many readings the charts keep, about a minute's worth.
const NodeHistory = 60

// nodeFailures is how many requests in a row fail before a daemon in reach counts as failed, so one slow answer does not.
const nodeFailures = 3

// follow is r, just read, as the continuation of the reading prev before it.
func (r nodeReading) follow(prev nodeReading) nodeReading {
	if r.err != "" {
		prev.failures++
		if prev.failures >= nodeFailures {
			prev.err = r.err
		}
		return prev
	}
	r.cpu, r.memory, r.load = prev.cpu, prev.memory, prev.load
	m := r.machine
	if m == nil {
		return r
	}
	if m.CPUBusyPercent != nil {
		r.cpu = appendReading(r.cpu, *m.CPUBusyPercent)
	}
	if m.MemoryTotal != nil && m.MemoryAvailable != nil && *m.MemoryTotal > 0 {
		r.memory = appendReading(r.memory, 100*(1-float64(*m.MemoryAvailable)/float64(*m.MemoryTotal)))
	}
	if m.Load1 != nil {
		r.load = appendReading(r.load, *m.Load1)
	}
	return r
}

// appendReading adds v to a copy of list, which the charts may still be drawing, and drops the oldest beyond NodeHistory.
func appendReading(list []float64, v float64) []float64 {
	tail := list[max(0, len(list)-NodeHistory+1):]
	out := make([]float64, len(tail)+1)
	copy(out, tail)
	out[len(tail)] = v
	return out
}

// nodeFacts is what the app knows of a daemon besides its answer.
type nodeFacts struct {
	// reachable is whether a session or link to the daemon is up.
	reachable, connecting bool
	updating              bool
	updateError           string
	updateFailed          bool
	linkError             string
}

// nodePhase decides the phase. An update explains a daemon that is gone for a moment, so it comes first.
func nodePhase(f nodeFacts, r nodeReading, answered bool) (NodePhase, string) {
	switch {
	case f.updating:
		return NodeUpdating, ""
	case f.linkError != "":
		return NodeFailed, f.linkError
	case !f.reachable && f.connecting:
		return NodeChecking, ""
	case !f.reachable:
		return NodeOffline, ""
	case r.err != "":
		return NodeFailed, r.err
	case r.status != nil && r.status.Draining:
		return NodeDraining, ""
	case f.updateFailed:
		return NodeFailed, f.updateError
	case !answered:
		return NodeChecking, ""
	}
	return NodeActive, ""
}

// NodesState reads the status of every daemon while something shows it (Watch).
type NodesState struct {
	app      *AppState
	readings *core.Signal[map[string]nodeReading]
	// placement is the active daemon's view of the hosts it places work on, by server ID.
	placement *core.Signal[map[string]protocol.PlacementHost]
	inFlight  map[string]bool
	clusters  nodeClusters
	watch     nodesWatch
}

func newNodesState(cx *core.Scope, app *AppState) *NodesState {
	return &NodesState{app: app, readings: core.NewSignalFunc(cx, map[string]nodeReading{}, nil), placement: core.NewSignalFunc(cx, map[string]protocol.PlacementHost(nil), nil), inFlight: map[string]bool{}, clusters: newNodeClusters(cx)}
}

// remoteReachable reports whether the app has a way to ask remote host id now (tracked).
func (n *NodesState) remoteReachable(id string) bool {
	h, ok := n.app.RemoteSessions.Get()[id]
	return ok && h.Status != RemoteOffline
}

// List is every daemon once, the saved hosts first and then those the active daemon links to (tracked).
func (n *NodesState) List() []Node {
	s := n.app
	readings, placement, clusters := n.readings.Get(), n.placement.Get(), n.clusters.answers.Get()
	remote := s.RemoteSessions.Get()
	active := s.ActiveHostID.Get()
	info := s.ServerInfo.Get()
	conn := s.ConnStatus.Get()
	hosts := s.Hosts.Get()
	hubs := s.HubHosts.Get()
	out := make([]Node, 0, len(hosts)+len(hubs))
	var seen map[string]bool
	if len(hubs) > 0 {
		seen = make(map[string]bool, len(hosts))
	}
	add := func(node Node, f nodeFacts) {
		r, answered := readings[node.ID]
		node.Phase, node.Error = nodePhase(f, r, answered)
		if f.reachable {
			node.Status, node.Machine, node.NeedsUpdate = r.status, r.machine, r.outdated
			node.CPU, node.Memory, node.Load = r.cpu, r.memory, r.load
			node.Cluster, node.CanManage = clusters[node.ID].status, n.canManage(node, active)
			if r.status != nil {
				node.Version = cmp.Or(r.status.Version, node.Version)
			}
		}
		if node.ServerID != "" {
			if seen != nil {
				seen[node.ServerID] = true
			}
			if p, ok := placement[node.ServerID]; ok && f.reachable {
				node.Placement = &p
			} else if placement != nil && f.reachable && !node.Hub && node.ID != active {
				node.Placement = &protocol.PlacementHost{ServerID: node.ServerID, Name: node.Name, Load: clusters[node.ID].load, Reason: NodeNotLinked}
			}
		}
		out = append(out, node)
	}
	for i := range hosts {
		h := hosts[i]
		node := Node{ID: h.ID, Name: cmp.Or(ReadableHostName(h.Name, h.URL), h.ID)}
		var f nodeFacts
		f.updating, f.updateFailed = s.hostUpdateState(h)
		if h.ID == active {
			f.reachable, f.connecting = conn == "connected", conn == "connecting"
			if f.reachable {
				node.ServerID, node.Version = info.ServerID, info.Version
			}
		} else {
			if rh, ok := remote[h.ID]; ok {
				f.reachable = rh.Status != RemoteOffline
				node.ServerID = rh.ServerID
			}
		}
		if h.IsLocal {
			up := s.Lifecycle.Updates.Current.Get()
			f.updating = up.Phase == UpdatePreparing || up.Phase == UpdateReplacing
			f.updateFailed, f.updateError = up.Phase == UpdateFailed, up.Error
		}
		add(node, f)
	}
	for i := range hubs {
		h := &hubs[i]
		if h.Disabled || (h.ServerID != "" && seen[h.ServerID]) {
			continue
		}
		f := nodeFacts{reachable: h.Status == "online", connecting: h.Status == "connecting" || h.Status == "unknown"}
		// Only a link that gave up is a failure, such as one to a daemon with another identity. One that is retried is offline.
		if h.Status == "error" {
			f.linkError = cmp.Or(h.Error, h.Status)
		}
		add(Node{ID: h.ID, Name: cmp.Or(h.Name, h.ID), ServerID: h.ServerID, Hub: true, Version: h.Version}, f)
	}
	return out
}

// Refresh asks every daemon in reach for its status. One that still owes an answer is not asked again. Runs on the UI goroutine.
func (n *NodesState) Refresh() {
	s := n.app
	var nodes []Node
	s.Scope.Untrack(func() { nodes = n.List() })
	reached := make(map[string]bool, len(nodes))
	for i := range nodes {
		node := nodes[i]
		call := n.caller(node)
		reached[node.ID] = call != nil
		if call != nil && !n.inFlight[node.ID] {
			n.inFlight[node.ID] = true
			go n.read(node.ID, call)
		}
	}
	// A daemon that went out of reach starts over when it is back, so its charts never join two sessions.
	cur := n.readings.GetUntracked()
	next := maps.Clone(cur)
	maps.DeleteFunc(next, func(id string, _ nodeReading) bool { return !reached[id] })
	n.readings.Set(next)
	n.refreshPlacement()
	n.refreshClusters(nodes, reached)
}

// placementAsk marks the question for the placement in inFlight, beside the IDs of the daemons.
const placementAsk = "\x00placement"

// refreshPlacement asks the active daemon which hosts get new work.
func (n *NodesState) refreshPlacement() {
	s := n.app
	cl := s.Client()
	if cl == nil || s.ConnStatus.GetUntracked() != "connected" || !s.ServerInfo.GetUntracked().Features.Placement {
		n.placement.Set(nil)
		return
	}
	if n.inFlight[placementAsk] {
		return
	}
	n.inFlight[placementAsk] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), nodesTimeout)
		defer cancel()
		st, err := cl.PlacementStatus(ctx)
		s.Scope.Post(func() {
			delete(n.inFlight, placementAsk)
			if s.Client() != cl {
				return
			}
			var next map[string]protocol.PlacementHost
			if err == nil {
				next = map[string]protocol.PlacementHost{}
				for _, h := range st.Hosts {
					next[h.ServerID] = h
				}
			}
			n.placement.Set(next)
		})
	}()
}

type nodeCall func(ctx context.Context, msgType string, req, out any) error

// caller is how the daemon is asked, nil while it is out of reach.
func (n *NodesState) caller(node Node) nodeCall {
	s := n.app
	if !node.Hub && node.ID == s.ActiveHostID.GetUntracked() {
		cl := s.Client()
		if cl == nil || s.ConnStatus.GetUntracked() != "connected" {
			return nil
		}
		return func(ctx context.Context, msgType string, req, out any) error { return cl.Call(ctx, msgType, req, out) }
	}
	reachable := false
	if node.Hub {
		for _, h := range s.HubHosts.GetUntracked() {
			reachable = reachable || h.ID == node.ID && h.Status == "online"
		}
	} else {
		s.Scope.Untrack(func() { reachable = n.remoteReachable(node.ID) })
	}
	if !reachable {
		return nil
	}
	h := RemoteHost{ID: node.ID, Hub: node.Hub}
	return func(ctx context.Context, msgType string, req, out any) error {
		return s.callRemoteHost(ctx, h, msgType, req, out)
	}
}

func (n *NodesState) read(id string, call nodeCall) {
	ctx, cancel := context.WithTimeout(context.Background(), nodesTimeout)
	defer cancel()
	var r nodeReading
	var status protocol.DaemonStatus
	if err := call(ctx, protocol.MsgDaemonStatusReq, nil, &status); err != nil {
		r.err = err.Error()
	} else {
		r.status = &status
		// A daemon that predates machine.status is still active; it only has no load to show.
		var raw json.RawMessage
		err := call(ctx, protocol.MsgMachineStatusReq, nil, &raw)
		r.outdated = protocol.IsUnsupportedRPCError(err)
		if err == nil {
			if m, err := protocol.ParseMachineStatus(raw); err == nil {
				r.machine = &m
			}
		}
	}
	n.app.Scope.Post(func() {
		delete(n.inFlight, id)
		next := maps.Clone(n.readings.GetUntracked())
		next[id] = r.follow(next[id])
		n.readings.Set(next)
	})
}
