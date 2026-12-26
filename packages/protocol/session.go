package protocol

import (
	"crypto/sha256"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

// SessionStatus represents the lifecycle state machine of a managed session.
// initializing -> idle <-> running -> error -> closed
type SessionStatus string

const (
	SessionStatusInitializing SessionStatus = "initializing"
	SessionStatusIdle         SessionStatus = "idle"
	SessionStatusRunning      SessionStatus = "running"
	SessionStatusError        SessionStatus = "error"
	SessionStatusClosed       SessionStatus = "closed"
)

// ProviderStatus reports whether an agent provider CLI/service is ready.
type ProviderStatus string

const (
	ProviderStatusReady       ProviderStatus = "ready"
	ProviderStatusLoading     ProviderStatus = "loading"
	ProviderStatusError       ProviderStatus = "error"
	ProviderStatusUnavailable ProviderStatus = "unavailable"
)

// McpServerConfig describes a stdio, http, or sse MCP server passed to providers.
type McpServerConfig struct {
	Type       string            `json:"type"` // "stdio" | "http" | "sse"
	Command    string            `json:"command,omitempty"`
	Args       []string          `json:"args,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	URL        string            `json:"url,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	AlwaysLoad bool              `json:"alwaysLoad,omitempty"`
}

// SessionMode describes a permission/execution mode supported by a provider.
type SessionMode struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
	ColorTier   string `json:"colorTier,omitempty"`
}

