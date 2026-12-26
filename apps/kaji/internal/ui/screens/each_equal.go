package screens

import (
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func equalTimePtr(a, b *time.Time) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return companydata.EqualTime(*a, *b)
}

func equalAnyMap(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func equalWorktreeRemovalErrorPtr(a, b *protocol.WorktreeRemovalError) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Message == b.Message &&
		a.Partial == b.Partial &&
		a.Force == b.Force &&
		companydata.EqualTime(a.At, b.At)
}

func EqualWorkspace(a, b protocol.Workspace) bool {
	return a.ID == b.ID &&
		a.ProjectID == b.ProjectID &&
		a.Title == b.Title &&
		a.TitleSource == b.TitleSource &&
		a.Cwd == b.Cwd &&
		a.Kind == b.Kind &&
		a.Branch == b.Branch &&
		a.BaseBranch == b.BaseBranch &&
		a.Pinned == b.Pinned &&
		a.Archived == b.Archived &&
		slices.Equal(a.LabelIDs, b.LabelIDs) &&
		a.BoardStatus == b.BoardStatus &&
		maps.Equal(a.Env, b.Env) &&
		a.ArenaGroupID == b.ArenaGroupID &&
		a.ArenaPrompt == b.ArenaPrompt &&
		companydata.EqualCheckoutStatusPtr(a.CheckoutStatus, b.CheckoutStatus) &&
		slices.Equal(a.ActiveSessionIDs, b.ActiveSessionIDs) &&
		a.Sequence == b.Sequence &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		equalTimePtr(a.ArchivedAt, b.ArchivedAt) &&
		a.OriginalWorkDir == b.OriginalWorkDir &&
		a.ArenaStart == b.ArenaStart &&
		slices.Equal(a.ArchivedSessionIDs, b.ArchivedSessionIDs) &&
		slices.Equal(a.RepositoryWorktrees, b.RepositoryWorktrees) &&
		equalWorktreeRemovalErrorPtr(a.WorktreeRemovalError, b.WorktreeRemovalError) &&
		a.WorktreePort == b.WorktreePort &&
		a.SetupBlocked == b.SetupBlocked &&
		a.AutoArchivedPRURL == b.AutoArchivedPRURL &&
		companydata.EqualPtr(a.UntrustedSource, b.UntrustedSource) &&
		equalTimePtr(a.SnoozedUntil, b.SnoozedUntil) &&
		a.Comment == b.Comment &&
		equalTimePtr(a.CommentUpdatedAt, b.CommentUpdatedAt) &&
		a.ParentWorkspaceID == b.ParentWorkspaceID &&
		a.CreatedBy == b.CreatedBy &&
		a.CreatorSessionID == b.CreatorSessionID &&
		a.BoardCardID == b.BoardCardID &&
		a.Muted == b.Muted &&
		equalTimePtr(a.MutedUntil, b.MutedUntil) &&
		a.Color == b.Color
}

func EqualArenaGroupView(a, b ArenaGroupView) bool {
	return a.GroupID == b.GroupID &&
		a.Prompt == b.Prompt &&
		slices.EqualFunc(a.Lanes, b.Lanes, EqualWorkspace)
}

func equalUsageSnapshot(a, b protocol.UsageSnapshot) bool {
	return a.Provider == b.Provider &&
		a.Label == b.Label &&
		a.Status == b.Status &&
		a.Plan == b.Plan &&
		a.UsedPercent == b.UsedPercent &&
		a.CostUSD == b.CostUSD &&
		a.InputTokens == b.InputTokens &&
		a.OutputToken == b.OutputToken &&
		a.Sessions == b.Sessions &&
		a.ResetAt == b.ResetAt &&
		a.Error == b.Error &&
		a.ErrorCode == b.ErrorCode &&
		companydata.EqualTime(a.FetchedAt, b.FetchedAt) &&
		slices.Equal(a.Metrics, b.Metrics)
}

func EqualBoardCard(a, b protocol.BoardCard) bool {
	return a.ID == b.ID &&
		a.BoardID == b.BoardID &&
		a.Title == b.Title &&
		a.Prompt == b.Prompt &&
		slices.Equal(a.Attachments, b.Attachments) &&
		a.Status == b.Status &&
		a.Order == b.Order &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.ModeID == b.ModeID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.SessionID == b.SessionID &&
		a.LastMessage == b.LastMessage &&
		a.Error == b.Error &&
		a.NeedsYou == b.NeedsYou &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		equalTimePtr(a.StartedAt, b.StartedAt) &&
		equalTimePtr(a.FinishedAt, b.FinishedAt) &&
		companydata.EqualPtr(a.Issue, b.Issue)
}

