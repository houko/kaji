package protocol

import (
	"encoding/json"
	"time"
)

// Plugin runtime: long-running plugin processes, plugin RPC subscriptions, logs, notifications, timeline cards, and managed git/npm sources.
const (
	MsgPluginLogsReq             = "plugin.logs.get.request"
	MsgPluginLogsResp            = "plugin.logs.get.response"
	MsgPluginReloadReq           = "plugin.reload.request"
	MsgPluginReloadResp          = "plugin.reload.response"
	MsgPluginSourceInstallReq    = "plugin.source.install.request"
	MsgPluginSourceInstallResp   = "plugin.source.install.response"
	MsgPluginUpdatePreviewReq    = "plugin.update.preview.request"
	MsgPluginUpdatePreviewResp   = "plugin.update.preview.response"
	MsgPluginUpdateApplyReq      = "plugin.update.apply.request"
	MsgPluginUpdateApplyResp     = "plugin.update.apply.response"
	MsgPluginRPCSubscribeReq     = "plugin.rpc.subscribe.request"
	MsgPluginRPCSubscribeResp    = "plugin.rpc.subscribe.response"
	MsgPluginRPCUnsubscribeReq   = "plugin.rpc.unsubscribe.request"
	MsgPluginRPCUnsubscribeResp  = "plugin.rpc.unsubscribe.response"
	MsgPluginRPCEvent            = "plugin.rpc.event"
	MsgPluginRPCClosedEvent      = "plugin.rpc.closed"
	MsgPluginNotificationEvent   = "plugin.notification"
	MsgPluginListChangedEvent    = "plugin.list.changed"
	MsgPluginGlobalSetReq        = "plugin.global.set.request"
	MsgPluginGlobalSetResp       = "plugin.global.set.response"
	MsgSessionTimelineAppendReq  = "session.timeline.append.request"
	MsgSessionTimelineAppendResp = "session.timeline.append.response"
)

// Plugin process states reported in PluginManifest.Status.
const (
	PluginStatusRunning  = "running"
	PluginStatusStarting = "starting"
	PluginStatusStopped  = "stopped"
	PluginStatusFailed   = "failed"
	PluginStatusDisabled = "disabled"
)

// DefaultPluginHookPriority is the priority of a plugin hook its manifest gives none (see PluginManifest.HookPriorities).
const DefaultPluginHookPriority = 100

// Sources of the prompt that starts a turn, as session.turn.before reports it: the user, the user's queued message, the session's goal, a schedule run, another session, a session.turn.after continue, and the daemon resending a prompt after an account usage limit reset.
const (
	PluginTurnSourceUser     = "user"
	PluginTurnSourceQueue    = "queue"
	PluginTurnSourceGoal     = "goal"
	PluginTurnSourceSchedule = "schedule"
	PluginTurnSourceSession  = "session"
	PluginTurnSourcePlugin   = "plugin"
	PluginTurnSourceResume   = "resume"
)

// Decisions a plugin answers tool.permission.before with.
const (
	PluginPermissionAllow = "allow"
	PluginPermissionDeny  = "deny"
	PluginPermissionAsk   = "ask"
)

// PluginHook is one lifecycle hook a plugin answers and its priority among the hook's participants.
type PluginHook struct {
	Name     string `json:"name"`
	Priority int    `json:"priority"`
}

// PromptCancel details a TimelinePromptCanceled row: the plugin's reason, and whether the prompt goes back to the composer it was sent from (a user's own message).
type PromptCancel struct {
	Reason           string `json:"reason,omitempty"`
	ReturnToComposer bool   `json:"returnToComposer,omitempty"`
}

// PluginServerSpec declares a plugin's long-running server process. Command is an argv array run from the plugin directory without a shell.
type PluginServerSpec struct {
	Command []string          `json:"command" yaml:"command"`
	Env     map[string]string `json:"env,omitempty" yaml:"env,omitempty"`
}

