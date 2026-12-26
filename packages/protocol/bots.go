package protocol

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Orca Bots RPC message types and real-time events.
const (
	MsgBotListReq         = "bot.list.request"
	MsgBotListResp        = "bot.list.response"
	MsgBotGetReq          = "bot.get.request"
	MsgBotGetResp         = "bot.get.response"
	MsgBotCreateReq       = "bot.create.request"
	MsgBotCreateResp      = "bot.create.response"
	MsgBotUpdateReq       = "bot.update.request"
	MsgBotUpdateResp      = "bot.update.response"
	MsgBotSetPrimaryReq   = "bot.primary.set.request"
	MsgBotSetPrimaryResp  = "bot.primary.set.response"
	MsgBotDeleteReq       = "bot.delete.request"
	MsgBotDeleteResp      = "bot.delete.response"
	MsgBotTemplatesReq    = "bot.templates.request"
	MsgBotTemplatesResp   = "bot.templates.response"
	MsgBotChatReq         = "bot.chat.request"
	MsgBotChatResp        = "bot.chat.response"
	MsgBotWorkerSpawnReq  = "bot.worker.spawn.request"
	MsgBotWorkerSpawnResp = "bot.worker.spawn.response"

	MsgBotMemoryGetReq       = "bot.memory.get.request"
	MsgBotMemoryGetResp      = "bot.memory.get.response"
	MsgBotSoulSetReq         = "bot.soul.set.request"
	MsgBotSoulSetResp        = "bot.soul.set.response"
	MsgBotMemorySetReq       = "bot.memory.set.request"
	MsgBotMemorySetResp      = "bot.memory.set.response"
	MsgBotMemoryTopicSetReq  = "bot.memory.topic.set.request"
	MsgBotMemoryTopicSetResp = "bot.memory.topic.set.response"
	MsgBotSkillSetReq        = "bot.skill.set.request"
	MsgBotSkillSetResp       = "bot.skill.set.response"
	MsgBotMemoryUpkeepReq    = "bot.memory.upkeep.request"
	MsgBotMemoryUpkeepResp   = "bot.memory.upkeep.response"
	MsgBotMemoryUndoReq      = "bot.memory.undo.request"
	MsgBotMemoryUndoResp     = "bot.memory.undo.response"

	MsgBotItemListReq      = "bot.item.list.request"
	MsgBotItemListResp     = "bot.item.list.response"
	MsgBotItemUpsertReq    = "bot.item.upsert.request"
	MsgBotItemUpsertResp   = "bot.item.upsert.response"
	MsgBotItemReplyReq     = "bot.item.reply.request"
	MsgBotItemReplyResp    = "bot.item.reply.response"
	MsgBotItemReassignReq  = "bot.item.reassign.request"
	MsgBotItemReassignResp = "bot.item.reassign.response"
	MsgBotItemDeleteReq    = "bot.item.delete.request"
	MsgBotItemDeleteResp   = "bot.item.delete.response"

	MsgBotLookAroundReq         = "bot.look_around.run.request"
	MsgBotLookAroundResp        = "bot.look_around.run.response"
	MsgBotSuggestionListReq     = "bot.suggestion.list.request"
	MsgBotSuggestionListResp    = "bot.suggestion.list.response"
	MsgBotSuggestionAcceptReq   = "bot.suggestion.accept.request"
	MsgBotSuggestionAcceptResp  = "bot.suggestion.accept.response"
	MsgBotSuggestionDismissReq  = "bot.suggestion.dismiss.request"
	MsgBotSuggestionDismissResp = "bot.suggestion.dismiss.response"

	MsgBotGroupListReq        = "bot.group.list.request"
	MsgBotGroupListResp       = "bot.group.list.response"
	MsgBotGroupUpsertReq      = "bot.group.upsert.request"
	MsgBotGroupUpsertResp     = "bot.group.upsert.response"
	MsgBotGroupDeleteReq      = "bot.group.delete.request"
	MsgBotGroupDeleteResp     = "bot.group.delete.response"
	MsgBotGroupMessagesReq    = "bot.group.messages.request"
	MsgBotGroupMessagesResp   = "bot.group.messages.response"
	MsgBotGroupSendReq        = "bot.group.send.request"
	MsgBotGroupSendResp       = "bot.group.send.response"
	MsgBotGroupStopReq        = "bot.group.stop.request"
	MsgBotGroupStopResp       = "bot.group.stop.response"
	MsgBotGroupClearReq       = "bot.group.clear.request"
	MsgBotGroupClearResp      = "bot.group.clear.response"
	MsgBotGroupContinueReq    = "bot.group.continue.request"
	MsgBotGroupContinueResp   = "bot.group.continue.response"
	MsgBotGroupMemoryGetReq   = "bot.group.memory.get.request"
	MsgBotGroupMemoryGetResp  = "bot.group.memory.get.response"
	MsgBotGroupMemorySetReq   = "bot.group.memory.set.request"
	MsgBotGroupMemorySetResp  = "bot.group.memory.set.response"
	MsgBotGroupFileWriteReq   = "bot.group.file.write.request"
	MsgBotGroupFileWriteResp  = "bot.group.file.write.response"
	MsgBotGroupFileDeleteReq  = "bot.group.file.delete.request"
	MsgBotGroupFileDeleteResp = "bot.group.file.delete.response"

	MsgBotAccessListReq       = "bot.access.list.request"
	MsgBotAccessListResp      = "bot.access.list.response"
	MsgBotAccessAddReq        = "bot.access.add.request"
	MsgBotAccessAddResp       = "bot.access.add.response"
	MsgBotAccessRemoveReq     = "bot.access.remove.request"
	MsgBotAccessRemoveResp    = "bot.access.remove.response"
	MsgBotAccessOwnerOnlyReq  = "bot.access.owner_only.request"
	MsgBotAccessOwnerOnlyResp = "bot.access.owner_only.response"

	MsgBotConnectorListReq       = "bot.connector.list.request"
	MsgBotConnectorListResp      = "bot.connector.list.response"
	MsgBotConnectorUpsertReq     = "bot.connector.upsert.request"
	MsgBotConnectorUpsertResp    = "bot.connector.upsert.response"
	MsgBotConnectorRotateKeyReq  = "bot.connector.rotate_key.request"
	MsgBotConnectorRotateKeyResp = "bot.connector.rotate_key.response"
	MsgBotConnectorDeleteReq     = "bot.connector.delete.request"
	MsgBotConnectorDeleteResp    = "bot.connector.delete.response"

	MsgBotImportScanReq   = "bot.import.scan.request"
	MsgBotImportScanResp  = "bot.import.scan.response"
	MsgBotImportApplyReq  = "bot.import.apply.request"
	MsgBotImportApplyResp = "bot.import.apply.response"

	// Broadcast events pushed to subscribed clients when bot state changes.
	MsgBotChangedEvent           = "bot.changed"
	MsgBotItemChangedEvent       = "bot.item.changed"
	MsgBotGroupChangedEvent      = "bot.group.changed"
	MsgBotGroupMessageEvent      = "bot.group.message"
	MsgBotSuggestionChangedEvent = "bot.suggestion.changed"
)