func equalQueuedMessage(a, b protocol.QueuedMessage) bool {
	return a.ID == b.ID &&
		a.Text == b.Text &&
		slices.Equal(a.Attachments, b.Attachments) &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.ClientMessageID == b.ClientMessageID &&
		companydata.EqualPtr(a.Source, b.Source) &&
		companydata.EqualPtr(a.TurnStallMinutes, b.TurnStallMinutes)
}

func equalLaterMessage(a, b protocol.LaterMessage) bool {
	return a.ID == b.ID && a.Text == b.Text && slices.Equal(a.Attachments, b.Attachments) && a.SendAt.Equal(b.SendAt) && a.CreatedAt.Equal(b.CreatedAt) && a.Error == b.Error
}

func equalPermissionRequest(a, b protocol.SessionPermissionRequest) bool {
	return a.ID == b.ID &&
		a.SessionID == b.SessionID &&
		a.ToolName == b.ToolName &&
		a.Title == b.Title &&
		a.Description == b.Description &&
		a.Command == b.Command &&
		a.FilePath == b.FilePath &&
		equalAnyMap(a.Input, b.Input) &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.Resolved == b.Resolved &&
		a.Decision == b.Decision &&
		slices.Equal(a.AlwaysRules, b.AlwaysRules) &&
		companydata.EqualPtr(a.AutoReview, b.AutoReview)
}

func equalQuestionItem(a, b protocol.SessionQuestionItem) bool {
	return a.Header == b.Header &&
		a.Question == b.Question &&
		a.MultiSelect == b.MultiSelect &&
		a.OptionsOnly == b.OptionsOnly &&
		slices.Equal(a.Options, b.Options)
}

func equalQuestionRequest(a, b protocol.SessionQuestionRequest) bool {
	return a.ID == b.ID &&
		a.SessionID == b.SessionID &&
		a.Kind == b.Kind &&
		a.Title == b.Title &&
		a.PlanText == b.PlanText &&
		slices.EqualFunc(a.Questions, b.Questions, equalQuestionItem) &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.Resolved == b.Resolved
}

func equalPersistencePtr(a, b *protocol.SessionPersistenceHandle) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Provider == b.Provider &&
		a.ProviderSessionID == b.ProviderSessionID &&
		a.NativeHandle == b.NativeHandle &&
		equalAnyMap(a.Metadata, b.Metadata)
}

func equalBackgroundWorkItem(a, b protocol.BackgroundWorkItem) bool {
	return a.ID == b.ID &&
		a.Kind == b.Kind &&
		a.Description == b.Description &&
		a.Command == b.Command &&
		companydata.EqualTime(a.StartedAt, b.StartedAt) &&
		a.CanStop == b.CanStop &&
		a.StopToken == b.StopToken &&
		a.Idle == b.Idle
}

func equalProviderSubagent(a, b protocol.ProviderSubagent) bool {
	return a.ID == b.ID &&
		a.ParentSessionID == b.ParentSessionID &&
		a.ParentSubagentID == b.ParentSubagentID &&
		a.Provider == b.Provider &&
		a.Title == b.Title &&
		a.Description == b.Description &&
		a.Status == b.Status &&
		a.ToolCallID == b.ToolCallID &&
		a.Cwd == b.Cwd &&
		a.Subtitle == b.Subtitle &&
		a.Dismissed == b.Dismissed &&
		a.Background == b.Background &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func equalWaitingOnPtr(a, b *protocol.SessionWaitingOn) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return slices.Equal(a.SessionIDs, b.SessionIDs) && a.Subagents == b.Subagents && a.Lock == b.Lock
}

func equalUsageLimitPtr(a, b *protocol.SessionUsageLimit) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.RunID == b.RunID &&
		equalTimePtr(a.ResetAt, b.ResetAt) &&
		a.AutoResume == b.AutoResume &&
		a.Mode == b.Mode
}

