package state

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NodeNotLinked is the reason of a daemon that the active one places no work on, as it has no link to it. It stands beside the protocol's placement reasons.
const NodeNotLinked = "not_linked"

// nodeCluster is what a daemon says of the daemons behind its address and, when the active daemon does not know it, of its load.
type nodeCluster struct {
	status *protocol.ClusterStatus
	load   *protocol.HostLoad
}

// NodeAction is an action on the daemons of a node that waits for the user's yes.
type NodeAction struct {
	NodeID string
	// Name is the node's name when the user chose the action.
	Name string
	Req  protocol.ClusterActionRequest
}

// nodeClusters reads and changes the daemons behind the load balancer of every node.
type nodeClusters struct {
	answers *core.Signal[map[string]nodeCluster]
	// confirm is the action that waits for the user's yes.
	confirm *core.Signal[*NodeAction]
	// sending has the nodes with an action on its way.
	sending *core.Signal[map[string]bool]
	// asked is when each node was asked last, on the app's clock.
	asked map[string]time.Time
}

func newNodeClusters(cx *core.Scope) nodeClusters {
	return nodeClusters{
		answers: core.NewSignalFunc(cx, map[string]nodeCluster{}, nil),
		confirm: core.NewSignalFunc(cx, (*NodeAction)(nil), nil),
		sending: core.NewSignalFunc(cx, map[string]bool{}, nil),
		asked:   map[string]time.Time{},
	}
}

// Confirming is the action that waits for the user's yes, or nil (tracked).
func (n *NodesState) Confirming() *NodeAction { return n.clusters.confirm.Get() }

// Ask has the user confirm an action on node.
func (n *NodesState) Ask(node Node, req protocol.ClusterActionRequest) {
	n.clusters.confirm.Set(&NodeAction{NodeID: node.ID, Name: node.Name, Req: req})
}

// Dismiss drops the action that waits for the user's yes.
func (n *NodesState) Dismiss() { n.clusters.confirm.Set(nil) }

// Sending reports whether an action is on its way to node id (tracked).
func (n *NodesState) Sending(id string) bool { return n.clusters.sending.Get()[id] }

// Cluster is the last answer of node id about its daemons, zero without one (tracked).
func (n *NodesState) Cluster(id string) protocol.ClusterStatus {
	if st := n.clusters.answers.Get()[id].status; st != nil {
		return *st
	}
	return protocol.ClusterStatus{}
}

// clusterActionApplies reports whether st still has what the action is about.
func clusterActionApplies(st protocol.ClusterStatus, req protocol.ClusterActionRequest) bool {
	switch req.Action {
	case protocol.ClusterDrain:
		return slices.ContainsFunc(st.Members, func(m protocol.ClusterMember) bool { return m.PID == req.PID })
	case protocol.ClusterRollBack:
		return st.Previous != ""
	}
	return st.BalancerPID != 0
}

// refreshClusters asks the nodes whose last question is clusterRefresh old. reached has the nodes in reach.
func (n *NodesState) refreshClusters(nodes []Node, reached map[string]bool) {
	c := &n.clusters
	next := maps.Clone(c.answers.GetUntracked())
	maps.DeleteFunc(next, func(id string, _ nodeCluster) bool { return !reached[id] })
	maps.DeleteFunc(c.asked, func(id string, _ time.Time) bool { return !reached[id] })
	c.answers.Set(next)
	// A question about a daemon that is gone, or a host out of reach, has no answer left.
	if a := c.confirm.GetUntracked(); a != nil {
		if st := next[a.NodeID].status; st == nil || !clusterActionApplies(*st, a.Req) {
			c.confirm.Set(nil)
		}
	}
	now := n.app.Scope.Now()
	for _, node := range nodes {
		if at, ok := c.asked[node.ID]; ok && now.Sub(at) < clusterRefresh {
			continue
		}
		key := clusterAsk + node.ID
		if call := n.caller(node); call != nil && !n.inFlight[key] {
			n.inFlight[key], c.asked[node.ID] = true, now
			go n.readCluster(node.ID, call, node.Placement != nil && node.Placement.Reason == NodeNotLinked)
		}
	}
}

// clusterAsk marks the questions about a node's daemons in inFlight, beside the IDs of the nodes.
const clusterAsk = "\x00cluster:"

func (n *NodesState) readCluster(id string, call nodeCall, withLoad bool) {
	ctx, cancel := context.WithTimeout(context.Background(), nodesTimeout)
	defer cancel()
	var st protocol.ClusterStatus
	err := call(ctx, protocol.MsgClusterStatusReq, nil, &st)
	var load *protocol.HostLoad
	if withLoad {
		var l protocol.HostLoad
		if call(ctx, protocol.MsgHostLoadReq, nil, &l) == nil {
			load = &l
		}
	}
	n.app.Scope.Post(func() {
		delete(n.inFlight, clusterAsk+id)
		next := maps.Clone(n.clusters.answers.GetUntracked())
		answer := nodeCluster{status: next[id].status, load: load}
		// One daemon that takes over from another may owe an answer; what is known stays until the next one.
		if err == nil {
			answer.status = &st
		} else if protocol.IsUnsupportedRPCError(err) {
			answer.status = nil
		}
		next[id] = answer
		n.clusters.answers.Set(next)
	})
}

// RunConfirmed sends the action the user said yes to. The daemon that takes it may be replaced, after which the next answers show the outcome.
func (n *NodesState) RunConfirmed() {
	c, s := &n.clusters, n.app
	a := c.confirm.GetUntracked()
	c.confirm.Set(nil)
	if a == nil || c.sending.GetUntracked()[a.NodeID] {
		return
	}
	var call nodeCall
	s.Scope.Untrack(func() {
		for _, node := range n.List() {
			if node.ID == a.NodeID {
				call = n.caller(node)
			}
		}
	})
	if call == nil {
		s.NotifyError(errNotConnected.Error())
		return
	}
	n.setSending(a.NodeID, true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), clusterActionTimeout)
		defer cancel()
		err := call(ctx, protocol.MsgClusterActionReq, a.Req, nil)
		s.Scope.Post(func() {
			n.setSending(a.NodeID, false)
			if err != nil {
				s.NotifyError(a.Name + ": " + err.Error())
			}
			delete(c.asked, a.NodeID)
			n.Refresh()
		})
	}()
}

func (n *NodesState) setSending(id string, on bool) {
	next := maps.Clone(n.clusters.sending.GetUntracked())
	if delete(next, id); on {
		next[id] = true
	}
	n.clusters.sending.Set(next)
}

// canManage reports whether the app may change the daemons of a node. A linked daemon is reached with the active one's credential, which only those who manage the active one may use.
func (n *NodesState) canManage(node Node, active string) bool {
	s := n.app
	access := s.ServerInfo.Get().Access
	if !node.Hub && node.ID != active {
		s.hostExt.mu.Lock()
		defer s.hostExt.mu.Unlock()
		b := s.hostExt.bg[node.ID]
		if b == nil || b.cli == nil {
			return false
		}
		access = b.cli.ServerInfo().Access
	}
	return access.Allows(protocol.PermDaemonManage)
}