// AgentSelectOption is a selectable choice such as thinking effort.
type AgentSelectOption struct {
	ID          string         `json:"id"`
	Label       string         `json:"label"`
	Description string         `json:"description,omitempty"`
	IsDefault   bool           `json:"isDefault,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// AgentModelDefinition describes a model exposed by a provider.
type AgentModelDefinition struct {
	Provider                string              `json:"provider"`
	ID                      string              `json:"id"`
	Aliases                 []string            `json:"aliases,omitempty"`
	IsSelectable            bool                `json:"isSelectable,omitempty"`
	Label                   string              `json:"label"`
	Description             string              `json:"description,omitempty"`
	IsDefault               bool                `json:"isDefault,omitempty"`
	ContextWindowMaxTokens  int                 `json:"contextWindowMaxTokens,omitempty"`
	ThinkingOptions         []AgentSelectOption `json:"thinkingOptions,omitempty"`
	DefaultThinkingOptionID string              `json:"defaultThinkingOptionId,omitempty"`
	Legacy                  bool                `json:"legacy,omitempty"`
	Metadata                map[string]any      `json:"metadata,omitempty"`
}

// ProviderSnapshotEntry describes a provider and its available models and modes.
type ProviderSnapshotEntry struct {
	Provider        string                 `json:"provider"`
	Status          ProviderStatus         `json:"status"`
	Enabled         bool                   `json:"enabled"`
	Source          string                 `json:"source,omitempty"` // "builtin" | "custom" | "plugin"
	BinaryPath      string                 `json:"binaryPath,omitempty"`
	Version         string                 `json:"version,omitempty"`
	InstallCommand  string                 `json:"installCommand,omitempty"`
	UpdateAvailable bool                   `json:"updateAvailable,omitempty"`
	LatestVersion   string                 `json:"latestVersion,omitempty"`
	Error           string                 `json:"error,omitempty"`
	Models          []AgentModelDefinition `json:"models,omitempty"`
	Modes           []SessionMode          `json:"modes,omitempty"`
	FetchedAt       string                 `json:"fetchedAt,omitempty"`
	Label           string                 `json:"label,omitempty"`
	Description     string                 `json:"description,omitempty"`
	DocsURL         string                 `json:"docsUrl,omitempty"`
	DefaultModeID   string                 `json:"defaultModeId,omitempty"`
	ShownModels     []string               `json:"shownModels,omitempty"`
	Extends         string                 `json:"extends,omitempty"`
	// AccountDir is the folder of a profile that signs in to an account of its own, as the configuration writes it.
	AccountDir   string               `json:"accountDir,omitempty"`
	Controls     []AgentOptionControl `json:"controls,omitempty"`
	CatalogError string               `json:"catalogError,omitempty"`
	// ModelsComplete says that a session runs none but the listed models. Without it, as from an older daemon, a model that is not listed may still run.
	ModelsComplete bool `json:"modelsComplete,omitempty"`
	// CatalogPending says that the provider has not reported its own models and modes yet, so the listed ones only stand in for them.
	CatalogPending bool `json:"catalogPending,omitempty"`
	// ProjectCatalog says that the listed models and modes are those of a session outside any project, and that the configuration of a project can add its own (see ProviderTargetRequest.Cwd).
	ProjectCatalog bool `json:"projectCatalog,omitempty"`
	// Steers says that a message can join a running turn of this provider. A daemon older than the field leaves it false.
	Steers bool `json:"steers,omitempty"`
}

// AgentCapabilityFlags advertises what a provider supports.
type AgentCapabilityFlags struct {
	SupportsStreaming          bool `json:"supportsStreaming"`
	SupportsSessionPersistence bool `json:"supportsSessionPersistence"`
	SupportsSessionListing     bool `json:"supportsSessionListing,omitempty"`
	SupportsDynamicModes       bool `json:"supportsDynamicModes"`
	SupportsMcpServers         bool `json:"supportsMcpServers"`
	SupportsReasoningStream    bool `json:"supportsReasoningStream"`
	SupportsToolInvocations    bool `json:"supportsToolInvocations"`
	SupportsRewindConversation bool `json:"supportsRewindConversation,omitempty"`
	SupportsRewindFiles        bool `json:"supportsRewindFiles,omitempty"`
	SupportsRewindBoth         bool `json:"supportsRewindBoth,omitempty"`
	// SupportsCompaction reports that the provider can compact its own session context (/compact).
	SupportsCompaction bool `json:"supportsCompaction,omitempty"`
}

// SessionPersistenceHandle identifies a provider-native session for resume.
type SessionPersistenceHandle struct {
	Provider          string         `json:"provider"`
	ProviderSessionID string         `json:"providerSessionId"`
	NativeHandle      string         `json:"nativeHandle,omitempty"`
	Metadata          map[string]any `json:"metadata,omitempty"`
}

// SessionUsage captures token and cost metrics of a turn. The tokens are those of all requests the turn made; TotalCostUSD is a running total that goes on over turns.
type SessionUsage struct {
	// InputTokens leaves out what the model read from its cache, which CachedInputTokens counts and which costs a fraction of it.
	InputTokens            int     `json:"inputTokens,omitempty"`
	CachedInputTokens      int     `json:"cachedInputTokens,omitempty"`
	OutputTokens           int     `json:"outputTokens,omitempty"`
	TotalCostUSD           float64 `json:"totalCostUsd,omitempty"`
	ContextWindowMaxTokens int     `json:"contextWindowMaxTokens,omitempty"`
	ContextWindowUsed      int     `json:"contextWindowUsedTokens,omitempty"`
}

// SessionMetric is a provider-owned label/value row.
type SessionMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"` // "default" | "ok" | "warning" | "danger"
}