// BotPermissionMode governs what actions a bot's session conversations may run without asking.
type BotPermissionMode string

const (
	BotPermAsk         BotPermissionMode = "ask"
	BotPermAcceptEdits BotPermissionMode = "accept_edits"
	BotPermAuto        BotPermissionMode = "auto"
	BotPermFull        BotPermissionMode = "full"
)

// BotMemoryUpkeepFrequency configures scheduled memory tidy-up runs.
type BotMemoryUpkeepFrequency string

const (
	BotMemoryUpkeepDaily  BotMemoryUpkeepFrequency = "daily"
	BotMemoryUpkeepWeekly BotMemoryUpkeepFrequency = "weekly"
	BotMemoryUpkeepOff    BotMemoryUpkeepFrequency = "off"
)

// BotItemStatus classifies a bot work item on the bot's Home panel.
type BotItemStatus string

const (
	BotItemNeedsYou   BotItemStatus = "needs_you"
	BotItemInProgress BotItemStatus = "in_progress"
	BotItemWaiting    BotItemStatus = "waiting"
	BotItemPlanned    BotItemStatus = "planned"
	BotItemClosed     BotItemStatus = "closed"
)

// BotSuggestionStatus tracks a read-only Look Around suggestion.
type BotSuggestionStatus string

const (
	BotSuggestionOpen      BotSuggestionStatus = "open"
	BotSuggestionAccepted  BotSuggestionStatus = "accepted"
	BotSuggestionDismissed BotSuggestionStatus = "dismissed"
)

// BotConnectorKind names a connector attached to a bot.
type BotConnectorKind string

const (
	BotConnectorSlack   BotConnectorKind = "slack"
	BotConnectorGitHub  BotConnectorKind = "github"
	BotConnectorLinear  BotConnectorKind = "linear"
	BotConnectorGoogle  BotConnectorKind = "google"
	BotConnectorWebhook BotConnectorKind = "webhook"
	BotConnectorMCP     BotConnectorKind = "mcp"
	// BotConnectorTelegram reads and answers messages as a Telegram bot. The daemon fetches them, so it needs no public address. SigningSecret holds the bot's token, ChannelOrRepo the ID of the only chat it listens to, when set.
	BotConnectorTelegram BotConnectorKind = "telegram"
	// BotConnectorDiscord is the same for a Discord bot.
	BotConnectorDiscord BotConnectorKind = "discord"
	// BotConnectorFeishu is the bot of an app in Feishu. AppID names the app and SigningSecret holds its secret.
	BotConnectorFeishu BotConnectorKind = "feishu"
	// BotConnectorLark is the same in Lark, which is Feishu outside of China and has its own accounts.
	BotConnectorLark BotConnectorKind = "lark"
	// BotConnectorDingTalk is the robot of an app in DingTalk. AppID holds the app's Client ID and SigningSecret its Client Secret.
	BotConnectorDingTalk BotConnectorKind = "dingtalk"
)

// ChatService reports whether k connects a bot to people who write to it in another app.
func (k BotConnectorKind) ChatService() bool {
	return k == BotConnectorTelegram || k == BotConnectorDiscord || k.NeedsApp()
}

// NeedsApp reports whether the bot belongs to an app, which has an ID and a secret instead of one token.
func (k BotConnectorKind) NeedsApp() bool {
	return k == BotConnectorFeishu || k == BotConnectorLark || k == BotConnectorDingTalk
}

// BotsConfig holds daemon-wide Orca Bots settings under DaemonConfig.
type BotsConfig struct {
	// Disabled turns off the Bots feature globally (hiding Bots in UI and pausing bot runs without deleting bot folders).
	Disabled bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	// PrimaryBotID identifies the optional global Main / Chief-of-Staff bot that can orchestrate other bots and create groups.
	PrimaryBotID string `json:"primaryBotId,omitempty" yaml:"primary_bot_id,omitempty"`
	// DefaultPermissionMode is applied to new bots when unspecified ("ask", "accept_edits", "auto", "full").
	DefaultPermissionMode BotPermissionMode `json:"defaultPermissionMode,omitempty" yaml:"default_permission_mode,omitempty"`
	// DefaultLookAroundHours sets the default read-only Look Around interval in hours (default 4, 0 disables).
	DefaultLookAroundHours int `json:"defaultLookAroundHours,omitempty" yaml:"default_look_around_hours,omitempty"`
	// DefaultMemoryUpkeep sets the default nightly memory upkeep frequency ("daily", "weekly", "off").
	DefaultMemoryUpkeep BotMemoryUpkeepFrequency `json:"defaultMemoryUpkeep,omitempty" yaml:"default_memory_upkeep,omitempty"`
}

