package protocol

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Attention, presence and notification routing messages (Paseo-compatible names).
const (
	// MsgClientHeartbeat is a fire-and-forget presence report; the daemon sends no response.
	MsgClientHeartbeat = "client_heartbeat"

	MsgClearAgentAttentionReq      = "clear_agent_attention"
	MsgClearAgentAttentionResp     = "clear_agent_attention_response"
	MsgWorkspaceClearAttentionReq  = "workspace.clear_attention.request"
	MsgWorkspaceClearAttentionResp = "workspace.clear_attention.response"
	MsgWorkspaceMarkUnreadReq      = "workspace.mark_unread.request"
	MsgWorkspaceMarkUnreadResp     = "workspace.mark_unread.response"

	MsgAgentAttentionEvent    = "agent_attention_required"
	MsgTerminalAttentionEvent = "terminal_attention_required"
)

// Attention reasons carried by AgentSnapshot.AttentionReason. Permission and question prompts keep their historical "permission:<tool>" and "question:<kind>" forms; AttentionKind folds them into AttentionPermission.
const (
	AttentionFinished   = "finished"
	AttentionError      = "error"
	AttentionPermission = "permission"
)

// Terminal attention reasons.
const (
	TerminalAttentionNeedsInput = "needs_input"
	TerminalAttentionFinished   = "finished"
)

// AttentionKind maps a stored AttentionReason to "finished", "error" or "permission" ("" when none).
func AttentionKind(reason string) string {
	switch {
	case reason == AttentionFinished:
		return AttentionFinished
	case reason == AttentionError:
		return AttentionError
	case reason == AttentionPermission, strings.HasPrefix(reason, "permission:"), strings.HasPrefix(reason, "question:"):
		return AttentionPermission
	}
	return ""
}

// ClientHeartbeat reports where a client's user is looking, so the daemon can route notifications to the right device and skip the ones the user is already watching.
type ClientHeartbeat struct {
	DeviceType     string `json:"deviceType"` // "web" | "mobile" | "desktop"
	FocusedAgentID string `json:"focusedAgentId,omitempty"`
	// SplitAgentID is a second agent on screen, in Kaji's split pane beside the focused one; it counts as watched too.
	SplitAgentID           string     `json:"splitAgentId,omitempty"`
	FocusedTerminalID      string     `json:"focusedTerminalId,omitempty"`
	LastActivityAt         time.Time  `json:"lastActivityAt"`
	AppVisible             bool       `json:"appVisible"`
	AppVisibilityChangedAt *time.Time `json:"appVisibilityChangedAt,omitempty"`
}

// AgentIDList decodes either a single agent ID string or an array of IDs, as Paseo's clear_agent_attention accepts both.
type AgentIDList []string

func (l *AgentIDList) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		if one == "" {
			*l = nil
		} else {
			*l = AgentIDList{one}
		}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return errors.New("agentId must be a string or an array of strings")
	}
	*l = many
	return nil
}

// ClearAgentAttentionRequest acknowledges unread finish/error attention on one or more agents.
type ClearAgentAttentionRequest struct {
	AgentID AgentIDList `json:"agentId"`
}

// ClearAgentAttentionResponse returns the agents after their attention was cleared.
type ClearAgentAttentionResponse struct {
	AgentID AgentIDList     `json:"agentId"`
	Agents  []AgentSnapshot `json:"agents"`
}

// WorkspaceClearAttentionRequest marks every agent of the workspace as read.
type WorkspaceClearAttentionRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// WorkspaceClearAttentionResponse lists the agents whose attention was cleared.
type WorkspaceClearAttentionResponse struct {
	WorkspaceID     string   `json:"workspaceId"`
	ClearedAgentIDs []string `json:"clearedAgentIds"`
}