func equalSessionGoalPtr(a, b *protocol.SessionGoal) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Objective == b.Objective &&
		a.Status == b.Status &&
		companydata.EqualTime(a.StartedAt, b.StartedAt) &&
		a.Turns == b.Turns &&
		a.TokensUsed == b.TokensUsed &&
		a.NoProgressStreak == b.NoProgressStreak &&
		a.MaxTurns == b.MaxTurns &&
		a.BudgetTokens == b.BudgetTokens &&
		a.NoProgressLimit == b.NoProgressLimit &&
		a.LastReason == b.LastReason &&
		equalTimePtr(a.ResetAt, b.ResetAt) &&
		a.RunID == b.RunID
}

func equalSessionLimitsPtr(a, b *protocol.SessionLimits) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return companydata.EqualPtr(a.TurnMaxMinutes, b.TurnMaxMinutes) &&
		companydata.EqualPtr(a.TurnMaxCostUSD, b.TurnMaxCostUSD) &&
		companydata.EqualPtr(a.MaxCostUSD, b.MaxCostUSD) &&
		companydata.EqualPtr(a.Budget, b.Budget) &&
		a.CostUsedUSD == b.CostUsedUSD &&
		companydata.EqualPtr(a.Stop, b.Stop)
}

func equalMoveProposalPtr(a, b *protocol.SessionMoveProposal) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.HostID == b.HostID &&
		a.HostName == b.HostName &&
		a.Mode == b.Mode &&
		a.Reason == b.Reason &&
		companydata.EqualTime(a.RequestedAt, b.RequestedAt)
}

func EqualSessionSnapshot(a, b protocol.SessionSnapshot) bool {
	return a.ID == b.ID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.ProjectID == b.ProjectID &&
		a.Cwd == b.Cwd &&
		a.Title == b.Title &&
		a.TitleSource == b.TitleSource &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.Mode == b.Mode &&
		a.ThinkingOption == b.ThinkingOption &&
		a.Status == b.Status &&
		a.ActiveTurnID == b.ActiveTurnID &&
		a.ParentSessionID == b.ParentSessionID &&
		a.Archived == b.Archived &&
		a.AttentionRequired == b.AttentionRequired &&
		a.AttentionReason == b.AttentionReason &&
		equalTimePtr(a.AttentionTimestamp, b.AttentionTimestamp) &&
		a.LastError == b.LastError &&
		equalPersistencePtr(a.Persistence, b.Persistence) &&
		companydata.EqualPtr(a.Usage, b.Usage) &&
		slices.Equal(a.Metrics, b.Metrics) &&
		slices.EqualFunc(a.PendingPermissions, b.PendingPermissions, equalPermissionRequest) &&
		slices.EqualFunc(a.PendingQuestions, b.PendingQuestions, equalQuestionRequest) &&
		slices.EqualFunc(a.QueuedMessages, b.QueuedMessages, equalQueuedMessage) &&
		slices.EqualFunc(a.LaterMessages, b.LaterMessages, equalLaterMessage) &&
		maps.Equal(a.Labels, b.Labels) &&
		equalAnyMap(a.ProviderOptions, b.ProviderOptions) &&
		a.Epoch == b.Epoch &&
		a.LastSequence == b.LastSequence &&
		a.Sequence == b.Sequence &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		equalTimePtr(a.TurnStartedAt, b.TurnStartedAt) &&
		a.Activity == b.Activity &&
		slices.EqualFunc(a.BackgroundWork, b.BackgroundWork, equalBackgroundWorkItem) &&
		slices.EqualFunc(a.ProviderSubagents, b.ProviderSubagents, equalProviderSubagent) &&
		equalWaitingOnPtr(a.WaitingOn, b.WaitingOn) &&
		equalUsageLimitPtr(a.UsageLimit, b.UsageLimit) &&
		equalSessionGoalPtr(a.Goal, b.Goal) &&
		equalSessionLimitsPtr(a.Limits, b.Limits) &&
		a.LastUserText == b.LastUserText &&
		a.LastAssistantText == b.LastAssistantText &&
		companydata.EqualPtr(a.Recap, b.Recap) &&
		a.SideChatOf == b.SideChatOf &&
		equalMoveProposalPtr(a.MoveProposal, b.MoveProposal) &&
		slices.Equal(a.RuleProposals, b.RuleProposals) &&
		companydata.EqualPtr(a.AutoCompact, b.AutoCompact) &&
		slices.Equal(a.PermissionRules, b.PermissionRules) &&
		a.CompactionCount == b.CompactionCount &&
		a.Muted == b.Muted &&
		equalTimePtr(a.MutedUntil, b.MutedUntil) &&
		a.ProfileID == b.ProfileID &&
		a.ProfileName == b.ProfileName &&
		slices.Equal(a.Rules, b.Rules)
}