// EffectiveEnabled reports whether Orca Bots are enabled on this daemon.
func (c BotsConfig) EffectiveEnabled() bool {
	return !c.Disabled
}

// EffectivePermissionMode returns the normalized default permission mode.
func (c BotsConfig) EffectivePermissionMode() BotPermissionMode {
	switch c.DefaultPermissionMode {
	case BotPermAsk, BotPermAcceptEdits, BotPermAuto, BotPermFull:
		return c.DefaultPermissionMode
	default:
		return BotPermAsk
	}
}

// EffectiveLookAroundHours returns the default Look Around interval in hours (4 when unset, 0 when explicitly off via < 0).
func (c BotsConfig) EffectiveLookAroundHours() int {
	if c.DefaultLookAroundHours < 0 {
		return 0
	}
	if c.DefaultLookAroundHours == 0 {
		return 4
	}
	return c.DefaultLookAroundHours
}

// EffectiveMemoryUpkeep returns the normalized default memory upkeep frequency.
func (c BotsConfig) EffectiveMemoryUpkeep() BotMemoryUpkeepFrequency {
	switch c.DefaultMemoryUpkeep {
	case BotMemoryUpkeepDaily, BotMemoryUpkeepWeekly, BotMemoryUpkeepOff:
		return c.DefaultMemoryUpkeep
	default:
		return BotMemoryUpkeepDaily
	}
}

// Bot is a persistent, folder-backed AI teammate with its own soul, memory, abilities, items, automations, and connectors.
type Bot struct {
	ID                 string                   `json:"id"`
	Handle             string                   `json:"handle"`
	Name               string                   `json:"name"`
	Purpose            string                   `json:"purpose,omitempty"`
	Mascot             string                   `json:"mascot,omitempty"`
	AvatarColor        string                   `json:"avatarColor,omitempty"`
	Provider           string                   `json:"provider"`
	Model              string                   `json:"model,omitempty"`
	PermissionMode     BotPermissionMode        `json:"permissionMode"`
	Paused             bool                     `json:"paused,omitempty"`
	IsPrimary          bool                     `json:"isPrimary,omitempty"`
	TemplateID         string                   `json:"templateId,omitempty"`
	Dir                string                   `json:"dir,omitempty"`
	HomeSessionID      string                   `json:"homeSessionId,omitempty"`
	LookAroundEnabled  bool                     `json:"lookAroundEnabled"`
	LookAroundHours    int                      `json:"lookAroundHours"`
	MemoryUpkeep       BotMemoryUpkeepFrequency `json:"memoryUpkeep"`
	LastLookAroundAt   *time.Time               `json:"lastLookAroundAt,omitempty"`
	LastMemoryUpkeepAt *time.Time               `json:"lastMemoryUpkeepAt,omitempty"`
	NeedsYouCount      int                      `json:"needsYouCount,omitempty"`
	OpenItemsCount     int                      `json:"openItemsCount,omitempty"`
	OpenSuggestions    int                      `json:"openSuggestions,omitempty"`
	ActiveWorkers      int                      `json:"activeWorkers,omitempty"`
	CreatedAt          time.Time                `json:"createdAt"`
	UpdatedAt          time.Time                `json:"updatedAt"`
}

// BotTemplateSchedule describes a schedule shipped paused with a bot template.
type BotTemplateSchedule struct {
	ID     string `json:"id"`
	When   string `json:"when"`
	What   string `json:"what"`
	Cron   string `json:"cron"`
	Prompt string `json:"prompt"`
}

// BotTemplateEvent describes an event-driven trigger shipped paused with a bot template.
type BotTemplateEvent struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"`
	Event  string `json:"event"`
	Prompt string `json:"prompt"`
}

// BotTemplate defines one of the 24 built-in Orca bot templates.
type BotTemplate struct {
	ID         string                `json:"id"`
	Category   string                `json:"category"`
	Name       string                `json:"name"`
	Line       string                `json:"line"`
	FirstChat  string                `json:"firstChat"`
	Mascot     string                `json:"mascot"`
	Color      string                `json:"color"`
	Watches    string                `json:"watches"`
	Does       string                `json:"does"`
	Reports    string                `json:"reports"`
	Connectors []BotConnectorKind    `json:"connectors,omitempty"`
	Schedules  []BotTemplateSchedule `json:"schedules,omitempty"`
	Events     []BotTemplateEvent    `json:"events,omitempty"`
	Skills     []string              `json:"skills,omitempty"`
	NeedsSetup string                `json:"needsSetup,omitempty"`
	Example    []string              `json:"example,omitempty"`
}

// BotCreateRequest creates a new bot from scratch or from a template.
type BotCreateRequest struct {
	Name              string                   `json:"name"`
	Handle            string                   `json:"handle,omitempty"`
	Purpose           string                   `json:"purpose,omitempty"`
	Mascot            string                   `json:"mascot,omitempty"`
	AvatarColor       string                   `json:"avatarColor,omitempty"`
	Provider          string                   `json:"provider,omitempty"`
	Model             string                   `json:"model,omitempty"`
	PermissionMode    BotPermissionMode        `json:"permissionMode,omitempty"`
	TemplateID        string                   `json:"templateId,omitempty"`
	LookAroundEnabled *bool                    `json:"lookAroundEnabled,omitempty"`
	LookAroundHours   int                      `json:"lookAroundHours,omitempty"`
	MemoryUpkeep      BotMemoryUpkeepFrequency `json:"memoryUpkeep,omitempty"`
	IsPrimary         bool                     `json:"isPrimary,omitempty"`
}

