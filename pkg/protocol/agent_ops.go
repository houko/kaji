package protocol

// Agent lifecycle operations used by the CLI (`kaji agent reload` / `kaji agent detach`).
const (
	MsgAgentReloadReq  = "agent.reload.request"
	MsgAgentReloadResp = "agent.reload.response"
	MsgAgentDetachReq  = "agent.detach.request"
	MsgAgentDetachResp = "agent.detach.response"
)

// AgentReloadRequest restarts an agent's provider session from its persistence handle.
type AgentReloadRequest struct {
	AgentID string `json:"agentId"`
}

// AgentReloadResponse reports the reloaded agent and the size of its active timeline.
type AgentReloadResponse struct {
	Agent        AgentSnapshot `json:"agent"`
	TimelineSize int           `json:"timelineSize"`
}

// AgentDetachRequest makes a subagent independent of its parent without stopping it.
type AgentDetachRequest struct {
	AgentID string `json:"agentId"`
}

// AgentDetachResponse returns the detached agent and the parent it was detached from.
type AgentDetachResponse struct {
	Agent                 AgentSnapshot `json:"agent"`
	PreviousParentAgentID string        `json:"previousParentAgentId,omitempty"`
	ParentAgentID         string        `json:"parentAgentId,omitempty"`
}