func equalSlotCard(a, b state.SlotCard) bool {
	return a.Origin == b.Origin &&
		a.HostID == b.HostID &&
		a.ServerID == b.ServerID &&
		a.Key == b.Key &&
		a.Kind == b.Kind &&
		EqualSessionSnapshot(a.Session, b.Session) &&
		equalPermissionRequest(a.Permission, b.Permission) &&
		equalQuestionRequest(a.Question, b.Question) &&
		companydata.EqualTime(a.Since, b.Since)
}

func equalHomeRow(a, b state.HomeRow) bool {
	return a.Key == b.Key &&
		a.Section == b.Section &&
		a.HostID == b.HostID &&
		a.Offline == b.Offline &&
		EqualWorkspace(a.Workspace, b.Workspace) &&
		a.Kind == b.Kind &&
		EqualSessionSnapshot(a.Session, b.Session) &&
		equalSlotCard(a.Card, b.Card) &&
		a.HasCard == b.HasCard &&
		slices.EqualFunc(a.Subs, b.Subs, equalSlotCard) &&
		a.Sub == b.Sub &&
		companydata.EqualTime(a.Since, b.Since)
}

func equalHomeSectionView(a, b state.HomeSectionView) bool {
	return a.Key == b.Key &&
		a.Count == b.Count &&
		a.More == b.More &&
		a.Collapsed == b.Collapsed &&
		equalTimePtr(a.NextWake, b.NextWake) &&
		slices.EqualFunc(a.Rows, b.Rows, equalHomeRow)
}

func EqualBot(a, b protocol.Bot) bool {
	return a.ID == b.ID &&
		a.Handle == b.Handle &&
		a.Name == b.Name &&
		a.Purpose == b.Purpose &&
		a.Mascot == b.Mascot &&
		a.AvatarColor == b.AvatarColor &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.PermissionMode == b.PermissionMode &&
		a.Paused == b.Paused &&
		a.IsPrimary == b.IsPrimary &&
		a.TemplateID == b.TemplateID &&
		a.Dir == b.Dir &&
		a.HomeSessionID == b.HomeSessionID &&
		a.LookAroundEnabled == b.LookAroundEnabled &&
		a.LookAroundHours == b.LookAroundHours &&
		a.MemoryUpkeep == b.MemoryUpkeep &&
		equalTimePtr(a.LastLookAroundAt, b.LastLookAroundAt) &&
		equalTimePtr(a.LastMemoryUpkeepAt, b.LastMemoryUpkeepAt) &&
		a.NeedsYouCount == b.NeedsYouCount &&
		a.OpenItemsCount == b.OpenItemsCount &&
		a.OpenSuggestions == b.OpenSuggestions &&
		a.ActiveWorkers == b.ActiveWorkers &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualBotGroup(a, b protocol.BotGroup) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Description == b.Description &&
		slices.Equal(a.MemberBotIDs, b.MemberBotIDs) &&
		a.RoutingMode == b.RoutingMode &&
		a.LeadBotID == b.LeadBotID &&
		a.MaxAutoHops == b.MaxAutoHops &&
		a.DisableAutoHandoff == b.DisableAutoHandoff &&
		a.ReadOnly == b.ReadOnly &&
		a.Dir == b.Dir &&
		maps.Equal(a.MemberSessions, b.MemberSessions) &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualBotItemComment(a, b protocol.BotItemComment) bool {
	return a.ID == b.ID &&
		a.AuthorType == b.AuthorType &&
		a.AuthorName == b.AuthorName &&
		a.Body == b.Body &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt)
}

