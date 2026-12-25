package protocol

import "time"

// BackgroundWorkItem is one piece of work a session keeps running outside its foreground turn, such as a backgrounded shell, a monitor, or a daemon-owned heartbeat.
type BackgroundWorkItem struct {
	ID string `json:"id"`
	// Kind is an open string: known values are "shell", "monitor" and "heartbeat"; clients treat anything else as other work.
	Kind        string    `json:"kind"`
	Description string    `json:"description,omitempty"`
	Command     string    `json:"command,omitempty"`
	StartedAt   time.Time `json:"startedAt"`
	CanStop     bool      `json:"canStop,omitempty"`
	// StopToken must accompany a stop request so a stale client cannot stop a newer item that reuses the same ID.
	StopToken string `json:"stopToken,omitempty"`
	// Idle marks daemon-owned work (e.g. heartbeats) that does not keep the session busy.
	Idle bool `json:"idle,omitempty"`
}

// ProviderSubagentStatus is the lifecycle of a provider-native subagent.
type ProviderSubagentStatus string

const (
	ProviderSubagentRunning   ProviderSubagentStatus = "running"
	ProviderSubagentCompleted ProviderSubagentStatus = "completed"
	ProviderSubagentFailed    ProviderSubagentStatus = "failed"
	ProviderSubagentCanceled  ProviderSubagentStatus = "canceled"
)

// Finished reports whether the subagent reached a terminal state.
func (s ProviderSubagentStatus) Finished() bool {
	return s == ProviderSubagentCompleted || s == ProviderSubagentFailed || s == ProviderSubagentCanceled
}

// ProviderSubagent describes a subagent spawned inside a provider harness (e.g. Claude's Task tool or an OpenCode child session), tracked under its parent session with its own timeline.
type ProviderSubagent struct {
	ID               string                 `json:"id"`
	ParentSessionID  string                 `json:"parentSessionId"`
	ParentSubagentID string                 `json:"parentSubagentId,omitempty"`
	Provider         string                 `json:"provider"`
	Title            string                 `json:"title,omitempty"`
	Description      string                 `json:"description,omitempty"`
	Status           ProviderSubagentStatus `json:"status"`
	ToolCallID       string                 `json:"toolCallId,omitempty"`
	Cwd              string                 `json:"cwd,omitempty"`
	Subtitle         string                 `json:"subtitle,omitempty"`
	Dismissed        bool                   `json:"dismissed,omitempty"`
	// Background marks a subagent that goes on after the turn that started it.
	Background bool      `json:"background,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Background work, provider subagent, and subagent management RPC message types.
const (
	MsgBackgroundWorkListReq           = "session.background_work.list.request"
	MsgBackgroundWorkListResp          = "session.background_work.list.response"
	MsgBackgroundWorkStopReq           = "session.background_work.stop.request"
	MsgBackgroundWorkStopResp          = "session.background_work.stop.response"
	MsgProviderSubagentsListReq        = "session.provider_subagents.list.request"
	MsgProviderSubagentsListResp       = "session.provider_subagents.list.response"
	MsgProviderSubagentTimelineReq     = "session.provider_subagents.timeline.get.request"
	MsgProviderSubagentTimelineResp    = "session.provider_subagents.timeline.get.response"
	MsgProviderSubagentsDismissReq     = "session.provider_subagents.dismiss.request"
	MsgProviderSubagentsDismissResp    = "session.provider_subagents.dismiss.response"
	MsgSessionDetachReq                = "session.detach.request"
	MsgSessionDetachResp               = "session.detach.response"
	MsgArchiveFinishedSubagentsReq     = "session.subagents.archive_finished.request"
	MsgArchiveFinishedSubagentsResp    = "session.subagents.archive_finished.response"
	StreamSubagentTimeline             = SessionStreamEventType("subagent_timeline")
	BackgroundWorkKindShell            = "shell"
	BackgroundWorkKindMonitor          = "monitor"
	BackgroundWorkKindHeartbeat        = "heartbeat"
	BackgroundWorkKindOther            = "other"
	BackgroundWorkDaemonPrefix         = "daemon:"
	BackgroundWorkHeartbeatPrefix      = "heartbeat:"
	BackgroundWorkProviderEscapePrefix = "provider:"
)

// BackgroundWorkListRequest lists a session's live background work.
type BackgroundWorkListRequest struct {
	SessionID string `json:"sessionId"`
}

// BackgroundWorkListResponse returns a session's live background work.
type BackgroundWorkListResponse struct {
	SessionID string               `json:"sessionId"`
	Items     []BackgroundWorkItem `json:"items"`
}

// BackgroundWorkStopRequest stops one background work item.
type BackgroundWorkStopRequest struct {
	SessionID string `json:"sessionId"`
	ItemID    string `json:"itemId"`
	StopToken string `json:"stopToken"`
}

// BackgroundWorkStopResponse acknowledges a stopped background work item.
type BackgroundWorkStopResponse struct {
	SessionID string `json:"sessionId"`
	ItemID    string `json:"itemId"`
	Stopped   bool   `json:"stopped"`
}

// ProviderSubagentListRequest lists provider-native subagents under a parent session.
type ProviderSubagentListRequest struct {
	ParentSessionID  string `json:"parentSessionId"`
	IncludeDismissed bool   `json:"includeDismissed,omitempty"`
}

// ProviderSubagentListResponse returns provider-native subagents, oldest first.
type ProviderSubagentListResponse struct {
	ParentSessionID string             `json:"parentSessionId"`
	Subagents       []ProviderSubagent `json:"subagents"`
}

// ProviderSubagentTimelineRequest pages one provider subagent's own timeline.
type ProviderSubagentTimelineRequest struct {
	ParentSessionID string `json:"parentSessionId"`
	SubagentID      string `json:"subagentId"`
	AfterSequence   int64  `json:"afterSequence,omitempty"`
	Limit           int    `json:"limit,omitempty"`
}

// ProviderSubagentTimelineResponse returns one provider subagent's timeline rows.
type ProviderSubagentTimelineResponse struct {
	ParentSessionID string        `json:"parentSessionId"`
	SubagentID      string        `json:"subagentId"`
	Rows            []TimelineRow `json:"rows"`
	HasMore         bool          `json:"hasMore"`
	LastSequence    int64         `json:"lastSequence"`
}

// ProviderSubagentDismissRequest hides finished provider subagents from the parent's subagent track.
type ProviderSubagentDismissRequest struct {
	ParentSessionID string   `json:"parentSessionId"`
	SubagentIDs     []string `json:"subagentIds"`
}

// DetachSessionRequest turns a Kaji child session into a standalone session.
type DetachSessionRequest struct {
	SessionID string `json:"sessionId"`
}

// ArchiveFinishedSubagentsRequest archives every finished child session and dismisses every finished provider subagent of a parent.
type ArchiveFinishedSubagentsRequest struct {
	ParentSessionID string `json:"parentSessionId"`
}

// ArchiveFinishedSubagentsResponse reports what an archive-finished sweep changed.
type ArchiveFinishedSubagentsResponse struct {
	ParentSessionID      string   `json:"parentSessionId"`
	ArchivedSessionIDs   []string `json:"archivedSessionIds,omitempty"`
	DismissedSubagentIDs []string `json:"dismissedSubagentIds,omitempty"`
	Failures             []string `json:"failures,omitempty"`
}