// WorkspaceMarkUnreadRequest restores unread attention on the workspace's most recently updated settled agent.
type WorkspaceMarkUnreadRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// WorkspaceMarkUnreadResponse names the agent that was marked unread.
type WorkspaceMarkUnreadResponse struct {
	WorkspaceID   string `json:"workspaceId"`
	MarkedAgentID string `json:"markedAgentId"`
}

// AttentionNotification is the title, body and routing data a client shows (or a push carries) for an attention event.
type AttentionNotification struct {
	Title string         `json:"title"`
	Body  string         `json:"body"`
	Data  map[string]any `json:"data,omitempty"`
	// Action, when set, is what the notification lets the user answer without opening the agent; the daemon sets it only where answering from a notification is safe (see NotificationAction).
	Action *NotificationAction `json:"action,omitempty"`
}

// AgentNotificationID names an agent's attention notification on every client and push device, so a later notification replaces it and a dismissal retires it.
func AgentNotificationID(agentID string) string { return "agent:" + agentID }

// TerminalNotificationID names a terminal's attention notification, as AgentNotificationID does an agent's.
func TerminalNotificationID(workspaceID, terminalID string) string {
	return "terminal:" + workspaceID + ":" + terminalID
}

// Notification action kinds (Cindy's notification actions).
const (
	// NotificationActionPermission offers Allow once and Deny for the one pending permission request.
	NotificationActionPermission = "permission"
	// NotificationActionQuestion offers the options of the one pending question, and a reply.
	NotificationActionQuestion = "question"
	// NotificationActionReply offers a reply to a finished agent.
	NotificationActionReply = "reply"
)

// Limits on a question notification's option buttons: past them the notification offers only a reply.
const (
	NotificationActionMaxOptions     = 8
	NotificationActionMaxOptionRunes = 80
)

// NotificationAction is the structured action a notification carries. RequestID names the permission or question it answers, so an answer to a request already resolved elsewhere does nothing (the first decision wins). OperationText is a permission's full operation, verbatim, which the notification body ends with and which a client must find unchanged on the pending request before it allows it.
type NotificationAction struct {
	Kind          string   `json:"kind"`
	RequestID     string   `json:"requestId,omitempty"`
	OperationText string   `json:"operationText,omitempty"`
	Options       []string `json:"options,omitempty"`
}

// NotificationActionCategory is the push category (Expo's categoryId) that shows a kind's buttons on mobile.
func NotificationActionCategory(kind string) string {
	switch kind {
	case NotificationActionPermission, NotificationActionQuestion, NotificationActionReply:
		return "agent-" + kind
	}
	return ""
}

// PermissionOperationText is a permission request's operation as a notification shows it in full: the command, else the file path, else "" for a request only the app can show. The daemon writing a notification and a client checking a press use this one function, so they always agree.
func PermissionOperationText(p AgentPermissionRequest) string {
	if c := strings.TrimSpace(p.Command); c != "" {
		return c
	}
	return strings.TrimSpace(p.FilePath)
}

// GlanceableOperationLimit is the longest operation a notification or a Live Activity shows in full; a longer one gets no Allow button, as the user could not read all of what they allow.
const GlanceableOperationLimit = 220

// highRiskCommand matches commands never offered to allow outside the app (Cindy's notification actions): deleting recursively or by force, running as root, rewriting history, wiping disks and piping downloads into a shell. Options may come before the subcommand and before or after the operands. These are approved in the app only.
var highRiskCommand = regexp.MustCompile(`(?i)((^|[^\w-])rm\b[^|;&]*\s["']?-(-r|-f|[a-z]*[rf])|\bfind\b[^|;&]*\s-(delete\b|exec(dir)?\s+(\S*/)?rm\b)|\bsudo\b|\bdoas\b|\bmkfs|\bdd\s+if=|\bshutdown\b|\breboot\b|\bgit\b[^|;&]*\spush\b.*(--force|\s-[a-z]*f|\s\+)|\bgit\b[^|;&]*\sreset\b[^|;&]*\s--hard\b|\bgit\b[^|;&]*\sclean\b[^|;&]*\s-(-force|[a-z]*f)|\b(chmod|chown)\b[^|;&]*\s-(-recursive|[a-z]*R)|\b(curl|wget)\b.*\|\s*(sudo\s+)?(ba|z|fi)?sh\b|>\s*/dev/(sd|disk|nvme|hd)|:\(\)\s*\{)`)