// SessionConfig configures how a session is created or updated.
type SessionConfig struct {
	Rules          []AppliedRule `json:"rules,omitempty"`
	Provider       string        `json:"provider"`
	Model          string        `json:"model,omitempty"`
	Mode           string        `json:"mode,omitempty"`
	ThinkingOption string        `json:"thinkingOption,omitempty"`
	Title          string        `json:"title,omitempty"`
	// TitleSource overrides who Title counts as set by; empty means TitleSourceUser when Title is set and TitleSourceAuto otherwise.
	TitleSource     TitleSource                `json:"titleSource,omitempty"`
	SystemPrompt    string                     `json:"systemPrompt,omitempty"`
	McpServers      map[string]McpServerConfig `json:"mcpServers,omitempty"`
	InjectKajiTools bool                       `json:"injectKajiTools,omitempty"`
	ParentSessionID string                     `json:"parentSessionId,omitempty"`
	Labels          map[string]string          `json:"labels,omitempty"`
	ProviderOptions map[string]any             `json:"providerOptions,omitempty"`
	// Env sets extra environment variables on the session's provider processes. It is kept in daemon memory only and never broadcast.
	Env map[string]string `json:"env,omitempty"`
	// ProfileID names, by ID or name, the session profile a new session starts from. The daemon fills in the provider, model, mode, thinking level and options the request leaves out, puts the profile's prompt ahead of SystemPrompt and adds its MCP servers.
	ProfileID string `json:"profileId,omitempty"`
	// NoRules starts the session without the user's rules, so that it judges on its own.
	NoRules bool `json:"noRules,omitempty"`
}

// SessionAttachment represents a file, image, or review context attached to a prompt.
type SessionAttachment struct {
	Type     string `json:"type"` // "file" | "image" | "review" | "uploaded_file"
	Name     string `json:"name,omitempty"`
	Path     string `json:"path,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"` // base64 or text content
	// Forge item fields, set when Type is AttachmentForgeIssue or AttachmentForgeChangeRequest. Name carries the title and Data the body.
	Forge       string `json:"forge,omitempty"`
	Number      int    `json:"number,omitempty"`
	URL         string `json:"url,omitempty"`
	ProjectPath string `json:"projectPath,omitempty"`
	BaseBranch  string `json:"baseBranch,omitempty"`
	HeadBranch  string `json:"headBranch,omitempty"`
}

// PermissionDecision is the user's answer to a tool permission prompt.
type PermissionDecision string

const (
	PermissionAllowOnce   PermissionDecision = "allow_once"
	PermissionAllowAlways PermissionDecision = "allow_always"
	PermissionDeny        PermissionDecision = "deny"
)

// What an allow_always answer covers from then on. PermissionScopeTool is every later use of the tool, whatever it runs, and what an answer without a scope means. PermissionScopeCommand is the rules the request offers as AlwaysRules, and the tool when it offers none.
const (
	PermissionScopeTool    = "tool"
	PermissionScopeCommand = "command"
)

// PermissionRule is something the user allowed for the rest of a session. It covers either Tool, whatever it runs, or Command, whichever tool runs it: what a shell command does, such as "go test" or "git commit", with any arguments, or with Exact that one command text.
type PermissionRule struct {
	ID      string `json:"id,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Command string `json:"command,omitempty"`
	Exact   bool   `json:"exact,omitempty"`
}

const (
	MsgSessionPermissionRuleRemoveReq  = "session.permission_rule.remove.request"
	MsgSessionPermissionRuleRemoveResp = "session.permission_rule.remove.response"
)

// PermissionRuleRemoveRequest takes back one of a session's PermissionRules, or all of them without a RuleID.
type PermissionRuleRemoveRequest struct {
	SessionID string `json:"sessionId"`
	RuleID    string `json:"ruleId,omitempty"`
}

// PermissionRuleRemoveResponse returns the session after the change.
type PermissionRuleRemoveResponse struct {
	Session SessionSnapshot `json:"session"`
}

// PermissionRulesText is the commands of rules in one line, e.g. "go vet, go test".
func PermissionRulesText(rules []PermissionRule) string {
	var b strings.Builder
	for i, r := range rules {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(r.Command)
	}
	return b.String()
}

// SessionPermissionRequest represents a pending tool approval from a running session.
type SessionPermissionRequest struct {
	ID          string         `json:"id"`
	SessionID   string         `json:"sessionId"`
	ToolName    string         `json:"toolName"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	Command     string         `json:"command,omitempty"`
	FilePath    string         `json:"filePath,omitempty"`
	Input       map[string]any `json:"input,omitempty"`
	CreatedAt   time.Time      `json:"createdAt"`
	Resolved    bool           `json:"resolved,omitempty"`
	Decision    string         `json:"decision,omitempty"`
	// AutoReview is set when auto mode handed the request to the user, with the reviewer's reason or its unavailability.
	AutoReview *AutoReview `json:"autoReview,omitempty"`
	// AlwaysRules are what an allow_always answer with PermissionScopeCommand adds to the session's PermissionRules.
	AlwaysRules []PermissionRule `json:"alwaysRules,omitempty"`
}