// PluginSettingField is one entry of a plugin settings schema rendered as a form.
type PluginSettingField struct {
	Key         string   `json:"key" yaml:"key"`
	Label       string   `json:"label,omitempty" yaml:"label,omitempty"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Type        string   `json:"type,omitempty" yaml:"type,omitempty"` // "string" | "secret" | "boolean" | "number" | "select"
	Default     any      `json:"default,omitempty" yaml:"default,omitempty"`
	Options     []string `json:"options,omitempty" yaml:"options,omitempty"`
}

// PluginPanel is a declarative panel: the app calls Method through plugin RPC and renders the returned PluginView.
type PluginPanel struct {
	ID     string `json:"id" yaml:"id"`
	Title  string `json:"title" yaml:"title"`
	Icon   string `json:"icon,omitempty" yaml:"icon,omitempty"`
	Method string `json:"method" yaml:"method"`
}

// PluginButton is a declarative action: it invokes a plugin RPC method, or runs a plugin slash command when Command is set.
type PluginButton struct {
	ID      string         `json:"id" yaml:"id"`
	Label   string         `json:"label" yaml:"label"`
	Icon    string         `json:"icon,omitempty" yaml:"icon,omitempty"`
	Method  string         `json:"method,omitempty" yaml:"method,omitempty"`
	Params  map[string]any `json:"params,omitempty" yaml:"params,omitempty"`
	Command string         `json:"command,omitempty" yaml:"command,omitempty"`
}

// PluginTheme maps palette role names (background, surface, text, accent, ...) to CSS colors for each appearance.
type PluginTheme struct {
	ID    string            `json:"id" yaml:"id"`
	Name  string            `json:"name" yaml:"name"`
	Light map[string]string `json:"light,omitempty" yaml:"light,omitempty"`
	Dark  map[string]string `json:"dark,omitempty" yaml:"dark,omitempty"`
}

// PluginView is the declarative view model a panel method returns.
type PluginView struct {
	Title  string            `json:"title,omitempty"`
	Blocks []PluginViewBlock `json:"blocks"`
}

// PluginViewBlock is one row of a PluginView: heading, text, kv, code, link, button, or divider.
type PluginViewBlock struct {
	Type   string            `json:"type"`
	Text   string            `json:"text,omitempty"`
	Value  string            `json:"value,omitempty"`
	URL    string            `json:"url,omitempty"`
	Action *PluginViewAction `json:"action,omitempty"`
}

// PluginViewAction is the plugin RPC call a button block runs.
type PluginViewAction struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params,omitempty"`
}

// PluginInstallation records where a managed plugin source came from and which revision is installed.
type PluginInstallation struct {
	Kind        string    `json:"kind" yaml:"kind"` // "directory" | "git" | "npm"
	Spec        string    `json:"spec,omitempty" yaml:"spec,omitempty"`
	Remote      string    `json:"remote,omitempty" yaml:"remote,omitempty"`
	Ref         string    `json:"ref,omitempty" yaml:"ref,omitempty"`
	Subdir      string    `json:"subdir,omitempty" yaml:"subdir,omitempty"`
	Package     string    `json:"package,omitempty" yaml:"package,omitempty"`
	Revision    string    `json:"revision,omitempty" yaml:"revision,omitempty"`
	Root        string    `json:"root,omitempty" yaml:"root,omitempty"`
	InstalledAt time.Time `json:"installedAt" yaml:"installedAt"`
}

// PluginLogEntry is one line of a plugin's in-memory output tail.
type PluginLogEntry struct {
	Time   time.Time `json:"time"`
	Stream string    `json:"stream"` // "stdout" | "stderr" | "kaji"
	Text   string    `json:"text"`
}

// PluginLogsRequest asks for a plugin's recent output.
type PluginLogsRequest struct {
	PluginID string `json:"pluginId"`
	Limit    int    `json:"limit,omitempty"`
}

// PluginSourceInstallRequest installs a plugin from a directory, git:owner/repo[:subdir], a Git URL, or npm:package[@version].
type PluginSourceInstallRequest struct {
	Source string `json:"source"`
	ID     string `json:"id,omitempty"`
	Ref    string `json:"ref,omitempty"`
}

