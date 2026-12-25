package protocol

import "time"

// An agent's worker is the process that runs its sessions. It starts with a turn, ends some time after the last one and outlives the daemon. Clients show it with its session.
const (
	MsgAgentWorkerReq  = "session.worker.get.request"
	MsgAgentWorkerResp = "session.worker.get.response"
	// MsgAgentWorkerEvent carries a AgentWorkerStatus whenever it changed.
	MsgAgentWorkerEvent = "session.worker.update"
)

// Worker states.
const (
	WorkerRunning    = "running"    // runs a turn
	WorkerBackground = "background" // runs no turn, but work that outlived one
	WorkerIdle       = "idle"       // keeps the session for the next turn, or is about to end
)

// AgentWorkerRequest asks for the worker of a session.
type AgentWorkerRequest struct {
	SessionID string `json:"sessionId"`
}

// AgentWorkerStatus is an agent's worker, nil while it has none: between turns, or when its turns run in the daemon itself.
type AgentWorkerStatus struct {
	SessionID string       `json:"sessionId"`
	Worker    *AgentWorker `json:"worker,omitempty"`
}

// AgentWorker describes the process that runs a session's sessions. Its times are on the host's clock.
type AgentWorker struct {
	PID int `json:"pid"`
	// Version is the Kaji version it runs, and Build tells builds of the same version apart.
	Version string `json:"version"`
	Build   string `json:"build"`
	// Outdated is set when the daemon is another build. The session's next turn then starts a new worker, once this one has no work left.
	Outdated bool   `json:"outdated,omitempty"`
	State    string `json:"state"`
	// StartedAt is when the process started, nil when the host cannot tell.
	StartedAt *time.Time `json:"startedAt,omitempty"`
	TurnID    string     `json:"turnId,omitempty"`
	// TurnStartedAt is set while a turn runs, and IdleSince while the worker is idle. Workers of older versions do not say since when.
	TurnStartedAt *time.Time `json:"turnStartedAt,omitempty"`
	IdleSince     *time.Time `json:"idleSince,omitempty"`
	// DaemonPID and DaemonVersion are the daemon it is attached to; behind a load balancer, the one the balancer chose.
	DaemonPID     int    `json:"daemonPid"`
	DaemonVersion string `json:"daemonVersion"`
}
