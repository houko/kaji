package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListBots returns all Orca bots on this daemon.
func (c *Client) ListBots(ctx context.Context) ([]protocol.Bot, error) {
	var out struct {
		Bots []protocol.Bot `json:"bots"`
	}
	err := c.Call(ctx, protocol.MsgBotListReq, map[string]any{}, &out)
	return out.Bots, err
}

// GetBot fetches a single bot by ID or @handle.
func (c *Client) GetBot(ctx context.Context, idOrHandle string) (protocol.Bot, error) {
	var out protocol.Bot
	err := c.Call(ctx, protocol.MsgBotGetReq, map[string]any{"botId": idOrHandle}, &out)
	return out, err
}

// CreateBot creates a new bot from scratch or a built-in template.
func (c *Client) CreateBot(ctx context.Context, req protocol.BotCreateRequest) (protocol.Bot, error) {
	var out protocol.Bot
	err := c.Call(ctx, protocol.MsgBotCreateReq, req, &out)
	return out, err
}

// UpdateBot updates a bot's profile, provider/model, permission mode, pause state, or proactive settings.
func (c *Client) UpdateBot(ctx context.Context, req protocol.BotUpdateRequest) (protocol.Bot, error) {
	var out protocol.Bot
	err := c.Call(ctx, protocol.MsgBotUpdateReq, req, &out)
	return out, err
}

// DeleteBot removes a bot record (and optionally its disk directory).
func (c *Client) DeleteBot(ctx context.Context, idOrHandle string, removeFiles bool) error {
	return c.Call(ctx, protocol.MsgBotDeleteReq, map[string]any{
		"botId":       idOrHandle,
		"removeFiles": removeFiles,
	}, nil)
}

// SetPrimaryBot designates idOrHandle as the global primary (chief-of-staff) bot,
// or clears the primary bot when idOrHandle is empty.
func (c *Client) SetPrimaryBot(ctx context.Context, idOrHandle string) (*protocol.Bot, error) {
	var out struct {
		Bot          *protocol.Bot `json:"bot"`
		PrimaryBotID string        `json:"primaryBotId"`
	}
	err := c.Call(ctx, protocol.MsgBotSetPrimaryReq, map[string]any{"botId": idOrHandle}, &out)
	return out.Bot, err
}

// ListBotTemplates returns all 24 built-in Orca bot templates.
func (c *Client) ListBotTemplates(ctx context.Context) ([]protocol.BotTemplate, error) {
	var out struct {
		Templates []protocol.BotTemplate `json:"templates"`
	}
	err := c.Call(ctx, protocol.MsgBotTemplatesReq, map[string]any{}, &out)
	return out.Templates, err
}

// ChatBot sends a prompt to a bot's home agent session.
func (c *Client) ChatBot(ctx context.Context, req protocol.BotChatRequest) (protocol.BotChatResponse, error) {
	var out protocol.BotChatResponse
	err := c.Call(ctx, protocol.MsgBotChatReq, req, &out)
	return out, err
}

// SpawnBotWorker delegates code work from a bot to an isolated git worktree worker.
func (c *Client) SpawnBotWorker(ctx context.Context, req protocol.BotWorkerSpawnRequest) (protocol.BotWorkerSpawnResponse, error) {
	var out protocol.BotWorkerSpawnResponse
	err := c.Call(ctx, protocol.MsgBotWorkerSpawnReq, req, &out)
	return out, err
}

// GetBotMemory reads a bot's SOUL.md, MEMORY.md, topics, and skills snapshot.
func (c *Client) GetBotMemory(ctx context.Context, idOrHandle string) (protocol.BotMemorySnapshot, error) {
	var out protocol.BotMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotMemoryGetReq, map[string]any{"botId": idOrHandle}, &out)
	return out, err
}

// SetBotSoul replaces a bot's SOUL.md.
func (c *Client) SetBotSoul(ctx context.Context, botID, content string) (protocol.BotMemorySnapshot, error) {
	var out protocol.BotMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotSoulSetReq, protocol.BotTextUpdateRequest{BotID: botID, Content: content}, &out)
	return out, err
}

