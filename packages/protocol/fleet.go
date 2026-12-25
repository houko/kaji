package protocol

import "time"

// FleetPath is the daemon's web page with the state of every daemon it knows, and FleetDataPath the FleetStatus behind it.
const (
	FleetPath     = "/status"
	FleetDataPath = "/status.json"
)

// States of a FleetNode.
const (
	FleetActive   = "active"
	FleetDraining = "draining" // holds new work before a restart
	FleetUpdating = "updating" // one daemon takes over from another
	FleetFailed   = "failed"   // in reach, but it does not answer
	FleetOffline  = "offline"
)

// FleetNode is a host with its daemon, or its daemons behind a load balancer.
type FleetNode struct {
	// ID is the connected host's ID, or empty for the daemon that answers.
	ID       string `json:"id"`
	ServerID string `json:"serverId,omitempty"`
	Name     string `json:"name"`
	State    string `json:"state"`
	// Error says why the state is FleetFailed or FleetOffline, when that is known.
	Error string `json:"error,omitempty"`
	// Version is the last known one of a host out of reach.
	Version string `json:"version,omitempty"`
	// Status is nil for a host that did not answer.
	Status *DaemonStatus `json:"status,omitempty"`
	// Load is nil for a host that did not answer or predates placement.
	Load *HostLoad `json:"load,omitempty"`
	// Reason says why the host gets no automatically placed work, and Next marks the one that gets the next.
	Reason string `json:"reason,omitempty"`
	Next   bool   `json:"next,omitempty"`
	// Cluster is nil for a daemon that does not run behind a load balancer.
	Cluster *ClusterStatus `json:"cluster,omitempty"`
}

// FleetStatus lists every host a daemon knows, itself first.
type FleetStatus struct {
	Nodes       []FleetNode `json:"nodes"`
	CollectedAt time.Time   `json:"collectedAt"`
}
