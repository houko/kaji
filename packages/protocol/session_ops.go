package protocol

// Session lifecycle operations used by the CLI (`kaji session reload`). Detach shares MsgSessionDetachReq with the subagent panel (see background.go).
const (
	MsgSessionReloadReq  = "session.reload.request"
	MsgSessionReloadResp = "session.reload.response"
)

// SessionReloadRequest restarts a session's provider session from its persistence handle.
type SessionReloadRequest struct {
	SessionID string `json:"sessionId"`
}

// SessionReloadResponse reports the reloaded session and the size of its active timeline.
type SessionReloadResponse struct {
	Session      SessionSnapshot `json:"session"`
	TimelineSize int             `json:"timelineSize"`
}