// SetBotMemory replaces a bot's MEMORY.md (keeping an undo backup).
func (c *Client) SetBotMemory(ctx context.Context, botID, content string) (protocol.BotMemorySnapshot, error) {
	var out protocol.BotMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotMemorySetReq, protocol.BotTextUpdateRequest{BotID: botID, Content: content}, &out)
	return out, err
}

// SetBotMemoryTopic creates, updates, or deletes (when content is empty) a memory/<slug>.md topic file.
func (c *Client) SetBotMemoryTopic(ctx context.Context, botID, slug, content string) (protocol.BotMemorySnapshot, error) {
	var out protocol.BotMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotMemoryTopicSetReq, protocol.BotTextUpdateRequest{BotID: botID, Slug: slug, Content: content}, &out)
	return out, err
}

// SetBotSkill creates, updates, or deletes (when content is empty) a skills/<slug>/SKILL.md file.
func (c *Client) SetBotSkill(ctx context.Context, botID, slug, content string) (protocol.BotMemorySnapshot, error) {
	var out protocol.BotMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotSkillSetReq, protocol.BotTextUpdateRequest{BotID: botID, Slug: slug, Content: content}, &out)
	return out, err
}

// RunBotMemoryUpkeep triggers a no-tools memory tidy-up pass on the bot.
func (c *Client) RunBotMemoryUpkeep(ctx context.Context, idOrHandle string) (protocol.BotMemoryUpkeepResult, error) {
	var out protocol.BotMemoryUpkeepResult
	err := c.Call(ctx, protocol.MsgBotMemoryUpkeepReq, map[string]any{"botId": idOrHandle}, &out)
	return out, err
}

// UndoBotMemory restores the previous MEMORY.md snapshot.
func (c *Client) UndoBotMemory(ctx context.Context, idOrHandle string) (protocol.BotMemorySnapshot, error) {
	var out protocol.BotMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotMemoryUndoReq, map[string]any{"botId": idOrHandle}, &out)
	return out, err
}

// ListBotItems returns tracked work items for a bot, group, or across all bots.
func (c *Client) ListBotItems(ctx context.Context, req protocol.BotItemListRequest) ([]protocol.BotItem, error) {
	var out struct {
		Items []protocol.BotItem `json:"items"`
	}
	err := c.Call(ctx, protocol.MsgBotItemListReq, req, &out)
	return out.Items, err
}

// UpsertBotItem creates or updates a bot work item.
func (c *Client) UpsertBotItem(ctx context.Context, item protocol.BotItem) (protocol.BotItem, error) {
	var out protocol.BotItem
	err := c.Call(ctx, protocol.MsgBotItemUpsertReq, item, &out)
	return out, err
}

// ReplyBotItem answers a Needs You item or adds a comment and wakes the bot.
func (c *Client) ReplyBotItem(ctx context.Context, req protocol.BotItemReplyRequest) (protocol.BotItem, error) {
	var out protocol.BotItem
	err := c.Call(ctx, protocol.MsgBotItemReplyReq, req, &out)
	return out, err
}

// ReassignBotItem transfers an item to the owner or another bot.
func (c *Client) ReassignBotItem(ctx context.Context, req protocol.BotItemReassignRequest) (protocol.BotItem, error) {
	var out protocol.BotItem
	err := c.Call(ctx, protocol.MsgBotItemReassignReq, req, &out)
	return out, err
}

// DeleteBotItem deletes a bot work item.
func (c *Client) DeleteBotItem(ctx context.Context, itemID string) error {
	return c.Call(ctx, protocol.MsgBotItemDeleteReq, map[string]any{"itemId": itemID}, nil)
}

// RunBotLookAround runs a read-only Look Around scan producing suggestions.
func (c *Client) RunBotLookAround(ctx context.Context, idOrHandle string) (protocol.BotLookAroundResult, error) {
	var out protocol.BotLookAroundResult
	err := c.Call(ctx, protocol.MsgBotLookAroundReq, map[string]any{"botId": idOrHandle}, &out)
	return out, err
}