// GlanceablePermission returns the permission agent a waits on and its operation, when it may be answered at a glance, from a notification or the Lock Screen: it is the only request pending, so a press cannot answer a different one, it has a plain operation short enough to show in full and not high-risk, and auto mode did not hand it to the user for a reason, which only the app shows.
func GlanceablePermission(a AgentSnapshot) (p AgentPermissionRequest, op string, ok bool) {
	if len(a.PendingPermissions) != 1 || len(a.PendingQuestions) != 0 {
		return p, "", false
	}
	p = a.PendingPermissions[0]
	if p.AutoReview != nil && p.AutoReview.Source != AutoReviewSourceUnavailable {
		return p, "", false
	}
	op = PermissionOperationText(p)
	return p, op, op != "" && utf8.RuneCountInString(op) <= GlanceableOperationLimit && !highRiskCommand.MatchString(op)
}

// AgentAttentionEvent tells clients an agent finished, failed or asked for permission. ShouldNotify is true only for the one client the daemon picked to show an in-app/OS notification.
type AgentAttentionEvent struct {
	AgentID      string                `json:"agentId"`
	WorkspaceID  string                `json:"workspaceId,omitempty"`
	Reason       string                `json:"reason"`
	Timestamp    time.Time             `json:"timestamp"`
	ShouldNotify bool                  `json:"shouldNotify"`
	Notification AttentionNotification `json:"notification"`
	// Muted is set when the agent or its workspace is muted: a client then shows the notification only for a prompt, and only while its MutedAllowUrgent preference is on.
	Muted bool `json:"muted,omitempty"`
}