func EqualBotItem(a, b protocol.BotItem) bool {
	if a.ID != b.ID ||
		a.Number != b.Number ||
		a.BotID != b.BotID ||
		a.GroupID != b.GroupID ||
		a.Title != b.Title ||
		a.Summary != b.Summary ||
		a.Status != b.Status ||
		a.WaitReason != b.WaitReason ||
		a.AssigneeType != b.AssigneeType ||
		a.AssigneeID != b.AssigneeID ||
		a.SessionID != b.SessionID ||
		a.WorkspaceID != b.WorkspaceID ||
		!slices.Equal(a.SuggestedReplies, b.SuggestedReplies) ||
		!slices.Equal(a.Links, b.Links) ||
		!slices.EqualFunc(a.Comments, b.Comments, EqualBotItemComment) ||
		a.Source != b.Source ||
		a.AskedBy != b.AskedBy ||
		!companydata.EqualTime(a.CreatedAt, b.CreatedAt) ||
		!companydata.EqualTime(a.UpdatedAt, b.UpdatedAt) {
		return false
	}
	if a.Studio == b.Studio {
		return true
	}
	if a.Studio == nil || b.Studio == nil {
		return false
	}
	return reflect.DeepEqual(a.Studio, b.Studio)
}

func EqualBotGroupMessage(a, b protocol.BotGroupMessage) bool {
	return a.ID == b.ID &&
		a.GroupID == b.GroupID &&
		a.SenderType == b.SenderType &&
		a.SenderID == b.SenderID &&
		a.SenderHandle == b.SenderHandle &&
		a.SenderName == b.SenderName &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.Content == b.Content &&
		slices.Equal(a.Mentions, b.Mentions) &&
		a.SessionID == b.SessionID &&
		a.ItemID == b.ItemID &&
		a.ReplyToID == b.ReplyToID &&
		a.ReplyToSender == b.ReplyToSender &&
		a.ReplyToSnippet == b.ReplyToSnippet &&
		a.Hop == b.Hop &&
		a.IsError == b.IsError &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt)
}