// SessionQuestionOption represents a selectable choice in a structured session question.
type SessionQuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// SessionQuestionItem is one question inside an AskUserQuestion or PlanApproval prompt.
type SessionQuestionItem struct {
	Header      string                  `json:"header,omitempty"`
	Question    string                  `json:"question"`
	MultiSelect bool                    `json:"multiSelect,omitempty"`
	Options     []SessionQuestionOption `json:"options,omitempty"`
	// OptionsOnly means the session takes one of Options and no answer in the user's own words. A daemon that does not know it leaves it out.
	OptionsOnly bool `json:"optionsOnly,omitempty"`
}

// QuestionNotes is the key in QuestionAnswerRequest.Answers for text typed beside a form's questions instead of as the answer to one of them.
const QuestionNotes = "Notes"

// SessionQuestionRequest represents a pending structured question or plan approval card.
type SessionQuestionRequest struct {
	ID        string                `json:"id"`
	SessionID string                `json:"sessionId"`
	Kind      string                `json:"kind"` // "question" | "plan"
	Title     string                `json:"title,omitempty"`
	PlanText  string                `json:"planText,omitempty"`
	Questions []SessionQuestionItem `json:"questions,omitempty"`
	CreatedAt time.Time             `json:"createdAt"`
	Resolved  bool                  `json:"resolved,omitempty"`
}

// QuestionAnswerRequest submits the user's structured answers to a SessionQuestionRequest.
type QuestionAnswerRequest struct {
	SessionID  string            `json:"sessionId"`
	QuestionID string            `json:"questionId"`
	Approved   bool              `json:"approved,omitempty"`
	Answers    map[string]string `json:"answers,omitempty"`
	Feedback   string            `json:"feedback,omitempty"`
	// Attachments are files the user attached to an answer, keyed as Answers are (the question's header, else its text). Each is a file uploaded into the session's working directory (Path) or, from a client that cannot upload, its base64 Data, which the daemon saves there; the session receives the saved paths with the answer.
	Attachments map[string][]SessionAttachment `json:"attachments,omitempty"`
}

// MaxQuestionAttachments bounds the files attached to one question answer.
const MaxQuestionAttachments = 100

// AttachmentUploadDir is the workspace-relative directory that attachments are uploaded into. The daemon keeps it out of git.
const AttachmentUploadDir = ".kaji/uploads"

// maxUploadName bounds the bytes of an uploaded file's name. Most file systems take 255, but one that encrypts names may take no more than 143.
const maxUploadName = 140

// AttachmentUploadPath is where an attachment named name is uploaded, relative to the session's working directory. A name too long for a file keeps its start and its extension, with a digest between them that tells it from others that start alike.
func AttachmentUploadPath(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if len(name) > maxUploadName {
		ext := path.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		sum := sha256.Sum256([]byte(name))
		end := fmt.Sprintf("-%x%s", sum[:4], ext)
		cut := maxUploadName - len(end)
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = name[:cut] + end
	}
	return path.Join(AttachmentUploadDir, name)
}

// QueuedMessage is a follow-up prompt waiting for the current turn to complete.
type QueuedMessage struct {
	ID          string              `json:"id"`
	Text        string              `json:"text"`
	Attachments []SessionAttachment `json:"attachments,omitempty"`
	CreatedAt   time.Time           `json:"createdAt"`
	// ClientMessageID becomes the user timeline row ID once the queued prompt is dispatched.
	ClientMessageID string `json:"clientMessageId,omitempty"`
	// Source marks a queued message sent by another session or by the daemon.
	Source *SessionMessageSource `json:"source,omitempty"`
	// TurnStallMinutes carries the sender's stall limit override to the turn the queued prompt starts.
	TurnStallMinutes *int `json:"turnStallMinutes,omitempty"`
}

