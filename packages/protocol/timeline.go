package protocol

import "time"

// TimelineItemType identifies the kind of entry stored in a session timeline.
type TimelineItemType string

const (
	TimelineUserMessage      TimelineItemType = "user_message"
	TimelineAssistantMessage TimelineItemType = "assistant_message"
	TimelineReasoning        TimelineItemType = "reasoning"
	TimelineToolCall         TimelineItemType = "tool_call"
	TimelineTodo             TimelineItemType = "todo"
	TimelineError            TimelineItemType = "error"
	TimelineNotification     TimelineItemType = "notification"
	TimelineCompaction       TimelineItemType = "compaction"
	TimelinePlugin           TimelineItemType = "plugin"
	TimelineProviderSwitch   TimelineItemType = "provider_switch"
	// TimelineUsageResumed records the prompt the daemon sent to continue a turn after its account usage limit reset.
	TimelineUsageResumed TimelineItemType = "usage_resumed"
	// TimelineModelBackup opens the turn a backup model runs in place of the model that failed (Handover).
	TimelineModelBackup TimelineItemType = "model_backup"
	TimelineVisual      TimelineItemType = "visual"
	// TimelineGoalTurn records the directive the daemon sent to start a goal turn; TimelineGoalAchieved is the divider recorded when the session completes its goal.
	TimelineGoalTurn     TimelineItemType = "goal_turn"
	TimelineGoalAchieved TimelineItemType = "goal_achieved"
	// TimelineAutoReview records a decision auto mode or a plugin's tool.permission.before made for a tool request without asking the user, or auto mode's once-per-session reviewer-unavailable notice.
	TimelineAutoReview TimelineItemType = "auto_review"
	// TimelinePromptCanceled records a prompt a plugin's session.turn.before dropped before it reached the session: PluginID names the plugin, Text and Attachments are the prompt, and Cancel holds the reason.
	TimelinePromptCanceled TimelineItemType = "prompt_canceled"
	// TimelineRestack records the verification of a restack when the session's restack turn ends; Restack holds it.
	TimelineRestack TimelineItemType = "restack"
	// TimelineTurnInterrupted closes a turn that ended before it was done, without an error of its own: Interrupted says why, TurnDurationMs how long it ran, and Text the same in English.
	TimelineTurnInterrupted TimelineItemType = "turn_interrupted"
)

// Reasons of a TimelineTurnInterrupted row.
const (
	TurnInterruptedStopped    = "stopped"     // someone stopped it
	TurnInterruptedDaemonExit = "daemon_exit" // the daemon went away in the middle of it
)

// TurnCutByExitText is the Text of a TurnInterruptedDaemonExit row, and the LastError of the agent whose turn it was. Clients recognize it to say it in the user's language.
const TurnCutByExitText = "Kaji quit unexpectedly before this turn was done"

// ToolCallStatus tracks the lifecycle of an individual tool invocation.
type ToolCallStatus string

const (
	ToolCallRunning   ToolCallStatus = "running"
	ToolCallWaiting   ToolCallStatus = "waiting"
	ToolCallCompleted ToolCallStatus = "completed"
	ToolCallFailed    ToolCallStatus = "failed"
	ToolCallCanceled  ToolCallStatus = "canceled"
)

// ToolCallDetailType categorizes normalized tool calls for rich rendering.
type ToolCallDetailType string

const (
	ToolDetailShell     ToolCallDetailType = "shell"
	ToolDetailRead      ToolCallDetailType = "read"
	ToolDetailEdit      ToolCallDetailType = "edit"
	ToolDetailWrite     ToolCallDetailType = "write"
	ToolDetailSearch    ToolCallDetailType = "search"
	ToolDetailFetch     ToolCallDetailType = "fetch"
	ToolDetailSubAgent  ToolCallDetailType = "sub_agent"
	ToolDetailPlainText ToolCallDetailType = "plain_text"
	ToolDetailPlan      ToolCallDetailType = "plan"
	ToolDetailUnknown   ToolCallDetailType = "unknown"
)

