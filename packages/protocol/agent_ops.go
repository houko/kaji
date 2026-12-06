package protocol

// Agent lifecycle operations used by the CLI (`kaji agent reload`). Detach shares MsgAgentDetachReq with the subagent panel (see background.go).
const (
	MsgAgentReloadReq  = "agent.reload.request"
	MsgAgentReloadResp = "agent.reload.response"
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