// ListBotSuggestions returns Look Around suggestions for a bot.
func (c *Client) ListBotSuggestions(ctx context.Context, idOrHandle string, includeResolved bool) ([]protocol.BotSuggestion, error) {
	var out struct {
		Suggestions []protocol.BotSuggestion `json:"suggestions"`
	}
	err := c.Call(ctx, protocol.MsgBotSuggestionListReq, map[string]any{
		"botId":           idOrHandle,
		"includeResolved": includeResolved,
	}, &out)
	return out.Suggestions, err
}

// AcceptBotSuggestion turns an open suggestion into an active work item and wakes the bot.
func (c *Client) AcceptBotSuggestion(ctx context.Context, suggestionID string) (protocol.BotItem, error) {
	var out protocol.BotItem
	err := c.Call(ctx, protocol.MsgBotSuggestionAcceptReq, map[string]any{"suggestionId": suggestionID}, &out)
	return out, err
}

// DismissBotSuggestion marks a Look Around suggestion dismissed.
func (c *Client) DismissBotSuggestion(ctx context.Context, suggestionID string) (protocol.BotSuggestion, error) {
	var out protocol.BotSuggestion
	err := c.Call(ctx, protocol.MsgBotSuggestionDismissReq, map[string]any{"suggestionId": suggestionID}, &out)
	return out, err
}

// ListBotGroups lists all multi-bot groups.
func (c *Client) ListBotGroups(ctx context.Context) ([]protocol.BotGroup, error) {
	var out struct {
		Groups []protocol.BotGroup `json:"groups"`
	}
	err := c.Call(ctx, protocol.MsgBotGroupListReq, map[string]any{}, &out)
	return out.Groups, err
}

// UpsertBotGroup creates or updates a bot group.
func (c *Client) UpsertBotGroup(ctx context.Context, g protocol.BotGroup) (protocol.BotGroup, error) {
	var out protocol.BotGroup
	err := c.Call(ctx, protocol.MsgBotGroupUpsertReq, g, &out)
	return out, err
}

// DeleteBotGroup deletes a bot group and its transcript.
func (c *Client) DeleteBotGroup(ctx context.Context, groupID string) error {
	return c.Call(ctx, protocol.MsgBotGroupDeleteReq, map[string]any{"groupId": groupID}, nil)
}

// ListBotGroupMessages returns the recent messages in a bot group.
func (c *Client) ListBotGroupMessages(ctx context.Context, groupID string, limit int) ([]protocol.BotGroupMessage, error) {
	var out struct {
		Messages []protocol.BotGroupMessage `json:"messages"`
	}
	err := c.Call(ctx, protocol.MsgBotGroupMessagesReq, map[string]any{"groupId": groupID, "limit": limit}, &out)
	return out.Messages, err
}

// SendBotGroupMessage posts a message to a bot group and wakes targeted member bots.
func (c *Client) SendBotGroupMessage(ctx context.Context, req protocol.BotGroupSendRequest) (protocol.BotGroupSendResponse, error) {
	var out protocol.BotGroupSendResponse
	err := c.Call(ctx, protocol.MsgBotGroupSendReq, req, &out)
	return out, err
}

// StopBotGroup stops all running bot agents in a group and cancels pending handoffs.
func (c *Client) StopBotGroup(ctx context.Context, groupID string) (int, error) {
	var out struct {
		Stopped int `json:"stopped"`
	}
	err := c.Call(ctx, protocol.MsgBotGroupStopReq, map[string]any{"groupId": groupID}, &out)
	return out.Stopped, err
}

// ClearBotGroupMessages clears a group's transcript and rotates its member group agents.
func (c *Client) ClearBotGroupMessages(ctx context.Context, groupID string) (protocol.BotGroup, error) {
	var out protocol.BotGroup
	err := c.Call(ctx, protocol.MsgBotGroupClearReq, map[string]any{"groupId": groupID}, &out)
	return out, err
}

