package protocol

import "time"

// Account usage-limit recovery: a turn that fails because the provider subscription hit its 5-hour or weekly window is labeled on the agent and, when the reset time is known, continued automatically once the window resets (Cindy usage-limit auto-continue, T3 Code UsageLimitRecoveryWorker).
const (
	MsgAgentUsageLimitSetReq  = "agent.usage_limit.set.request"
	MsgAgentUsageLimitSetResp = "agent.usage_limit.set.response"
)

// How an automatic continuation resumes the limited turn.
const (
	// UsageResumeContinue asks the agent to carry on, for a turn that already produced output.
	UsageResumeContinue = "continue"
	// UsageResumeResend sends the turn's original prompt again, for a turn that failed before producing anything.
	UsageResumeResend = "resend"
)

// AgentUsageLimit marks an agent whose last turn failed on its account usage limit.
type AgentUsageLimit struct {
	// RunID is the turn that hit the limit; requests naming another run act on a stale banner and are refused.
	RunID string `json:"runId"`
	// ResetAt is when the limit resets. It is nil when no reliable time was found, which labels the failure without scheduling a continuation.
	ResetAt *time.Time `json:"resetAt,omitempty"`
	// AutoResume continues the agent at ResetAt unless the user sends, retries, switches model or provider, archives or stops it first.
	AutoResume bool `json:"autoResume,omitempty"`
	// Mode is UsageResumeContinue or UsageResumeResend.
	Mode string `json:"mode"`
}

// WaitingForReset reports whether the agent will continue by itself once its usage limit resets.
func (l *AgentUsageLimit) WaitingForReset() bool {
	return l != nil && l.AutoResume && l.ResetAt != nil
}

// AgentUsageLimitSetRequest changes the pending continuation of an agent stopped by a usage limit. AutoResume, when set, arms (true) or cancels (false) the continuation at reset; ResumeNow continues immediately.
type AgentUsageLimitSetRequest struct {
	AgentID    string `json:"agentId"`
	RunID      string `json:"runId,omitempty"`
	AutoResume *bool  `json:"autoResume,omitempty"`
	ResumeNow  bool   `json:"resumeNow,omitempty"`
}

// AgentUsageLimitSetResponse returns the agent after the change.
type AgentUsageLimitSetResponse struct {
	Agent AgentSnapshot `json:"agent"`
}