// PluginUpdatePreviewRequest previews updates for one plugin, or for all managed plugins when PluginID is empty.
type PluginUpdatePreviewRequest struct {
	PluginID string `json:"pluginId,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Version  string `json:"version,omitempty"`
}

// PluginUpdateProposal is the exact reviewed change an apply request performs.
type PluginUpdateProposal struct {
	PluginID         string `json:"pluginId"`
	Kind             string `json:"kind"`
	ExpectedRevision string `json:"expectedRevision"`
	TargetRevision   string `json:"targetRevision"`
	TargetRef        string `json:"targetRef,omitempty"`
	TargetVersion    string `json:"targetVersion,omitempty"`
}

// PluginUpdatePreview is the outcome of checking one plugin for updates.
type PluginUpdatePreview struct {
	PluginID string                `json:"pluginId"`
	Kind     string                `json:"kind"`
	Outcome  string                `json:"outcome"` // "up_to_date" | "available" | "unsupported" | "error"
	Current  string                `json:"current,omitempty"`
	Target   string                `json:"target,omitempty"`
	Error    string                `json:"error,omitempty"`
	Proposal *PluginUpdateProposal `json:"proposal,omitempty"`
}

// PluginUpdateApplyRequest applies previously previewed proposals.
type PluginUpdateApplyRequest struct {
	Proposals []PluginUpdateProposal `json:"proposals"`
}

// PluginUpdateResult is the outcome of applying one proposal.
type PluginUpdateResult struct {
	PluginID string          `json:"pluginId"`
	Outcome  string          `json:"outcome"` // "updated" | "stale" | "failed"
	Plugin   *PluginManifest `json:"plugin,omitempty"`
	Error    string          `json:"error,omitempty"`
}

// PluginRPCSubscribeRequest opens a session-owned plugin RPC subscription.
type PluginRPCSubscribeRequest struct {
	PluginID string          `json:"pluginId"`
	Method   string          `json:"method"`
	Input    json.RawMessage `json:"input,omitempty"`
}

// PluginRPCSubscribeResponse identifies the subscription its events carry.
type PluginRPCSubscribeResponse struct {
	SubscriptionID string `json:"subscriptionId"`
}

// PluginRPCEventPayload is one event pushed on a plugin RPC subscription.
type PluginRPCEventPayload struct {
	SubscriptionID string          `json:"subscriptionId"`
	PluginID       string          `json:"pluginId"`
	Event          json.RawMessage `json:"event"`
}

// PluginRPCClosedPayload reports that a plugin RPC subscription ended.
type PluginRPCClosedPayload struct {
	SubscriptionID string `json:"subscriptionId"`
	PluginID       string `json:"pluginId"`
	Error          string `json:"error,omitempty"`
}

// PluginNotificationOpen is the target a client opens when the notification is tapped.
type PluginNotificationOpen struct {
	Type        string            `json:"type"` // "session" | "workspace" | "screen"
	SessionID   string            `json:"sessionId,omitempty"`
	WorkspaceID string            `json:"workspaceId,omitempty"`
	ScreenID    string            `json:"screenId,omitempty"`
	Params      map[string]string `json:"params,omitempty"`
}

// PluginNotification is a rate-limited, deduplicated notification sent by a plugin.
type PluginNotification struct {
	NotificationID string                  `json:"notificationId"`
	PluginID       string                  `json:"pluginId"`
	ServerID       string                  `json:"serverId,omitempty"`
	Key            string                  `json:"key,omitempty"`
	Title          string                  `json:"title"`
	Body           string                  `json:"body,omitempty"`
	Open           *PluginNotificationOpen `json:"open,omitempty"`
	Data           map[string]any          `json:"data,omitempty"`
	CreatedAt      time.Time               `json:"createdAt"`
}

// PluginGlobalSetRequest flips DaemonConfig.PluginsEnabled at runtime.
type PluginGlobalSetRequest struct {
	Enabled bool `json:"enabled"`
}

// SessionTimelineAppendRequest appends a plugin card to a session timeline.
type SessionTimelineAppendRequest struct {
	SessionID string         `json:"sessionId"`
	PluginID  string         `json:"pluginId"`
	Title     string         `json:"title,omitempty"`
	Text      string         `json:"text,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}