// TerminalAttentionEvent tells clients an agent CLI running in a terminal needs input or finished.
type TerminalAttentionEvent struct {
	ServerID     string `json:"serverId,omitempty"`
	TerminalID   string `json:"terminalId"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	Cwd          string `json:"cwd,omitempty"`
	Reason       string `json:"reason"`
	Title        string `json:"title"`
	Body         string `json:"body"`
	ShouldNotify bool   `json:"shouldNotify"`
	// Muted is set when the terminal's workspace is muted, as AgentAttentionEvent.Muted.
	Muted bool `json:"muted,omitempty"`
}

// --- Notification preferences ---

// NotificationEventPreferences toggles each notifying event.
type NotificationEventPreferences struct {
	AgentPermission    bool `json:"agentPermission"`
	AgentError         bool `json:"agentError"`
	AgentFinished      bool `json:"agentFinished"`
	TerminalNeedsInput bool `json:"terminalNeedsInput"`
	TerminalFinished   bool `json:"terminalFinished"`
}

// NotificationPluginPreferences toggles plugin notifications.
type NotificationPluginPreferences struct {
	Enabled bool     `json:"enabled"`
	Muted   []string `json:"muted"`
}

// Built-in notification sounds. NotificationSoundSystem leaves the sound to the system notification; the others the app bundles, for the notification to play where the platform plays an app's own sounds, else the app plays them itself. Any other NotificationPreferences.Sound is the path of a sound file (WAV, AAC/M4A or MP3), which the app plays itself.
const (
	NotificationSoundSystem = "system"
	NotificationSoundChime  = "chime"
	NotificationSoundBell   = "bell"
	NotificationSoundPop    = "pop"
)

// DefaultNotificationVolume is the volume the app plays notification sounds at when it plays them itself.
const DefaultNotificationVolume = 0.8

// NotificationPreferences says which events notify a device (per push device on the daemon, per app install locally). Sound and Volume apply to the app's own notifications only, Volume where the app plays the sound itself. MutedAllowUrgent lets permission and question prompts (and terminals asking for input) of a muted workspace or agent still notify.
type NotificationPreferences struct {
	Enabled          bool                          `json:"enabled"`
	Events           NotificationEventPreferences  `json:"events"`
	Plugins          NotificationPluginPreferences `json:"plugins"`
	Sound            string                        `json:"sound"`
	Volume           float64                       `json:"volume"`
	MutedAllowUrgent bool                          `json:"mutedAllowUrgent"`
}

// NotificationSoundIsBuiltin reports whether sound names one of the app's built-in sounds rather than a file.
func NotificationSoundIsBuiltin(sound string) bool {
	switch sound {
	case NotificationSoundChime, NotificationSoundBell, NotificationSoundPop:
		return true
	}
	return false
}

// DefaultNotificationPreferences matches Paseo's defaults: permission, error and terminal-input events notify, finishes do not.
func DefaultNotificationPreferences() NotificationPreferences {
	return NotificationPreferences{
		Enabled: true,
		Events: NotificationEventPreferences{
			AgentPermission:    true,
			AgentError:         true,
			AgentFinished:      false,
			TerminalNeedsInput: true,
			TerminalFinished:   false,
		},
		Plugins:          NotificationPluginPreferences{Enabled: true, Muted: []string{}},
		Sound:            NotificationSoundSystem,
		Volume:           DefaultNotificationVolume,
		MutedAllowUrgent: true,
	}
}

// ParseNotificationPreferences decodes possibly partial preferences JSON, filling every missing field from the defaults. Empty or invalid input yields the defaults.
func ParseNotificationPreferences(raw []byte) NotificationPreferences {
	out := DefaultNotificationPreferences()
	var in struct {
		Enabled *bool `json:"enabled"`
		Events  *struct {
			AgentPermission    *bool `json:"agentPermission"`
			AgentError         *bool `json:"agentError"`
			AgentFinished      *bool `json:"agentFinished"`
			TerminalNeedsInput *bool `json:"terminalNeedsInput"`
			TerminalFinished   *bool `json:"terminalFinished"`
		} `json:"events"`
		Plugins *struct {
			Enabled *bool    `json:"enabled"`
			Muted   []string `json:"muted"`
		} `json:"plugins"`
		Sound            *string  `json:"sound"`
		Volume           *float64 `json:"volume"`
		MutedAllowUrgent *bool    `json:"mutedAllowUrgent"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return out
	}
	set := func(dst *bool, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	set(&out.Enabled, in.Enabled)
	set(&out.MutedAllowUrgent, in.MutedAllowUrgent)
	if e := in.Events; e != nil {
		set(&out.Events.AgentPermission, e.AgentPermission)
		set(&out.Events.AgentError, e.AgentError)
		set(&out.Events.AgentFinished, e.AgentFinished)
		set(&out.Events.TerminalNeedsInput, e.TerminalNeedsInput)
		set(&out.Events.TerminalFinished, e.TerminalFinished)
	}
	if p := in.Plugins; p != nil {
		set(&out.Plugins.Enabled, p.Enabled)
		if p.Muted != nil {
			out.Plugins.Muted = normalizeMuted(p.Muted)
		}
	}
	if in.Sound != nil {
		if snd := strings.TrimSpace(*in.Sound); snd != "" {
			out.Sound = snd
		}
	}
	if in.Volume != nil && !math.IsNaN(*in.Volume) {
		out.Volume = min(max(*in.Volume, 0), 1)
	}
	return out
}