func EqualBotSuggestion(a, b protocol.BotSuggestion) bool {
	return a.ID == b.ID &&
		a.BotID == b.BotID &&
		a.Title == b.Title &&
		a.Reason == b.Reason &&
		a.ActionPrompt == b.ActionPrompt &&
		a.Status == b.Status &&
		a.ItemID == b.ItemID &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualBotConnector(a, b protocol.BotConnector) bool {
	return a.ID == b.ID &&
		a.BotID == b.BotID &&
		a.Kind == b.Kind &&
		a.Enabled == b.Enabled &&
		a.AccountLabel == b.AccountLabel &&
		a.ChannelOrRepo == b.ChannelOrRepo &&
		a.HowToAsk == b.HowToAsk &&
		a.WebhookURL == b.WebhookURL &&
		a.WebhookKeyHint == b.WebhookKeyHint &&
		a.SigningEnabled == b.SigningEnabled &&
		a.SigningSecret == b.SigningSecret &&
		maps.Equal(a.Config, b.Config) &&
		a.Problem == b.Problem &&
		slices.Equal(a.Refused, b.Refused) &&
		a.OpenURL == b.OpenURL &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualBotAccessRule(a, b protocol.BotAccessRule) bool {
	return a.ID == b.ID &&
		a.BotID == b.BotID &&
		a.Source == b.Source &&
		a.Principal == b.Principal &&
		a.DisplayName == b.DisplayName &&
		companydata.EqualTime(a.AddedAt, b.AddedAt)
}

func equalStudioEmployee(a, b protocol.StudioEmployee) bool {
	return a.Level == b.Level &&
		a.Upper == b.Upper &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.ID == b.ID &&
		a.Name == b.Name &&
		a.Room == b.Room &&
		a.Skill == b.Skill &&
		a.Seat == b.Seat &&
		a.Look == b.Look &&
		a.OffDuty == b.OffDuty &&
		companydata.EqualTime(a.HiredAt, b.HiredAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualControlRequest(a, b state.ControlRequest) bool {
	return a.Key == b.Key &&
		a.Row == b.Row &&
		a.Kind == b.Kind &&
		equalSlotCard(a.Card, b.Card) &&
		EqualBotItem(a.Mission, b.Mission) &&
		companydata.EqualTime(a.Since, b.Since)
}

func EqualControlRow(a, b state.ControlRow) bool {
	return a.Key == b.Key &&
		a.Owner == b.Owner &&
		a.HostID == b.HostID &&
		a.Offline == b.Offline &&
		EqualWorkspace(a.Workspace, b.Workspace) &&
		EqualSessionSnapshot(a.Session, b.Session) &&
		EqualBotItem(a.Mission, b.Mission) &&
		EqualBot(a.Bot, b.Bot) &&
		equalStudioEmployee(a.Staff, b.Staff) &&
		a.Kind == b.Kind &&
		slices.EqualFunc(a.Requests, b.Requests, EqualControlRequest) &&
		companydata.EqualTime(a.At, b.At) &&
		a.Queued == b.Queued
}

func equalToolCallDetailPtr(a, b *protocol.ToolCallDetail) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Type == b.Type &&
		a.Command == b.Command &&
		a.Cwd == b.Cwd &&
		companydata.EqualPtr(a.ExitCode, b.ExitCode) &&
		a.Output == b.Output &&
		a.FilePath == b.FilePath &&
		a.OldString == b.OldString &&
		a.NewString == b.NewString &&
		a.Content == b.Content &&
		a.Query == b.Query &&
		a.URL == b.URL &&
		a.SubAgentID == b.SubAgentID &&
		a.Description == b.Description &&
		equalAnyMap(a.RawInput, b.RawInput)
}

func equalTurnStallPtr(a, b *protocol.TurnStall) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Minutes == b.Minutes && slices.Equal(a.InFlightTools, b.InFlightTools)
}

func equalRestackPtr(a, b *protocol.Restack) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.ID == b.ID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.SessionID == b.SessionID &&
		a.MessageID == b.MessageID &&
		a.Cwd == b.Cwd &&
		a.Branch == b.Branch &&
		a.Base == b.Base &&
		a.MergeBase == b.MergeBase &&
		a.OldHead == b.OldHead &&
		a.OldTree == b.OldTree &&
		a.BackupRef == b.BackupRef &&
		a.OldCommits == b.OldCommits &&
		a.NewCommits == b.NewCommits &&
		a.NewHead == b.NewHead &&
		a.Pushed == b.Pushed &&
		a.Status == b.Status &&
		slices.Equal(a.Files, b.Files) &&
		a.TurnID == b.TurnID &&
		a.RowSequence == b.RowSequence &&
		companydata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func equalTimelineItem(a, b protocol.TimelineItem) bool {
	return a.Type == b.Type &&
		a.ID == b.ID &&
		a.TurnID == b.TurnID &&
		a.ProviderMessageID == b.ProviderMessageID &&
		a.Text == b.Text &&
		slices.Equal(a.Attachments, b.Attachments) &&
		a.CallID == b.CallID &&
		a.ToolName == b.ToolName &&
		a.ToolStatus == b.ToolStatus &&
		equalToolCallDetailPtr(a.Detail, b.Detail) &&
		slices.Equal(a.Todos, b.Todos) &&
		a.ErrorCode == b.ErrorCode &&
		equalTurnStallPtr(a.Stall, b.Stall) &&
		companydata.EqualPtr(a.Repeat, b.Repeat) &&
		companydata.EqualPtr(a.Limit, b.Limit) &&
		companydata.EqualPtr(a.Retry, b.Retry) &&
		a.Severity == b.Severity &&
		a.FromProvider == b.FromProvider &&
		a.ToProvider == b.ToProvider &&
		a.CheckpointRef == b.CheckpointRef &&
		a.EndCheckpointRef == b.EndCheckpointRef &&
		companydata.EqualPtr(a.TurnDiff, b.TurnDiff) &&
		a.TurnDurationMs == b.TurnDurationMs &&
		a.TurnModel == b.TurnModel &&
		companydata.EqualPtr(a.TurnUsage, b.TurnUsage) &&
		a.Streaming == b.Streaming &&
		a.PluginID == b.PluginID &&
		a.Title == b.Title &&
		equalAnyMap(a.PluginData, b.PluginData) &&
		a.VisualID == b.VisualID &&
		a.VisualHeight == b.VisualHeight &&
		companydata.EqualPtr(a.Goal, b.Goal) &&
		companydata.EqualPtr(a.AutoReview, b.AutoReview) &&
		companydata.EqualPtr(a.Compaction, b.Compaction) &&
		companydata.EqualPtr(a.Cancel, b.Cancel) &&
		equalRestackPtr(a.Restack, b.Restack)
}

func EqualTimelineRow(a, b protocol.TimelineRow) bool {
	return a.SessionID == b.SessionID &&
		a.Epoch == b.Epoch &&
		a.Sequence == b.Sequence &&
		a.Retired == b.Retired &&
		companydata.EqualTime(a.Timestamp, b.Timestamp) &&
		equalTimelineItem(a.Item, b.Item)
}