// ContinueBotGroupWithBot hands off recent group chat context into a 1-on-1 chat with one member bot.
func (c *Client) ContinueBotGroupWithBot(ctx context.Context, req protocol.BotGroupContinueRequest) (protocol.BotGroupContinueResponse, error) {
	var out protocol.BotGroupContinueResponse
	err := c.Call(ctx, protocol.MsgBotGroupContinueReq, req, &out)
	return out, err
}

// GetBotGroupMemory fetches a group's shared SHARED_MEMORY.md and shared workspace files.
func (c *Client) GetBotGroupMemory(ctx context.Context, groupID string) (protocol.BotGroupMemorySnapshot, error) {
	var out protocol.BotGroupMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotGroupMemoryGetReq, map[string]any{"groupId": groupID}, &out)
	return out, err
}

// SetBotGroupMemory updates a group's shared SHARED_MEMORY.md.
func (c *Client) SetBotGroupMemory(ctx context.Context, req protocol.BotGroupMemoryUpdateRequest) (protocol.BotGroupMemorySnapshot, error) {
	var out protocol.BotGroupMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotGroupMemorySetReq, req, &out)
	return out, err
}

// WriteBotGroupFile writes a shared document inside a bot group's shared directory.
func (c *Client) WriteBotGroupFile(ctx context.Context, req protocol.BotGroupFileWriteRequest) (protocol.BotGroupMemorySnapshot, error) {
	var out protocol.BotGroupMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotGroupFileWriteReq, req, &out)
	return out, err
}

// DeleteBotGroupFile removes a shared document from a bot group's shared directory.
func (c *Client) DeleteBotGroupFile(ctx context.Context, req protocol.BotGroupFileDeleteRequest) (protocol.BotGroupMemorySnapshot, error) {
	var out protocol.BotGroupMemorySnapshot
	err := c.Call(ctx, protocol.MsgBotGroupFileDeleteReq, req, &out)
	return out, err
}

// ListBotAccessRules lists Who Can Ask allowlist rules for a bot.
func (c *Client) ListBotAccessRules(ctx context.Context, idOrHandle string) ([]protocol.BotAccessRule, error) {
	var out struct {
		Rules []protocol.BotAccessRule `json:"rules"`
	}
	err := c.Call(ctx, protocol.MsgBotAccessListReq, map[string]any{"botId": idOrHandle}, &out)
	return out.Rules, err
}

// AddBotAccessRule adds an allowlist entry to Who Can Ask.
func (c *Client) AddBotAccessRule(ctx context.Context, rule protocol.BotAccessRule) (protocol.BotAccessRule, error) {
	var out protocol.BotAccessRule
	err := c.Call(ctx, protocol.MsgBotAccessAddReq, rule, &out)
	return out, err
}

// RemoveBotAccessRule removes one allowlist rule.
func (c *Client) RemoveBotAccessRule(ctx context.Context, ruleID string) error {
	return c.Call(ctx, protocol.MsgBotAccessRemoveReq, map[string]any{"ruleId": ruleID}, nil)
}

// KeepBotOwnerOnly removes all external Who Can Ask rules so only the owner can ask the bot.
func (c *Client) KeepBotOwnerOnly(ctx context.Context, idOrHandle string) error {
	return c.Call(ctx, protocol.MsgBotAccessOwnerOnlyReq, map[string]any{"botId": idOrHandle}, nil)
}

// ListBotConnectors lists external connectors attached to a bot.
func (c *Client) ListBotConnectors(ctx context.Context, idOrHandle string) ([]protocol.BotConnector, error) {
	var out struct {
		Connectors []protocol.BotConnector `json:"connectors"`
	}
	err := c.Call(ctx, protocol.MsgBotConnectorListReq, map[string]any{"botId": idOrHandle}, &out)
	return out.Connectors, err
}

// UpsertBotConnector creates or updates a bot connector.
func (c *Client) UpsertBotConnector(ctx context.Context, conn protocol.BotConnector) (protocol.BotConnector, error) {
	var out protocol.BotConnector
	err := c.Call(ctx, protocol.MsgBotConnectorUpsertReq, conn, &out)
	return out, err
}