func normalizeMuted(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, m := range in {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

// NotificationKind identifies what a notification is about, for ShouldDeliver. Muted marks an event of a muted workspace or agent.
type NotificationKind struct {
	Kind     string // "agent" | "terminal" | "plugin"
	Reason   string // agent: finished|error|permission; terminal: needs_input|finished
	PluginID string
	Muted    bool
}

// ShouldDeliver reports whether these preferences let the notification through.
func (p NotificationPreferences) ShouldDeliver(k NotificationKind) bool {
	if !p.Enabled {
		return false
	}
	if k.Muted && !(p.MutedAllowUrgent && k.NotificationUrgent()) {
		return false
	}
	switch k.Kind {
	case "agent":
		switch k.Reason {
		case AttentionPermission:
			return p.Events.AgentPermission
		case AttentionError:
			return p.Events.AgentError
		case AttentionFinished:
			return p.Events.AgentFinished
		}
	case "terminal":
		switch k.Reason {
		case TerminalAttentionNeedsInput:
			return p.Events.TerminalNeedsInput
		case TerminalAttentionFinished:
			return p.Events.TerminalFinished
		}
	case "plugin":
		if !p.Plugins.Enabled {
			return false
		}
		for _, m := range p.Plugins.Muted {
			if m == k.PluginID {
				return false
			}
		}
		return true
	}
	return false
}

// --- Notification text ---

const notificationPreviewLimit = 220

var (
	mdFence      = regexp.MustCompile(`(?m)^\s*(?:` + "```" + `|~~~)[^\n]*$`)
	mdImage      = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	mdLink       = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	mdHeading    = regexp.MustCompile(`(?m)^ {0,3}#{1,6}\s+`)
	mdQuote      = regexp.MustCompile(`(?m)^ {0,3}>+ ?`)
	mdList       = regexp.MustCompile(`(?m)^ {0,3}(?:[*+-]|\d+\.)\s+`)
	mdRule       = regexp.MustCompile(`(?m)^ {0,3}(?:[-*_] *){3,}$`)
	mdCode       = regexp.MustCompile("`([^`]+)`")
	mdBold       = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdBoldUnder  = regexp.MustCompile(`__([^_]+)__`)
	mdItalic     = regexp.MustCompile(`\*([^*\n]+)\*`)
	mdItalicUndr = regexp.MustCompile(`_([^_\n]+)_`)
	mdStrike     = regexp.MustCompile(`~~([^~]+)~~`)
	mdAutolink   = regexp.MustCompile(`<([^>\n]+)>`)
)

// NotificationPreview strips markdown, collapses whitespace and truncates text to a notification-sized preview ("" when nothing is left).
func NotificationPreview(text string) string {
	t := PlainMarkdown(text)
	if t == "" {
		return ""
	}
	r := []rune(t)
	if len(r) <= notificationPreviewLimit {
		return t
	}
	cut := strings.TrimRight(string(r[:notificationPreviewLimit-3]), " ")
	if cut == "" {
		return string(r[:notificationPreviewLimit])
	}
	return cut + "..."
}

// hasLineStartMarkdown scans line starts (after up to 3 leading spaces) for list or rule prefixes
// so plain prose containing '.' or '-' skips expensive regex passes.
func hasLineStartMarkdown(t string) (maybeList, maybeRule bool) {
	for i := 0; i < len(t); {
		spaces := 0
		for i < len(t) && t[i] == ' ' && spaces < 3 {
			i++
			spaces++
		}
		if i < len(t) {
			c := t[i]
			switch {
			case c == '*' || c == '-':
				maybeList = true
				maybeRule = true
			case c == '+':
				maybeList = true
			case c == '_':
				maybeRule = true
			case c >= '0' && c <= '9':
				j := i + 1
				for j < len(t) && t[j] >= '0' && t[j] <= '9' {
					j++
				}
				if j < len(t) && t[j] == '.' {
					maybeList = true
				}
			}
		}
		if maybeList && maybeRule {
			return true, true
		}
		nl := strings.IndexByte(t[i:], '\n')
		if nl < 0 {
			break
		}
		i += nl + 1
	}
	return maybeList, maybeRule
}

// PlainMarkdown strips markdown syntax from text and collapses its whitespace, leaving what a one-line preview shows.
func PlainMarkdown(text string) string {
	t := text
	if strings.IndexByte(t, '\r') >= 0 {
		t = strings.ReplaceAll(t, "\r\n", "\n")
	}
	if strings.Contains(t, "```") || strings.Contains(t, "~~~") {
		t = mdFence.ReplaceAllString(t, "")
	}
	if strings.Contains(t, "![") {
		t = mdImage.ReplaceAllString(t, "$1")
	}
	if strings.IndexByte(t, '[') >= 0 && strings.Contains(t, "](") {
		t = mdLink.ReplaceAllString(t, "$1")
	}
	if strings.IndexByte(t, '#') >= 0 {
		t = mdHeading.ReplaceAllString(t, "")
	}
	if strings.IndexByte(t, '>') >= 0 {
		t = mdQuote.ReplaceAllString(t, "")
	}
	maybeList, maybeRule := hasLineStartMarkdown(t)
	if maybeList {
		t = mdList.ReplaceAllString(t, "")
	}
	if maybeRule {
		t = mdRule.ReplaceAllString(t, "")
	}
	if strings.IndexByte(t, '`') >= 0 {
		t = mdCode.ReplaceAllString(t, "$1")
	}
	if strings.Contains(t, "**") {
		t = mdBold.ReplaceAllString(t, "$1")
	}
	if strings.Contains(t, "__") {
		t = mdBoldUnder.ReplaceAllString(t, "$1")
	}
	if strings.IndexByte(t, '*') >= 0 {
		t = mdItalic.ReplaceAllString(t, "$1")
	}
	if strings.IndexByte(t, '_') >= 0 {
		t = mdItalicUndr.ReplaceAllString(t, "$1")
	}
	if strings.Contains(t, "~~") {
		t = mdStrike.ReplaceAllString(t, "$1")
	}
	if strings.IndexByte(t, '<') >= 0 && strings.IndexByte(t, '>') >= 0 {
		t = mdAutolink.ReplaceAllString(t, "$1")
	}
	return collapseWhitespace(t)
}

// BuildAgentAttentionNotification renders the notification for an agent attention event: the agent title, the reason, and a preview of the last assistant message or the pending permission.
func BuildAgentAttentionNotification(serverID string, agent AgentSnapshot, reason, assistantMessage string) AttentionNotification {
	var title, fallback, preview string
	switch reason {
	case AttentionPermission:
		title, fallback = "Agent needs permission", "Permission requested."
		preview = NotificationPreview(permissionDetails(agent))
	case AttentionError:
		title, fallback = "Agent needs attention", "Encountered an error."
		preview = NotificationPreview(agent.LastError)
	default:
		title, fallback = "Agent finished", "Finished working."
		preview = NotificationPreview(assistantMessage)
	}
	if t := strings.TrimSpace(agent.Title); t != "" {
		title += " · " + t
	}
	body := preview
	if body == "" {
		body = fallback
	}
	data := map[string]any{
		"serverId":       serverID,
		"agentId":        agent.ID,
		"reason":         reason,
		"notificationId": AgentNotificationID(agent.ID),
	}
	if agent.WorkspaceID != "" {
		data["workspaceId"] = agent.WorkspaceID
	}
	return AttentionNotification{Title: title, Body: body, Data: data}
}

func permissionDetails(agent AgentSnapshot) string {
	if n := len(agent.PendingPermissions); n > 0 {
		p := agent.PendingPermissions[n-1]
		parts := make([]string, 0, 2)
		if p.ToolName != "" {
			parts = append(parts, p.ToolName)
		}
		if d := strings.TrimSpace(p.Description); d != "" {
			parts = append(parts, d)
		}
		return strings.Join(parts, " - ")
	}
	if n := len(agent.PendingQuestions); n > 0 {
		q := agent.PendingQuestions[n-1]
		parts := make([]string, 0, 2)
		if t := strings.TrimSpace(q.Title); t != "" {
			parts = append(parts, t)
		}
		if pt := strings.TrimSpace(q.PlanText); pt != "" {
			parts = append(parts, pt)
		}
		return strings.Join(parts, " - ")
	}
	return ""
}

// TerminalAttentionTitle is the notification title for a terminal attention reason.
func TerminalAttentionTitle(reason string) string {
	if reason == TerminalAttentionNeedsInput {
		return "Terminal needs input"
	}
	return "Terminal finished"
}

// --- Agent state buckets (Paseo's agent-state-bucket) ---

// Agent state buckets, most urgent first in WorkspaceStateBucket's ranking.
const (
	BucketNeedsInput   = "needs_input" // a permission or question waits for the user
	BucketFailed       = "failed"      // an unread error
	BucketRunning      = "running"
	BucketWaitingReset = "waiting_reset" // a usage limit stopped the turn, which continues once the limit resets
	BucketAttention    = "attention"     // an unread finish
	BucketDone         = "done"          // settled and read
)

// AgentNeedsInput reports whether a permission or question prompt waits for the user.
func AgentNeedsInput(a AgentSnapshot) bool {
	if len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 {
		return true
	}
	return a.AttentionRequired && AttentionKind(a.AttentionReason) == AttentionPermission
}

// AgentWorking reports whether an agent is at work: it runs a turn, its provider's own subagents outlived the turn, or it waits for what starts its next one.
func AgentWorking(a AgentSnapshot) bool {
	return inTurn(a) || a.WaitingOn != nil || hasRunningSubagent(a)
}

// AgentHasOwnWork reports whether a sleeping computer or a stopped daemon would interrupt an agent: it runs a turn, or its provider's own subagents outlived the turn. Other than AgentWorking it leaves out an agent that only waits for others, which count themselves. A command left running in the background does not count either: a development server would keep the computer awake and hold back updates for good. Archiving ends the subagents but lets a turn run out.
func AgentHasOwnWork(a AgentSnapshot) bool {
	return inTurn(a) || (!a.Archived && hasRunningSubagent(a))
}

func inTurn(a AgentSnapshot) bool {
	return a.Status == AgentStatusRunning || a.Status == AgentStatusInitializing
}

func hasRunningSubagent(a AgentSnapshot) bool {
	return slices.ContainsFunc(a.ProviderSubagents, func(s ProviderSubagent) bool {
		return s.Status == ProviderSubagentRunning && !s.Dismissed
	})
}

// AgentStateBucket classifies an agent the way Paseo's sidebar does. An error counts as a notification like a finish: once read, the agent shows as done even though its status stays "error" until the next turn. A usage-limit error that continues at reset waits rather than fails.
func AgentStateBucket(a AgentSnapshot) string {
	switch {
	case AgentNeedsInput(a):
		return BucketNeedsInput
	case a.UsageLimit.WaitingForReset() && a.Status == AgentStatusError:
		return BucketWaitingReset
	case a.AttentionRequired && a.AttentionReason == AttentionError:
		return BucketFailed
	case AgentWorking(a):
		return BucketRunning
	case a.AttentionRequired:
		return BucketAttention
	}
	return BucketDone
}

var workspaceBucketRank = map[string]int{
	BucketNeedsInput:   0,
	BucketFailed:       1,
	BucketRunning:      2,
	BucketWaitingReset: 3,
	BucketAttention:    4,
	BucketDone:         5,
}

// WorkspaceStateBucket collapses the buckets of a workspace's non-archived agents into the most urgent one; a working workspace keeps showing as running over an unread finish.
func WorkspaceStateBucket(agents []AgentSnapshot, workspaceID string) string {
	best := BucketDone
	for _, a := range agents {
		if a.WorkspaceID != workspaceID || a.Archived {
			continue
		}
		if b := AgentStateBucket(a); workspaceBucketRank[b] < workspaceBucketRank[best] {
			best = b
		}
	}
	return best
}
