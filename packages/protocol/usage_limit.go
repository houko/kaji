package protocol

import "time"

// Account usage-limit recovery: a turn that fails because the provider subscription hit its 5-hour or weekly window is labeled on the session and, when the reset time is known, continued automatically once the window resets (Cindy usage-limit auto-continue, T3 Code UsageLimitRecoveryWorker).
const (
	MsgSessionUsageLimitSetReq  = "session.usage_limit.set.request"
	MsgSessionUsageLimitSetResp = "session.usage_limit.set.response"
)

// How an automatic continuation resumes the limited turn.
const (
	// UsageResumeContinue asks the session to carry on, for a turn that already produced output.
	UsageResumeContinue = "continue"
	// UsageResumeResend sends the turn's original prompt again, for a turn that failed before producing anything.
	UsageResumeResend = "resend"
)

// SessionUsageLimit marks a session whose last turn failed on its account usage limit.
type SessionUsageLimit struct {
	// RunID is the turn that hit the limit; requests naming another run act on a stale banner and are refused.
	RunID string `json:"runId"`
	// ResetAt is when the limit resets. It is nil when no reliable time was found, which labels the failure without scheduling a continuation.
	ResetAt *time.Time `json:"resetAt,omitempty"`
	// AutoResume continues the session at ResetAt unless the user sends, retries, switches model or provider, archives or stops it first.
	AutoResume bool `json:"autoResume,omitempty"`
	// Mode is UsageResumeContinue or UsageResumeResend.
	Mode string `json:"mode"`
}

// WaitingForReset reports whether the session will continue by itself once its usage limit resets.
func (l *SessionUsageLimit) WaitingForReset() bool {
	return l != nil && l.AutoResume && l.ResetAt != nil
}

// SessionUsageLimitSetRequest changes the pending continuation of a session stopped by a usage limit. AutoResume, when set, arms (true) or cancels (false) the continuation at reset; ResumeNow continues immediately.
type SessionUsageLimitSetRequest struct {
	SessionID  string `json:"sessionId"`
	RunID      string `json:"runId,omitempty"`
	AutoResume *bool  `json:"autoResume,omitempty"`
	ResumeNow  bool   `json:"resumeNow,omitempty"`
}

// SessionUsageLimitSetResponse returns the session after the change.
type SessionUsageLimitSetResponse struct {
	Session SessionSnapshot `json:"session"`
}