// BotUpdateRequest updates an existing bot's profile, runtime, or proactive settings.
type BotUpdateRequest struct {
	BotID             string                    `json:"botId"`
	Name              *string                   `json:"name,omitempty"`
	Purpose           *string                   `json:"purpose,omitempty"`
	Mascot            *string                   `json:"mascot,omitempty"`
	AvatarColor       *string                   `json:"avatarColor,omitempty"`
	Provider          *string                   `json:"provider,omitempty"`
	Model             *string                   `json:"model,omitempty"`
	PermissionMode    *BotPermissionMode        `json:"permissionMode,omitempty"`
	Paused            *bool                     `json:"paused,omitempty"`
	LookAroundEnabled *bool                     `json:"lookAroundEnabled,omitempty"`
	LookAroundHours   *int                      `json:"lookAroundHours,omitempty"`
	MemoryUpkeep      *BotMemoryUpkeepFrequency `json:"memoryUpkeep,omitempty"`
}

// BotChatRequest sends a direct prompt to a bot, starting or continuing its home conversation.
type BotChatRequest struct {
	BotID          string `json:"botId"`
	Prompt         string `json:"prompt"`
	NewChat        bool   `json:"newChat,omitempty"`
	ItemID         string `json:"itemId,omitempty"`
	AskedBy        string `json:"askedBy,omitempty"`
	Source         string `json:"source,omitempty"`
	UntrustedInput bool   `json:"untrustedInput,omitempty"`
}

// BotChatResponse returns the session handling the bot chat turn.
type BotChatResponse struct {
	Bot     Bot             `json:"bot"`
	Session SessionSnapshot `json:"session"`
	ItemID  string          `json:"itemId,omitempty"`
}

