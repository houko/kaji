package protocol

import "time"

// The cluster of a standalone daemon: clients and workers talk to a load balancer, which decides which of the daemons behind it each connection goes to and replaces the daemons one after the other (package cluster of the daemon). A daemon without a balancer answers the status with itself as the only member and refuses actions.
const (
	MsgClusterStatusReq  = "daemon.cluster.get_status.request"
	MsgClusterStatusResp = "daemon.cluster.get_status.response"
	// MsgClusterActionReq starts an action and answers once it is accepted. The daemon that answers may be replaced by it, so clients follow the outcome in ClusterStatus.Rollout.
	MsgClusterActionReq  = "daemon.cluster.action.request"
	MsgClusterActionResp = "daemon.cluster.action.response"
)

// Member states.
const (
	ClusterStandby  = "standby"  // starts and proves that it is ready
	ClusterActive   = "active"   // the balancer sends it all clients, workers and new work
	ClusterDraining = "draining" // the balancer sends it nothing; it only keeps the scripts it started
)

// Actions of ClusterActionRequest and ClusterRollout.
const (
	// ClusterUpdate looks for a newer release now and rolls it in, also when auto-update is off or the release failed before.
	ClusterUpdate = "update"
	// ClusterDrain replaces the active member PID by a new daemon of the same version, or ends the scripts of a draining one so that it leaves.
	ClusterDrain = "drain"
	// ClusterRollBack rolls the previous version in again. Auto-update then skips the version it replaces.
	ClusterRollBack = "roll_back"
	// ClusterDeploy rolls in a build that `kaji rollout` delivered. It appears only in ClusterRollout.
	ClusterDeploy = "deploy"
)

// Rollout states.
const (
	RolloutRunning = "running"
	RolloutWaiting = "waiting" // work runs that would be cut short; tried again soon
	RolloutDone    = "done"
	RolloutFailed  = "failed" // the old daemon goes on or is back
)

// ClusterMember is a daemon process behind the balancer.
type ClusterMember struct {
	PID       int       `json:"pid"`
	Version   string    `json:"version"`
	State     string    `json:"state"`
	StartedAt time.Time `json:"startedAt"`
	// Workers counts the processes that run sessions and terminals and that the balancer connects to this daemon. They outlive it.
	Workers         int `json:"workers"`
	RunningSessions int `json:"runningSessions"`
	Terminals       int `json:"terminals"`
	// Scripts counts the running scripts this daemon started, which end with it.
	Scripts int `json:"scripts"`
}

// ClusterRollout is the last replacement of the active daemon.
type ClusterRollout struct {
	Action     string     `json:"action"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	State      string     `json:"state"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// ClusterStatus describes the daemons of a home that share one address.
type ClusterStatus struct {
	// BalancerPID is 0 for a daemon without a balancer, which something else replaces, for example the desktop app.
	BalancerPID int             `json:"balancerPid"`
	Members     []ClusterMember `json:"members"`
	Rollout     *ClusterRollout `json:"rollout,omitempty"`
	// Update is the state of auto-update; nil for a build that is not a release.
	Update *AutoUpdateStatus `json:"update,omitempty"`
	// Previous is the version ClusterRollBack goes back to, or empty.
	Previous string `json:"previous,omitempty"`
}

// ClusterActionRequest asks for ClusterUpdate, ClusterDrain or ClusterRollBack.
type ClusterActionRequest struct {
	Action string `json:"action"`
	// PID is the member to drain.
	PID int `json:"pid,omitempty"`
}
