package protocol

import "time"

// Session messages of agent locks.
const (
	MsgAgentLockListReq     = "agent.lock.list.request"
	MsgAgentLockListResp    = "agent.lock.list.response"
	MsgAgentLockAcquireReq  = "agent.lock.acquire.request"
	MsgAgentLockAcquireResp = "agent.lock.acquire.response"
	MsgAgentLockReleaseReq  = "agent.lock.release.request"
	MsgAgentLockReleaseResp = "agent.lock.release.response"
)

// AgentLockRequest names a lock and the agent that takes or gives it up. Resource is a free-form name shared by every agent of the host, such as "android-emulator"; empty means the repository containing Cwd, one lock for all its worktrees.
type AgentLockRequest struct {
	// AgentID is the acting agent. A release without one is the user's: it takes the lock from whoever holds it.
	AgentID  string `json:"agentId,omitempty"`
	Resource string `json:"resource,omitempty"`
	// Cwd picks the repository; empty is the agent's working directory.
	Cwd string `json:"cwd,omitempty"`
	// Reason tells the other agents what the lock is held for.
	Reason string `json:"reason,omitempty"`
	// NoWait leaves the queue alone when another agent holds the lock.
	NoWait bool `json:"noWait,omitempty"`
}

// AgentLockClaim is one agent holding a lock or waiting for it. Since is when it got the lock, or joined the queue.
type AgentLockClaim struct {
	AgentID string    `json:"agentId"`
	Title   string    `json:"title,omitempty"`
	Reason  string    `json:"reason,omitempty"`
	Since   time.Time `json:"since"`
}

// AgentLock is a held lock with the agents waiting for it, next one first. Repo is the main checkout of a repository lock and empty for a named resource.
type AgentLock struct {
	Name   string           `json:"name"`
	Repo   string           `json:"repo,omitempty"`
	Holder AgentLockClaim   `json:"holder"`
	Queue  []AgentLockClaim `json:"queue,omitempty"`
}

// AgentLockAcquireResult says whether the agent holds the lock now. Position is its place in the queue, 1 being next, and 0 when it does not wait.
type AgentLockAcquireResult struct {
	Acquired bool      `json:"acquired"`
	Position int       `json:"position,omitempty"`
	Lock     AgentLock `json:"lock"`
	Guidance string    `json:"guidance"`
}

// AgentLockReleaseResult says whether there was a claim to give up; Next is the agent that holds the lock now.
type AgentLockReleaseResult struct {
	Name     string          `json:"name"`
	Released bool            `json:"released"`
	Next     *AgentLockClaim `json:"next,omitempty"`
}