// SessionSnapshot is the daemon's authoritative view of a managed session.
type SessionSnapshot struct {
	Rules              []AppliedRule              `json:"rules,omitempty"`
	ID                 string                     `json:"id"`
	WorkspaceID        string                     `json:"workspaceId"`
	ProjectID          string                     `json:"projectId,omitempty"`
	Cwd                string                     `json:"cwd"`
	Title              string                     `json:"title"`
	TitleSource        TitleSource                `json:"titleSource,omitempty"`
	Provider           string                     `json:"provider"`
	Model              string                     `json:"model,omitempty"`
	Mode               string                     `json:"mode,omitempty"`
	ThinkingOption     string                     `json:"thinkingOption,omitempty"`
	Status             SessionStatus              `json:"status"`
	ActiveTurnID       string                     `json:"activeTurnId,omitempty"`
	ParentSessionID    string                     `json:"parentSessionId,omitempty"`
	Archived           bool                       `json:"archived,omitempty"`
	AttentionRequired  bool                       `json:"attentionRequired,omitempty"`
	AttentionReason    string                     `json:"attentionReason,omitempty"`
	AttentionTimestamp *time.Time                 `json:"attentionTimestamp,omitempty"`
	LastError          string                     `json:"lastError,omitempty"`
	Persistence        *SessionPersistenceHandle  `json:"persistence,omitempty"`
	Usage              *SessionUsage              `json:"usage,omitempty"`
	Metrics            []SessionMetric            `json:"metrics,omitempty"`
	PendingPermissions []SessionPermissionRequest `json:"pendingPermissions,omitempty"`
	PendingQuestions   []SessionQuestionRequest   `json:"pendingQuestions,omitempty"`
	QueuedMessages     []QueuedMessage            `json:"queuedMessages,omitempty"`
	Labels             map[string]string          `json:"labels,omitempty"`
	ProviderOptions    map[string]any             `json:"providerOptions,omitempty"`
	Epoch              int                        `json:"epoch"`
	LastSequence       int64                      `json:"lastSequence"`
	Sequence           int64                      `json:"sequence"`
	CreatedAt          time.Time                  `json:"createdAt"`
	UpdatedAt          time.Time                  `json:"updatedAt"`
	// TurnStartedAt is when the active turn started, on the clock of the session's host; nil between turns and from daemons that do not say.
	TurnStartedAt *time.Time `json:"turnStartedAt,omitempty"`
	// Activity is what the running turn does at the moment; empty between turns, while it does nothing more specific than ActivityWorking, and from daemons that do not say. SessionActivity reads it together with the rest of the snapshot.
	Activity ActivityKind `json:"activity,omitempty"`
	// BackgroundWork is the live inventory of work the session keeps running outside its foreground turn; it is never restored across daemon restarts.
	BackgroundWork []BackgroundWorkItem `json:"backgroundWork,omitempty"`
	// ProviderSubagents are subagents spawned inside the provider harness, oldest first.
	ProviderSubagents []ProviderSubagent `json:"providerSubagents,omitempty"`
	// WaitingOn is what a session without a running turn still waits for, so its last turn was not the end of its work; nil while it works and once it is done.
	WaitingOn *SessionWaitingOn `json:"waitingOn,omitempty"`
	// UsageLimit is set while the last turn's failure is an account usage limit; it clears when the next turn starts.
	UsageLimit *SessionUsageLimit `json:"usageLimit,omitempty"`
	// Goal is the objective the daemon keeps the session working toward (goal mode); nil when the session has no goal.
	Goal *SessionGoal `json:"goal,omitempty"`
	// Progress is what the session says about its work, and what its to-do list shows; nil while neither says anything.
	Progress *SessionProgress `json:"progress,omitempty"`
	// Limits holds the session's own turn limits, cost cap and budget, the cost Kaji counted for it and the limit it is stopped by; nil when none was ever set or counted.
	Limits *SessionLimits `json:"limits,omitempty"`
	// LastUserText and LastAssistantText preview the latest prompt and the latest finished reply (PreviewText), for inbox rows and cards.
	LastUserText      string `json:"lastUserText,omitempty"`
	LastAssistantText string `json:"lastAssistantText,omitempty"`
	// Recap is the latest one the session got; read it through CurrentRecap, as the session may have gone on since.
	Recap *SessionRecap `json:"recap,omitempty"`
	// SideChatOf is set on a side chat: a quick conversation beside session SideChatOf (also its ParentSessionID), seeded with that session's context, kept out of session lists and archived or deleted with it.
	SideChatOf string `json:"sideChatOf,omitempty"`
	// ReadOnly holds a side chat to reading, whatever its Mode would allow: it changes no files and runs no commands that could. The user lifts it with UpdateSessionRequest.ReadOnly.
	ReadOnly bool `json:"readOnly,omitempty"`
	// MoveProposal is a move to another host the session asked for, waiting on the user's confirmation.
	MoveProposal *SessionMoveProposal `json:"moveProposal,omitempty"`
	// RuleProposals are rules for the project's later sessions that the session offers, waiting on the user, oldest first.
	RuleProposals []RuleProposal `json:"ruleProposals,omitempty"`
	// AutoCompact overrides the daemon's auto-compact default for this session; nil follows it.
	AutoCompact *AutoCompactSetting `json:"autoCompact,omitempty"`
	// PermissionRules are what the user allowed for the rest of the session.
	PermissionRules []PermissionRule `json:"permissionRules,omitempty"`
	// LaterMessages wait for the time the user chose to send them, the earliest first.
	LaterMessages []LaterMessage `json:"laterMessages,omitempty"`
	// CompactionCount is how many times the session's provider context was compacted.
	CompactionCount int `json:"compactionCount,omitempty"`
	// Muted silences this session's notifications as Workspace.Muted does a workspace's; MutedUntil ends the mute (nil: until unmuted).
	Muted      bool       `json:"muted,omitempty"`
	MutedUntil *time.Time `json:"mutedUntil,omitempty"`
	// ProfileID and ProfileName are the session profile the session was created from, as it was called then. Later edits of the profile do not reach the session.
	ProfileID   string `json:"profileId,omitempty"`
	ProfileName string `json:"profileName,omitempty"`
	// WorkFolder is another worktree of the repository of Cwd that the session changed files in last, as one it made for itself; empty while it works in its own and from daemons that do not say.
	WorkFolder string `json:"workFolder,omitempty"`
	// Finish is set while the session is done or closed, and on one the daemon archived for that; nil from daemons that do not say.
	Finish *SessionFinish `json:"finish,omitempty"`
}

// SessionWaitingOn names what wakes a session that ended its turn to wait.
type SessionWaitingOn struct {
	// SessionIDs are the sessions whose end it is told about.
	SessionIDs []string `json:"sessionIds,omitempty"`
	// Subagents counts the provider's own subagents that go on in the background.
	Subagents int `json:"subagents,omitempty"`
	// Lock is the name of the lock it is in the queue for.
	Lock string `json:"lock,omitempty"`
}

// ProviderSessionSummary describes a historical provider session available to import/resume.
type ProviderSessionSummary struct {
	Provider          string    `json:"provider"`
	ProviderSessionID string    `json:"providerSessionId"`
	Cwd               string    `json:"cwd"`
	Title             string    `json:"title"`
	MessageCount      int       `json:"messageCount,omitempty"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// AppliedRule is an immutable copy of the instructions sent at session creation.
type AppliedRule struct {
	ID, Scope, Source, Body string
	Version                 int
	// Author names who wrote the rule, empty for the owner of the host.
	Author string `json:",omitempty"`
}