// BotWorkerSpawnRequest delegates code work from a bot to an isolated git worktree worker session.
type BotWorkerSpawnRequest struct {
	BotID     string `json:"botId"`
	ProjectID string `json:"projectId,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	Title     string `json:"title,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Prompt    string `json:"prompt"`
	ItemID    string `json:"itemId,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
}

// BotWorkerSpawnResponse links the newly spawned worktree workspace and worker session back to the bot.
type BotWorkerSpawnResponse struct {
	Bot       Bot             `json:"bot"`
	Workspace Workspace       `json:"workspace"`
	Session   SessionSnapshot `json:"session"`
	Item      *BotItem        `json:"item,omitempty"`
}

// BotMemoryTopic represents one Markdown file inside a bot's memory/ subfolder.
type BotMemoryTopic struct {
	Slug      string    `json:"slug"`
	Content   string    `json:"content"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// BotSkillFile represents one ability (SKILL.md) inside a bot's skills/ subfolder.
type BotSkillFile struct {
	Slug      string    `json:"slug"`
	Content   string    `json:"content"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// BotMemorySnapshot returns the plain Markdown files that define a bot's soul, memory, and abilities.
type BotMemorySnapshot struct {
	BotID          string           `json:"botId"`
	Dir            string           `json:"dir"`
	Soul           string           `json:"soul"`
	Memory         string           `json:"memory"`
	Topics         []BotMemoryTopic `json:"topics,omitempty"`
	Skills         []BotSkillFile   `json:"skills,omitempty"`
	CanUndoMemory  bool             `json:"canUndoMemory"`
	LastMemoryDiff string           `json:"lastMemoryDiff,omitempty"`
	LastMemoryAt   *time.Time       `json:"lastMemoryAt,omitempty"`
}

// BotTextUpdateRequest updates a bot's SOUL.md, MEMORY.md, a memory topic, or a skill file.
type BotTextUpdateRequest struct {
	BotID   string `json:"botId"`
	Slug    string `json:"slug,omitempty"`
	Content string `json:"content"`
}

// BotMemoryUpkeepResult reports what a memory tidy-up run updated and whether Undo is available.
type BotMemoryUpkeepResult struct {
	BotID    string            `json:"botId"`
	Changed  bool              `json:"changed"`
	Summary  string            `json:"summary"`
	Snapshot BotMemorySnapshot `json:"snapshot"`
}

// BotItemLink connects a bot work item to an external PR, issue, Slack thread, or workspace.
type BotItemLink struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

// BotItemComment records a note, decision, or handoff entry on a bot work item.
type BotItemComment struct {
	ID         string    `json:"id"`
	AuthorType string    `json:"authorType"` // "owner" | "bot" | "system"
	AuthorName string    `json:"authorName"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"createdAt"`
}

// BotItem represents a tracked unit of work owned by a bot or bot group.
type BotItem struct {
	Studio           *StudioMission   `json:"studio,omitempty"`
	ID               string           `json:"id"`
	Number           int              `json:"number"`
	BotID            string           `json:"botId"`
	GroupID          string           `json:"groupId,omitempty"`
	Title            string           `json:"title"`
	Summary          string           `json:"summary,omitempty"`
	Status           BotItemStatus    `json:"status"`
	WaitReason       string           `json:"waitReason,omitempty"`
	AssigneeType     string           `json:"assigneeType"` // "bot" | "owner"
	AssigneeID       string           `json:"assigneeId,omitempty"`
	SessionID        string           `json:"sessionId,omitempty"`
	WorkspaceID      string           `json:"workspaceId,omitempty"`
	SuggestedReplies []string         `json:"suggestedReplies,omitempty"`
	Links            []BotItemLink    `json:"links,omitempty"`
	Comments         []BotItemComment `json:"comments,omitempty"`
	Source           string           `json:"source,omitempty"`
	AskedBy          string           `json:"askedBy,omitempty"`
	CreatedAt        time.Time        `json:"createdAt"`
	UpdatedAt        time.Time        `json:"updatedAt"`
}

// BotItemListRequest lists work items for a bot, a group, or across all bots.
type BotItemListRequest struct {
	BotID         string        `json:"botId,omitempty"`
	GroupID       string        `json:"groupId,omitempty"`
	Status        BotItemStatus `json:"status,omitempty"`
	IncludeClosed bool          `json:"includeClosed,omitempty"`
}

// BotItemReplyRequest answers a Needs You item or adds a comment and wakes the assigned bot.
type BotItemReplyRequest struct {
	ItemID  string `json:"itemId"`
	Reply   string `json:"reply"`
	WakeBot *bool  `json:"wakeBot,omitempty"`
}

// BotItemReassignRequest hands an open item to the owner or another bot on the same host.
type BotItemReassignRequest struct {
	ItemID       string `json:"itemId"`
	AssigneeType string `json:"assigneeType"` // "owner" | "bot"
	AssigneeID   string `json:"assigneeId,omitempty"`
	Note         string `json:"note,omitempty"`
}

// BotSuggestion is a read-only next-step proposal created by Look Around.
type BotSuggestion struct {
	ID           string              `json:"id"`
	BotID        string              `json:"botId"`
	Title        string              `json:"title"`
	Reason       string              `json:"reason"`
	ActionPrompt string              `json:"actionPrompt"`
	Status       BotSuggestionStatus `json:"status"`
	ItemID       string              `json:"itemId,omitempty"`
	CreatedAt    time.Time           `json:"createdAt"`
	UpdatedAt    time.Time           `json:"updatedAt"`
}

// BotLookAroundResult returns newly discovered read-only suggestions from a Look Around run.
type BotLookAroundResult struct {
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId,omitempty"`
	Summary   string `json:"summary"`
	// NewSuggestions counts the suggestions this run added; Suggestions lists every open one.
	NewSuggestions int             `json:"newSuggestions"`
	Suggestions    []BotSuggestion `json:"suggestions"`
	RanAt          time.Time       `json:"ranAt"`
}

// BotGroupRoutingMode controls which member bots reply when an owner message has no explicit @mention.
type BotGroupRoutingMode string

const (
	// BotGroupRoutingAuto lets all active bots review a plain message and self-select (irrelevant bots reply [PASS] silently), matching Grok Bot group chats.
	BotGroupRoutingAuto BotGroupRoutingMode = "auto"
	// BotGroupRoutingLead wakes the group's Lead/Coordinator bot (or best-fit member) who can answer or @mention specialists.
	BotGroupRoutingLead BotGroupRoutingMode = "lead"
	// BotGroupRoutingAll wakes every active member bot in parallel and posts all replies.
	BotGroupRoutingAll BotGroupRoutingMode = "all"
	// BotGroupRoutingMentionOnly only wakes bots explicitly targeted via @handle, @all, or ReplyToID.
	BotGroupRoutingMentionOnly BotGroupRoutingMode = "mention_only"
)

// BotGroup is a shared workspace/chat where multiple bots collaborate via @mentions, lead routing, autonomous participation, and handoffs.
type BotGroup struct {
	ID                 string              `json:"id"`
	Name               string              `json:"name"`
	Description        string              `json:"description,omitempty"`
	MemberBotIDs       []string            `json:"memberBotIds"`
	RoutingMode        BotGroupRoutingMode `json:"routingMode,omitempty"`
	LeadBotID          string              `json:"leadBotId,omitempty"`
	MaxAutoHops        int                 `json:"maxAutoHops,omitempty"`
	DisableAutoHandoff bool                `json:"disableAutoHandoff,omitempty"`
	ReadOnly           bool                `json:"readOnly,omitempty"`
	Dir                string              `json:"dir,omitempty"`
	// MemberSessions maps member bot ID -> dedicated group-scoped session ID so group threads stay isolated from 1-on-1 chats.
	MemberSessions map[string]string `json:"memberSessions,omitempty"`
	CreatedAt      time.Time         `json:"createdAt"`
	UpdatedAt      time.Time         `json:"updatedAt"`
}

// EffectiveRoutingMode returns the group's routing mode, defaulting to lead/coordinator routing.
func (g BotGroup) EffectiveRoutingMode() BotGroupRoutingMode {
	switch g.RoutingMode {
	case BotGroupRoutingAuto, BotGroupRoutingLead, BotGroupRoutingAll, BotGroupRoutingMentionOnly:
		return g.RoutingMode
	default:
		return BotGroupRoutingLead
	}
}

// EffectiveMaxAutoHops returns the maximum bot-to-bot handoff depth allowed per owner message.
func (g BotGroup) EffectiveMaxAutoHops() int {
	if g.DisableAutoHandoff {
		return 0
	}
	if g.MaxAutoHops <= 0 {
		return 4
	}
	if g.MaxAutoHops > 10 {
		return 10
	}
	return g.MaxAutoHops
}

// BotGroupMessage is one message in a bot group's shared transcript.
type BotGroupMessage struct {
	ID             string    `json:"id"`
	GroupID        string    `json:"groupId"`
	SenderType     string    `json:"senderType"` // "owner" | "bot" | "system"
	SenderID       string    `json:"senderId,omitempty"`
	SenderHandle   string    `json:"senderHandle,omitempty"`
	SenderName     string    `json:"senderName"`
	Provider       string    `json:"provider,omitempty"`
	Model          string    `json:"model,omitempty"`
	Content        string    `json:"content"`
	Mentions       []string  `json:"mentions,omitempty"`
	SessionID      string    `json:"sessionId,omitempty"`
	ItemID         string    `json:"itemId,omitempty"`
	ReplyToID      string    `json:"replyToId,omitempty"`
	ReplyToSender  string    `json:"replyToSender,omitempty"`
	ReplyToSnippet string    `json:"replyToSnippet,omitempty"`
	Hop            int       `json:"hop,omitempty"`
	IsError        bool      `json:"isError,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
}

// BotGroupFile represents one shared document or artifact inside a bot group's shared folder.
type BotGroupFile struct {
	Name      string    `json:"name"`
	RelPath   string    `json:"relPath"`
	Content   string    `json:"content,omitempty"`
	SizeBytes int64     `json:"sizeBytes"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// BotGroupMemorySnapshot returns a group's shared folder, persistent SHARED_MEMORY.md, and shared files.
type BotGroupMemorySnapshot struct {
	GroupID      string         `json:"groupId"`
	Dir          string         `json:"dir"`
	SharedMemory string         `json:"sharedMemory"`
	Files        []BotGroupFile `json:"files,omitempty"`
}

// BotGroupMemoryUpdateRequest updates a group's shared SHARED_MEMORY.md.
type BotGroupMemoryUpdateRequest struct {
	GroupID string `json:"groupId"`
	Content string `json:"content"`
	Mode    string `json:"mode,omitempty"` // "replace" | "append"
}

// BotGroupFileWriteRequest writes a shared file or note inside a bot group's shared folder.
type BotGroupFileWriteRequest struct {
	GroupID string `json:"groupId"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

// BotGroupFileDeleteRequest deletes a shared file from a bot group's shared folder.
type BotGroupFileDeleteRequest struct {
	GroupID string `json:"groupId"`
	Name    string `json:"name"`
}

// IsGroupPassReply reports whether a bot returned nothing but the silent [PASS] sentinel to skip posting in auto routing mode. A turn with several messages can hold it several times.
func IsGroupPassReply(text string) bool {
	const around = "`*_~.!\"' \t\r\n"
	s := strings.ToUpper(strings.Trim(text, around))
	if s == "" {
		return false
	}
	for s != "" {
		rest, ok := s, false
		for _, mark := range append(silentMarks, "PASS") {
			if rest, ok = strings.CutPrefix(s, mark); ok {
				break
			}
		}
		if !ok {
			return false
		}
		s = strings.TrimLeft(rest, around)
	}
	return true
}

// silentMarks are the ways to write the sentinel that no sentence contains by chance.
var silentMarks = []string{"[NO_REPLY]", "[PASS]", "[SKIP]", "NO_REPLY"}

func silentMarkAt(s string) string {
	for _, mark := range silentMarks {
		if strings.HasPrefix(s, mark) {
			return mark
		}
	}
	return ""
}

// WithoutSilentParts leaves out the messages of a reply that are only the silent sentinel, and is empty when there is no other. The messages of a turn follow each other without a space, so a sentinel counts as one where the text before it is complete and the text after it starts anew. One inside a sentence stays.
func WithoutSilentParts(text string) string {
	text = strings.TrimSpace(text)
	var parts []string
	keep := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	from := 0
	for i := 0; i < len(text); {
		mark := silentMarkAt(text[i:])
		if mark == "" {
			i++
			continue
		}
		before, after := text[from:i], text[i+len(mark):]
		first, last := strings.TrimSpace(before) == "", after == ""
		prev, _ := utf8.DecodeLastRuneInString(before)
		next, _ := utf8.DecodeRuneInString(after)
		starts := first || strings.HasSuffix(before, "\n\n") || strings.ContainsRune(".!?。！？…)）]*", prev) || last && (prev == '\n' || unicode.IsLetter(prev) || unicode.IsDigit(prev))
		ends := last || strings.HasPrefix(after, "\n\n") || first && next == '\n' || unicode.IsLetter(next) || unicode.IsDigit(next) || silentMarkAt(after) != ""
		i += len(mark)
		if starts && ends {
			keep(before)
			from = i
		}
	}
	keep(text[from:])
	return strings.Join(parts, "\n\n")
}

// BotGroupSendRequest posts a message to a bot group and wakes targeted member bots.
type BotGroupSendRequest struct {
	GroupID    string `json:"groupId"`
	SenderType string `json:"senderType,omitempty"` // default "owner"
	SenderID   string `json:"senderId,omitempty"`
	Content    string `json:"content"`
	ItemID     string `json:"itemId,omitempty"`
	ReplyToID  string `json:"replyToId,omitempty"`
	Hop        int    `json:"hop,omitempty"`
	// Kickoff lets a bot-initiated group creation kickoff obey @all and routingMode without waking the sender itself.
	Kickoff bool `json:"kickoff,omitempty"`
}

// BotGroupSendResponse returns the posted message and the member bots woken by routing or @mentions.
type BotGroupSendResponse struct {
	Message    BotGroupMessage `json:"message"`
	WokenBots  []string        `json:"wokenBots,omitempty"`
	SessionIDs []string        `json:"sessionIds,omitempty"`
}

// BotGroupChangedEvent is broadcast whenever a bot group is created, updated, cleared, or deleted.
type BotGroupChangedEvent struct {
	GroupID string    `json:"groupId"`
	Deleted bool      `json:"deleted,omitempty"`
	Cleared bool      `json:"cleared,omitempty"`
	Group   *BotGroup `json:"group,omitempty"`
}

// BotGroupContinueRequest hands off recent group context into a private 1-on-1 chat with one member bot.
type BotGroupContinueRequest struct {
	GroupID string `json:"groupId"`
	BotID   string `json:"botId"`
	Prompt  string `json:"prompt,omitempty"`
}

// BotGroupContinueResponse returns the resulting 1-on-1 bot chat response.
type BotGroupContinueResponse struct {
	Bot     Bot             `json:"bot"`
	Session SessionSnapshot `json:"session"`
}

// BotAccessRule allows one external teammate or identity to ask a bot on a specific connector.
type BotAccessRule struct {
	ID          string           `json:"id"`
	BotID       string           `json:"botId"`
	Source      BotConnectorKind `json:"source"`
	Principal   string           `json:"principal"`
	DisplayName string           `json:"displayName,omitempty"`
	AddedAt     time.Time        `json:"addedAt"`
}

// BotConnector binds an external channel, forge, Google service, webhook, or MCP server to a bot.
type BotConnector struct {
	ID             string           `json:"id"`
	BotID          string           `json:"botId"`
	Kind           BotConnectorKind `json:"kind"`
	Enabled        bool             `json:"enabled"`
	AccountLabel   string           `json:"accountLabel,omitempty"`
	ChannelOrRepo  string           `json:"channelOrRepo,omitempty"`
	HowToAsk       string           `json:"howToAsk,omitempty"`
	WebhookURL     string           `json:"webhookUrl,omitempty"`
	WebhookKeyHint string           `json:"webhookKeyHint,omitempty"`
	SigningEnabled bool             `json:"signingEnabled,omitempty"`
	// AppID names the app in a chat service whose bots belong to one. Empty on upsert keeps the saved one.
	AppID string `json:"appId,omitempty"`
	// SigningSecret is write-only on upsert (e.g. pasting a Slack/GitHub/Linear signing secret); never echoed back.
	SigningSecret string            `json:"signingSecret,omitempty"`
	Config        map[string]string `json:"config,omitempty"`
	UpdatedAt     time.Time         `json:"updatedAt"`
	// Problem says why a chat connector receives no messages now: one of the BotConnectorProblem values.
	Problem string `json:"problem,omitempty"`
	// Refused are the last people a chat connector did not answer because Who Can Ask does not name them, newest first.
	Refused []BotConnectorCaller `json:"refused,omitempty"`
	// OpenURL is the page of a chat service from which one writes to the bot or adds it to a server.
	OpenURL string `json:"openUrl,omitempty"`
}

const (
	// BotConnectorProblemToken means that the service refused the token, or the ID and secret of the app.
	BotConnectorProblemToken = "token"
	// BotConnectorProblemTaken means that another program receives the bot's messages.
	BotConnectorProblemTaken = "taken"
)

// BotConnectorCaller is a person in a chat service. ID never changes there, Username may.
type BotConnectorCaller struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
}

// BotConnectorRotateKeyResponse returns the updated connector and newly minted webhook secret once.
type BotConnectorRotateKeyResponse struct {
	Connector     BotConnector `json:"connector"`
	WebhookSecret string       `json:"webhookSecret"`
}

// BotImportEntry describes one discovered item during a bot import scan.
type BotImportEntry struct {
	Kind    string `json:"kind"` // soul | memory | topic | skill | schedule | connector | skipped
	Label   string `json:"label"`
	Source  string `json:"source,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Content string `json:"content,omitempty"`
}

// BotImportPlan is shown to the user before creating a bot from an external folder or reply.
type BotImportPlan struct {
	SourceDir       string           `json:"sourceDir"`
	SuggestedName   string           `json:"suggestedName"`
	SuggestedHandle string           `json:"suggestedHandle"`
	ComesOver       []BotImportEntry `json:"comesOver,omitempty"`
	Changes         []string         `json:"changes,omitempty"`
	StaysBehind     []BotImportEntry `json:"staysBehind,omitempty"`
	SkippedSecrets  int              `json:"skippedSecrets"`
	RedactedLines   int              `json:"redactedLines"`
}

// BotImportScanRequest inspects a local directory (and optional pasted reply) without modifying it.
type BotImportScanRequest struct {
	SourceDir   string `json:"sourceDir"`
	PastedReply string `json:"pastedReply,omitempty"`
}

// BotImportApplyRequest creates a new bot from an approved import plan; imported automations start paused.
type BotImportApplyRequest struct {
	SourceDir   string   `json:"sourceDir"`
	PastedReply string   `json:"pastedReply,omitempty"`
	Name        string   `json:"name"`
	Handle      string   `json:"handle,omitempty"`
	Provider    string   `json:"provider,omitempty"`
	Model       string   `json:"model,omitempty"`
	Exclude     []string `json:"exclude,omitempty"`
}

// BotImportApplyResponse returns the imported bot, memory snapshot, and paused schedules created.
type BotImportApplyResponse struct {
	Bot             Bot               `json:"bot"`
	Plan            BotImportPlan     `json:"plan"`
	Memory          BotMemorySnapshot `json:"memory"`
	PausedSchedules int               `json:"pausedSchedules"`
}

// BotChangedEvent is broadcast whenever a bot is created, updated, or deleted.
type BotChangedEvent struct {
	BotID   string `json:"botId"`
	Deleted bool   `json:"deleted,omitempty"`
	Bot     *Bot   `json:"bot,omitempty"`
}

func isBotMentionPreByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '.' || c == '_' || c == '%' || c == '+' || c == '-'
}

func isBotMentionWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '_' || c == '-'
}

func isBotHandleAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// NormalizeBotHandle turns a display name or raw handle into a lowercase URL/mention-safe handle.
func NormalizeBotHandle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Fast path: pure ASCII already in canonical handle form needs zero allocations.
	clean := len(s) <= 32 && s[0] != '-' && s[len(s)-1] != '-'
	ascii := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			ascii = false
			clean = false
			break
		}
		if clean && !isBotHandleAlnum(c) && (c != '-' || (i > 0 && s[i-1] == '-')) {
			clean = false
		}
	}
	if clean {
		return s
	}
	if !ascii {
		s = strings.ToLower(s)
	}
	s = strings.TrimPrefix(s, "@")
	var buf [32]byte
	n := 0
	pendingDash := false
	for i := 0; i < len(s) && n < len(buf); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if isBotHandleAlnum(c) {
			if pendingDash && n > 0 {
				buf[n] = '-'
				n++
				if n == len(buf) {
					break
				}
			}
			pendingDash = false
			buf[n] = c
			n++
		} else if n > 0 {
			pendingDash = true
		}
	}
	for n > 0 && buf[n-1] == '-' {
		n--
	}
	if n == 0 {
		return ""
	}
	return string(buf[:n])
}

// ValidateBotHandle checks that a normalized bot handle is non-empty and safe as a folder name.
func ValidateBotHandle(handle string) error {
	h := NormalizeBotHandle(handle)
	if h == "" {
		return errors.New("bot handle must contain at least one letter or digit")
	}
	if h != handle {
		return fmt.Errorf("bot handle %q must be lowercase letters, digits, or hyphens (try %q)", handle, h)
	}
	return nil
}

// ExtractBotMentions returns unique lowercase @handles referenced in text, preserving order.
func ExtractBotMentions(text string) []string {
	if strings.IndexByte(text, '@') < 0 {
		return nil
	}
	var seen map[string]bool
	var out []string
	n := len(text)
	for pos := 0; pos < n; {
		off := strings.IndexByte(text[pos:], '@')
		if off < 0 {
			break
		}
		at := pos + off
		pos = at + 1
		if at > 0 && isBotMentionPreByte(text[at-1]) {
			continue
		}
		if pos >= n {
			break
		}
		first := text[pos]
		if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || (first >= '0' && first <= '9')) {
			continue
		}
		end := pos + 1
		limit := min(n, pos+32)
		for end < limit && isBotMentionWordByte(text[end]) {
			end++
		}
		h := NormalizeBotHandle(text[pos:end])
		pos = end
		if h == "" {
			continue
		}
		if seen == nil {
			seen = map[string]bool{h: true}
			out = append(out, h)
		} else if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

// HasBroadcastMention reports whether text contains a group-wide @all / @everyone / @所有人 mention.
func HasBroadcastMention(text string) bool {
	if strings.IndexByte(text, '@') < 0 {
		return false
	}
	n := len(text)
	for pos := 0; pos < n; {
		off := strings.IndexByte(text[pos:], '@')
		if off < 0 {
			return false
		}
		at := pos + off
		pos = at + 1
		if at > 0 && isBotMentionPreByte(text[at-1]) {
			continue
		}
		rest := text[pos:]
		matchLen := 0
		switch {
		case len(rest) >= 3 && strings.EqualFold(rest[:3], "all"):
			matchLen = 3
		case len(rest) >= 8 && strings.EqualFold(rest[:8], "everyone"):
			matchLen = 8
		case strings.HasPrefix(rest, "所有人"):
			matchLen = len("所有人")
		case strings.HasPrefix(rest, "全员"):
			matchLen = len("全员")
		case strings.HasPrefix(rest, "全員"):
			matchLen = len("全員")
		}
		if matchLen > 0 {
			after := pos + matchLen
			if after == n || !isBotMentionWordByte(text[after]) {
				return true
			}
		}
	}
	return false
}

// MatchGroupMemberMentions resolves @handle and @DisplayName mentions against a group's member roster, preserving mention order.
func MatchGroupMemberMentions(text string, members []Bot) []string {
	if len(members) == 0 || strings.TrimSpace(text) == "" {
		return nil
	}
	byHandle := make(map[string]Bot, len(members))
	for _, m := range members {
		byHandle[strings.ToLower(m.Handle)] = m
	}
	seen := make(map[string]bool)
	var out []string
	for _, h := range ExtractBotMentions(text) {
		if b, ok := byHandle[h]; ok && !seen[b.Handle] {
			seen[b.Handle] = true
			out = append(out, b.Handle)
		}
	}
	// Also match @DisplayName (supports Unicode / Chinese / spaced bot names).
	lowerText := strings.ToLower(text)
	for _, m := range members {
		if seen[m.Handle] {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(m.Name))
		if name == "" {
			continue
		}
		needle := "@" + name
		idx := strings.Index(lowerText, needle)
		for idx >= 0 {
			validLeft := idx == 0
			if !validLeft {
				prev := lowerText[idx-1]
				validLeft = !((prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || prev == '.' || prev == '_' || prev == '%' || prev == '+' || prev == '-')
			}
			if validLeft {
				seen[m.Handle] = true
				out = append(out, m.Handle)
				break
			}
			next := strings.Index(lowerText[idx+1:], needle)
			if next < 0 {
				break
			}
			idx = idx + 1 + next
		}
	}
	return out
}

// FormatBotHowToAsk returns the user-facing "How to ask" line for a connector and bot handle.
func FormatBotHowToAsk(kind BotConnectorKind, handle, target string) string {
	h := NormalizeBotHandle(handle)
	if h == "" {
		h = "bot"
	}
	switch kind {
	case BotConnectorSlack:
		if target != "" {
			return fmt.Sprintf("Mention @%s in %s or DM @%s", h, target, h)
		}
		return fmt.Sprintf("Mention @%s in a channel or send a DM", h)
	case BotConnectorGitHub:
		if target != "" {
			return fmt.Sprintf("Mention @kaji %s on an issue or PR in %s", h, target)
		}
		return fmt.Sprintf("Mention @kaji %s on an issue or pull request", h)
	case BotConnectorLinear:
		return fmt.Sprintf("Mention @Kaji %s on an issue or add label bot:%s", h, h)
	case BotConnectorGoogle:
		return "Triggers automations on new Gmail messages and upcoming Calendar events"
	case BotConnectorWebhook:
		return "POST JSON to the webhook URL with X-Kaji-Signature-256"
	case BotConnectorMCP:
		return "Available as a bot-scoped MCP tool server"
	case BotConnectorTelegram:
		return "Write to the bot in Telegram, or mention it in a group"
	case BotConnectorDiscord:
		return "Write to the bot in Discord, or mention it in a channel"
	case BotConnectorFeishu:
		return "Write to the bot in Feishu, or mention it in a group"
	case BotConnectorLark:
		return "Write to the bot in Lark, or mention it in a group"
	case BotConnectorDingTalk:
		return "Write to the robot in DingTalk, or mention it in a group"
	default:
		return fmt.Sprintf("Ask @%s in chat", h)
	}
}