// ToolCallDetail carries normalized structured fields for UI presentation.
type ToolCallDetail struct {
	Type        ToolCallDetailType `json:"type"`
	Command     string             `json:"command,omitempty"`
	Cwd         string             `json:"cwd,omitempty"`
	ExitCode    *int               `json:"exitCode,omitempty"`
	Output      string             `json:"output,omitempty"`
	FilePath    string             `json:"filePath,omitempty"`
	OldString   string             `json:"oldString,omitempty"`
	NewString   string             `json:"newString,omitempty"`
	Content     string             `json:"content,omitempty"`
	Query       string             `json:"query,omitempty"`
	URL         string             `json:"url,omitempty"`
	SubAgentID  string             `json:"subAgentId,omitempty"`
	Description string             `json:"description,omitempty"`
	RawInput    map[string]any     `json:"rawInput,omitempty"`
	// Pictures are what the tool returned besides text, such as a screenshot.
	Pictures []ToolPicture `json:"pictures,omitempty"`
}

// ToolPicture is a picture a tool returned. The host keeps the picture itself, which FileBeginMeta.Picture downloads by its ID, so that a conversation stays small. Width and Height are in pixels.
type ToolPicture struct {
	ID     string `json:"id"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// TodoItem is a single task entry emitted by a session's todo/plan tool.
type TodoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"` // "pending" | "in_progress" | "completed"
}

// TimelineItem is the payload of a single row in a session's timeline.
type TimelineItem struct {
	Type              TimelineItemType    `json:"type"`
	ID                string              `json:"id,omitempty"`
	TurnID            string              `json:"turnId,omitempty"`
	ProviderMessageID string              `json:"providerMessageId,omitempty"`
	Text              string              `json:"text,omitempty"`
	Attachments       []SessionAttachment `json:"attachments,omitempty"`
	// Tool call fields
	CallID     string          `json:"callId,omitempty"`
	ToolName   string          `json:"toolName,omitempty"`
	ToolStatus ToolCallStatus  `json:"toolStatus,omitempty"`
	Detail     *ToolCallDetail `json:"detail,omitempty"`
	// Todo fields
	Todos []TodoItem `json:"todos,omitempty"`
	// Error / notification / switch fields
	ErrorCode string `json:"errorCode,omitempty"`
	// Stall details an ErrorCodeTurnStalled row.
	Stall *TurnStall `json:"stall,omitempty"`
	// Repeat details an ErrorCodeTurnRepeated row.
	Repeat *TurnRepeat `json:"repeat,omitempty"`
	// Limit details an ErrorCodeTurnLimit row, or a warning notification row of a turn nearing its limit.
	Limit *TurnLimit `json:"limit,omitempty"`
	// Retry details a warning notification row of a turn that is tried again after a passing failure.
	Retry    *TurnRetry `json:"retry,omitempty"`
	Severity string     `json:"severity,omitempty"` // "info" | "warning" | "error"
	// Handover details a TimelineModelBackup row.
	Handover     *ModelHandover `json:"handover,omitempty"`
	FromProvider string         `json:"fromProvider,omitempty"`
	ToProvider   string         `json:"toProvider,omitempty"`
	// Checkpoint & per-turn metrics. CheckpointRef is the working tree when the turn started; the same row gets EndCheckpointRef and TurnDiff once the turn ends, so the turn's start and end snapshots stay together on the row that opened it.
	CheckpointRef    string        `json:"checkpointRef,omitempty"`
	EndCheckpointRef string        `json:"endCheckpointRef,omitempty"`
	TurnDiff         *TurnDiffStat `json:"turnDiff,omitempty"`
	TurnDurationMs   int64         `json:"turnDurationMs,omitempty"`
	TurnModel        string        `json:"turnModel,omitempty"`
	TurnUsage        *SessionUsage `json:"turnUsage,omitempty"`
	// Streaming flag
	Streaming bool `json:"streaming,omitempty"`
	// Plugin card fields (Type == TimelinePlugin)
	PluginID   string         `json:"pluginId,omitempty"`
	Title      string         `json:"title,omitempty"`
	PluginData map[string]any `json:"pluginData,omitempty"`
	// Visual fields (Type == TimelineVisual): the HTML visual a session published with render_visual, stored at VisualPath(VisualID) in the workspace and titled by Title.
	VisualID     string `json:"visualId,omitempty"`
	VisualHeight int    `json:"visualHeight,omitempty"`
	// Goal details a TimelineGoalTurn or TimelineGoalAchieved row.
	Goal *TimelineGoal `json:"goal,omitempty"`
	// AutoReview details a TimelineAutoReview row.
	AutoReview *AutoReview `json:"autoReview,omitempty"`
	// Compaction details a TimelineCompaction row.
	Compaction *CompactionDetail `json:"compaction,omitempty"`
	// Cancel details a TimelinePromptCanceled row.
	Cancel *PromptCancel `json:"cancel,omitempty"`
	// Restack details a TimelineRestack row.
	Restack *Restack `json:"restack,omitempty"`
	// Interrupted is the reason of a TimelineTurnInterrupted row.
	Interrupted string `json:"interrupted,omitempty"`
}