// RotateBotConnectorKey generates a new HMAC-SHA256 webhook signing secret (returned once).
func (c *Client) RotateBotConnectorKey(ctx context.Context, connectorID string) (protocol.BotConnectorRotateKeyResponse, error) {
	var out protocol.BotConnectorRotateKeyResponse
	err := c.Call(ctx, protocol.MsgBotConnectorRotateKeyReq, map[string]any{"connectorId": connectorID}, &out)
	return out, err
}

// DeleteBotConnector deletes a connector from a bot.
func (c *Client) DeleteBotConnector(ctx context.Context, connectorID string) error {
	return c.Call(ctx, protocol.MsgBotConnectorDeleteReq, map[string]any{"connectorId": connectorID}, nil)
}

// ScanBotImport inspects a folder (and optional pasted reply) without modifying it.
func (c *Client) ScanBotImport(ctx context.Context, req protocol.BotImportScanRequest) (protocol.BotImportPlan, error) {
	var out protocol.BotImportPlan
	err := c.Call(ctx, protocol.MsgBotImportScanReq, req, &out)
	return out, err
}

// ApplyBotImport creates a bot from a scanned folder/reply with all imported schedules paused.
func (c *Client) ApplyBotImport(ctx context.Context, req protocol.BotImportApplyRequest) (protocol.BotImportApplyResponse, error) {
	var out protocol.BotImportApplyResponse
	err := c.Call(ctx, protocol.MsgBotImportApplyReq, req, &out)
	return out, err
}

func (c *Client) StudioControl(ctx context.Context, req protocol.StudioControl) (protocol.BotItem, error) {
	var out protocol.BotItem
	err := c.Call(ctx, protocol.MsgStudioControlReq, req, &out)
	return out, err
}

// StudioOrder commissions a team in one product workspace.
func (c *Client) StudioOrder(ctx context.Context, req protocol.StudioOrder) (protocol.BotItem, error) {
	var out protocol.BotItem
	err := c.Call(ctx, protocol.MsgStudioOrderReq, req, &out)
	return out, err
}

func (c *Client) StudioReports(ctx context.Context) ([]protocol.StudioReport, error) {
	var out []protocol.StudioReport
	err := c.Call(ctx, protocol.MsgStudioReportsReq, struct{}{}, &out)
	return out, err
}

func (c *Client) StudioStaff(ctx context.Context) ([]protocol.StudioEmployee, error) {
	var out []protocol.StudioEmployee
	err := c.Call(ctx, protocol.MsgStudioStaffReq, struct{}{}, &out)
	return out, err
}

func (c *Client) Employ(ctx context.Context, e protocol.StudioEmployee) (protocol.StudioEmployee, error) {
	var out protocol.StudioEmployee
	err := c.Call(ctx, protocol.MsgStudioEmployReq, e, &out)
	return out, err
}

func (c *Client) StudioOperations(ctx context.Context) (protocol.StudioOperations, error) {
	var out protocol.StudioOperations
	err := c.Call(ctx, protocol.MsgStudioOperationsReq, struct{}{}, &out)
	return out, err
}

func (c *Client) SetStudioLimits(ctx context.Context, v protocol.StudioLimits) (protocol.StudioLimits, error) {
	var out protocol.StudioLimits
	err := c.Call(ctx, protocol.MsgStudioLimitsReq, v, &out)
	return out, err
}

// SetStudioProfile saves the company profile. Revision must match the stored profile.
func (c *Client) SetStudioProfile(ctx context.Context, v protocol.StudioProfile) (protocol.StudioProfile, error) {
	var out protocol.StudioProfile
	err := c.Call(ctx, protocol.MsgStudioProfileReq, v, &out)
	return out, err
}

func (c *Client) StudioPackage(ctx context.Context, it protocol.BotItem) (protocol.StudioPackage, error) {
	var out protocol.StudioPackage
	err := c.Call(ctx, protocol.MsgStudioPackageReq, protocol.StudioControl{ItemID: it.ID, UpdatedAt: it.UpdatedAt}, &out)
	return out, err
}