// TurnDiffStat summarizes what one session turn changed in its checkout, between its start and end checkpoints.
type TurnDiffStat struct {
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
	Files     int `json:"files"`
	// SharedWorktree reports that another session ran in the same checkout during the turn, so the diff includes that session's edits too.
	SharedWorktree bool `json:"sharedWorktree,omitempty"`
}

// TimelineRow is a daemon-owned persisted row in a session's append-only timeline.
type TimelineRow struct {
	SessionID string       `json:"sessionId"`
	Epoch     int          `json:"epoch"`
	Sequence  int64        `json:"sequence"`
	Retired   bool         `json:"retired,omitempty"`
	Timestamp time.Time    `json:"timestamp"`
	Item      TimelineItem `json:"item"`
}

// SessionStreamEventType classifies real-time events streamed from a session.
type SessionStreamEventType string

const (
	StreamThreadStarted       SessionStreamEventType = "thread_started"
	StreamTurnStarted         SessionStreamEventType = "turn_started"
	StreamTurnCompleted       SessionStreamEventType = "turn_completed"
	StreamTurnFailed          SessionStreamEventType = "turn_failed"
	StreamTurnCanceled        SessionStreamEventType = "turn_canceled"
	StreamTimeline            SessionStreamEventType = "timeline"
	StreamPermissionRequested SessionStreamEventType = "permission_requested"
	StreamPermissionResolved  SessionStreamEventType = "permission_resolved"
	StreamQuestionRequested   SessionStreamEventType = "question_requested"
	StreamQuestionResolved    SessionStreamEventType = "question_resolved"
	StreamAttentionRequired   SessionStreamEventType = "attention_required"
)

// SessionStreamEvent is pushed over WebSocket to subscribers of a session.
type SessionStreamEvent struct {
	Type       SessionStreamEventType    `json:"type"`
	SessionID  string                    `json:"sessionId"`
	TurnID     string                    `json:"turnId,omitempty"`
	Row        *TimelineRow              `json:"row,omitempty"`
	Delta      string                    `json:"delta,omitempty"`
	Permission *SessionPermissionRequest `json:"permission,omitempty"`
	Question   *SessionQuestionRequest   `json:"question,omitempty"`
	Usage      *SessionUsage             `json:"usage,omitempty"`
	Error      string                    `json:"error,omitempty"`
	Reason     string                    `json:"reason,omitempty"`
	Timestamp  time.Time                 `json:"timestamp"`
	// SubagentID routes a subagent_timeline row to a provider subagent's own timeline instead of the parent's.
	SubagentID string `json:"subagentId,omitempty"`
}
