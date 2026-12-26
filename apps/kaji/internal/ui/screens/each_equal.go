package screens

import (
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func equalTime(a, b time.Time) bool {
	return a == b || a.Equal(b)
}

func equalTimePtr(a, b *time.Time) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return equalTime(*a, *b)
}

func equalPtr[T comparable](a, b *T) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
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

func equalCICheck(a, b protocol.CICheck) bool {
	return a.Name == b.Name &&
		a.Status == b.Status &&
		a.Conclusion == b.Conclusion &&
		a.URL == b.URL &&
		slices.Equal(a.Traits, b.Traits)
}

func equalPullRequestPtr(a, b *protocol.PullRequestInfo) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Number == b.Number &&
		a.Title == b.Title &&
		a.Body == b.Body &&
		a.State == b.State &&
		a.URL == b.URL &&
		a.Author == b.Author &&
		a.HeadBranch == b.HeadBranch &&
		a.BaseBranch == b.BaseBranch &&
		a.Draft == b.Draft &&
		equalPtr(a.Mergeable, b.Mergeable) &&
		a.MergeStateStatus == b.MergeStateStatus &&
		a.AutoMerge == b.AutoMerge &&
		slices.EqualFunc(a.Checks, b.Checks, equalCICheck) &&
		equalTime(a.UpdatedAt, b.UpdatedAt) &&
		a.HeadSHA == b.HeadSHA &&
		a.Forge == b.Forge &&
		a.ProjectPath == b.ProjectPath
}

func equalForgeInfoPtr(a, b *protocol.ForgeInfo) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.ID == b.ID &&
		a.Host == b.Host &&
		a.RepoPath == b.RepoPath &&
		a.WebURL == b.WebURL &&
		a.CLIInstalled == b.CLIInstalled &&
		equalPtr(a.SignedIn, b.SignedIn)
}

func equalCheckoutStatusPtr(a, b *protocol.CheckoutStatus) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Cwd == b.Cwd &&
		a.IsGitRepo == b.IsGitRepo &&
		a.Dir == b.Dir &&
		a.Branch == b.Branch &&
		a.BaseBranch == b.BaseBranch &&
		a.Upstream == b.Upstream &&
		a.Ahead == b.Ahead &&
		a.Behind == b.Behind &&
		a.Dirty == b.Dirty &&
		a.StagedCount == b.StagedCount &&
		a.ChangedFiles == b.ChangedFiles &&
		a.ModifiedCount == b.ModifiedCount &&
		a.Untracked == b.Untracked &&
		a.Additions == b.Additions &&
		a.Deletions == b.Deletions &&
		equalPullRequestPtr(a.PullRequest, b.PullRequest) &&
		equalTime(a.UpdatedAt, b.UpdatedAt) &&
		a.HeadSHA == b.HeadSHA &&
		a.HasOrigin == b.HasOrigin &&
		equalForgeInfoPtr(a.Forge, b.Forge) &&
		slices.Equal(a.ConflictFiles, b.ConflictFiles) &&
		a.Operation == b.Operation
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
		equalTime(a.At, b.At)
}

func equalWorkspace(a, b protocol.Workspace) bool {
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
		equalCheckoutStatusPtr(a.CheckoutStatus, b.CheckoutStatus) &&
		slices.Equal(a.ActiveSessionIDs, b.ActiveSessionIDs) &&
		a.Sequence == b.Sequence &&
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt) &&
		equalTimePtr(a.ArchivedAt, b.ArchivedAt) &&
		a.OriginalWorkDir == b.OriginalWorkDir &&
		a.ArenaStart == b.ArenaStart &&
		slices.Equal(a.ArchivedSessionIDs, b.ArchivedSessionIDs) &&
		slices.Equal(a.RepositoryWorktrees, b.RepositoryWorktrees) &&
		slices.Equal(a.ExtraDirs, b.ExtraDirs) &&
		equalWorktreeRemovalErrorPtr(a.WorktreeRemovalError, b.WorktreeRemovalError) &&
		a.WorktreePort == b.WorktreePort &&
		a.SetupBlocked == b.SetupBlocked &&
		a.AutoArchivedPRURL == b.AutoArchivedPRURL &&
		equalPtr(a.UntrustedSource, b.UntrustedSource) &&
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

func equalArenaGroupView(a, b arenaGroupView) bool {
	return a.GroupID == b.GroupID &&
		a.Prompt == b.Prompt &&
		slices.EqualFunc(a.Lanes, b.Lanes, equalWorkspace)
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
		equalTime(a.FetchedAt, b.FetchedAt) &&
		slices.Equal(a.Metrics, b.Metrics)
}

func equalBoardCard(a, b protocol.BoardCard) bool {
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
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt) &&
		equalTimePtr(a.StartedAt, b.StartedAt) &&
		equalTimePtr(a.FinishedAt, b.FinishedAt) &&
		equalPtr(a.Issue, b.Issue)
}

func equalQueuedMessage(a, b protocol.QueuedMessage) bool {
	return a.ID == b.ID &&
		a.Text == b.Text &&
		slices.Equal(a.Attachments, b.Attachments) &&
		equalTime(a.CreatedAt, b.CreatedAt) &&
		a.ClientMessageID == b.ClientMessageID &&
		equalPtr(a.Source, b.Source) &&
		equalPtr(a.TurnStallMinutes, b.TurnStallMinutes)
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
		equalTime(a.CreatedAt, b.CreatedAt) &&
		a.Resolved == b.Resolved &&
		a.Decision == b.Decision &&
		slices.Equal(a.AlwaysRules, b.AlwaysRules) &&
		equalPtr(a.AutoReview, b.AutoReview)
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
		equalTime(a.CreatedAt, b.CreatedAt) &&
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
		equalTime(a.StartedAt, b.StartedAt) &&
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
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt)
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
		equalTime(a.StartedAt, b.StartedAt) &&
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
	return equalPtr(a.TurnMaxMinutes, b.TurnMaxMinutes) &&
		equalPtr(a.TurnMaxCostUSD, b.TurnMaxCostUSD) &&
		equalPtr(a.MaxCostUSD, b.MaxCostUSD) &&
		equalPtr(a.Budget, b.Budget) &&
		a.CostUsedUSD == b.CostUsedUSD &&
		equalPtr(a.Stop, b.Stop)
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
		equalTime(a.RequestedAt, b.RequestedAt)
}

func equalSessionSnapshot(a, b protocol.SessionSnapshot) bool {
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
		equalPtr(a.Usage, b.Usage) &&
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
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt) &&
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
		equalPtr(a.Recap, b.Recap) &&
		a.SideChatOf == b.SideChatOf &&
		equalMoveProposalPtr(a.MoveProposal, b.MoveProposal) &&
		slices.Equal(a.RuleProposals, b.RuleProposals) &&
		equalPtr(a.AutoCompact, b.AutoCompact) &&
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
		equalSessionSnapshot(a.Session, b.Session) &&
		equalPermissionRequest(a.Permission, b.Permission) &&
		equalQuestionRequest(a.Question, b.Question) &&
		equalTime(a.Since, b.Since)
}

func equalHomeRow(a, b state.HomeRow) bool {
	return a.Key == b.Key &&
		a.Section == b.Section &&
		a.HostID == b.HostID &&
		a.Offline == b.Offline &&
		equalWorkspace(a.Workspace, b.Workspace) &&
		a.Kind == b.Kind &&
		equalSessionSnapshot(a.Session, b.Session) &&
		equalSlotCard(a.Card, b.Card) &&
		a.HasCard == b.HasCard &&
		slices.EqualFunc(a.Subs, b.Subs, equalSlotCard) &&
		a.Sub == b.Sub &&
		equalTime(a.Since, b.Since)
}

func equalHomeSectionView(a, b state.HomeSectionView) bool {
	return a.Key == b.Key &&
		a.Count == b.Count &&
		a.More == b.More &&
		a.Collapsed == b.Collapsed &&
		equalTimePtr(a.NextWake, b.NextWake) &&
		slices.EqualFunc(a.Rows, b.Rows, equalHomeRow)
}

func equalHomeDispatch(a, b state.HomeDispatch) bool {
	return slices.Equal(a.Rules, b.Rules) &&
		slices.Equal(a.Attachments, b.Attachments) &&
		a.Key == b.Key &&
		a.HostID == b.HostID &&
		a.HostName == b.HostName &&
		a.ProjectID == b.ProjectID &&
		a.ProjectName == b.ProjectName &&
		a.Path == b.Path &&
		a.Text == b.Text &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.Mode == b.Mode &&
		a.Thinking == b.Thinking &&
		a.Worktree == b.Worktree &&
		a.Automatic == b.Automatic &&
		a.Count == b.Count &&
		a.BaseWorkspaceID == b.BaseWorkspaceID &&
		a.BaseBranch == b.BaseBranch &&
		a.BaseTitle == b.BaseTitle &&
		a.Revision == b.Revision &&
		a.Stage == b.Stage &&
		a.Error == b.Error &&
		slices.Equal(a.Failures, b.Failures)
}

func equalProject(a, b protocol.Project) bool {
	if a.ID != b.ID ||
		a.Name != b.Name ||
		a.Path != b.Path ||
		a.IsGitRepo != b.IsGitRepo ||
		a.DefaultBranch != b.DefaultBranch ||
		a.RemoteURL != b.RemoteURL ||
		a.IconColor != b.IconColor ||
		a.CustomIcon != b.CustomIcon ||
		a.WorktreeSetup != b.WorktreeSetup ||
		a.Sequence != b.Sequence ||
		!equalTime(a.CreatedAt, b.CreatedAt) ||
		!equalTime(a.UpdatedAt, b.UpdatedAt) ||
		!slices.Equal(a.AllowedSetupHashes, b.AllowedSetupHashes) ||
		!slices.Equal(a.SharedPaths, b.SharedPaths) ||
		a.ShipMode != b.ShipMode ||
		a.ShipPrompt != b.ShipPrompt {
		return false
	}
	if len(a.Scripts) != len(b.Scripts) {
		return false
	}
	if len(a.Scripts) > 0 && !reflect.DeepEqual(a.Scripts, b.Scripts) {
		return false
	}
	if a.Cleanup != b.Cleanup {
		if a.Cleanup == nil || b.Cleanup == nil || !reflect.DeepEqual(a.Cleanup, b.Cleanup) {
			return false
		}
	}
	return true
}

func equalHomeProject(a, b state.HomeProject) bool {
	return equalProject(a.Project, b.Project) &&
		a.Pinned == b.Pinned &&
		a.Draft == b.Draft &&
		a.Branch == b.Branch &&
		a.Owner == b.Owner &&
		equalTime(a.Latest, b.Latest) &&
		equalCheckoutStatusPtr(a.Checkout, b.Checkout)
}

func equalHomeProjectGroup(a, b state.HomeProjectGroup) bool {
	return a.Key == b.Key &&
		a.Owner == b.Owner &&
		slices.EqualFunc(a.Items, b.Items, equalHomeProject)
}

func equalBot(a, b protocol.Bot) bool {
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
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt)
}

func equalBotGroup(a, b protocol.BotGroup) bool {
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
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt)
}

func equalBotItemComment(a, b protocol.BotItemComment) bool {
	return a.ID == b.ID &&
		a.AuthorType == b.AuthorType &&
		a.AuthorName == b.AuthorName &&
		a.Body == b.Body &&
		equalTime(a.CreatedAt, b.CreatedAt)
}

func equalBotItem(a, b protocol.BotItem) bool {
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
		!slices.EqualFunc(a.Comments, b.Comments, equalBotItemComment) ||
		a.Source != b.Source ||
		a.AskedBy != b.AskedBy ||
		!equalTime(a.CreatedAt, b.CreatedAt) ||
		!equalTime(a.UpdatedAt, b.UpdatedAt) {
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

func equalBotGroupMessage(a, b protocol.BotGroupMessage) bool {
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
		equalTime(a.CreatedAt, b.CreatedAt)
}

func equalBotSuggestion(a, b protocol.BotSuggestion) bool {
	return a.ID == b.ID &&
		a.BotID == b.BotID &&
		a.Title == b.Title &&
		a.Reason == b.Reason &&
		a.ActionPrompt == b.ActionPrompt &&
		a.Status == b.Status &&
		a.ItemID == b.ItemID &&
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt)
}

func equalBotConnector(a, b protocol.BotConnector) bool {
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
		equalTime(a.UpdatedAt, b.UpdatedAt)
}

func equalBotAccessRule(a, b protocol.BotAccessRule) bool {
	return a.ID == b.ID &&
		a.BotID == b.BotID &&
		a.Source == b.Source &&
		a.Principal == b.Principal &&
		a.DisplayName == b.DisplayName &&
		equalTime(a.AddedAt, b.AddedAt)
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
		equalTime(a.HiredAt, b.HiredAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt)
}

func equalControlRequest(a, b state.ControlRequest) bool {
	return a.Key == b.Key &&
		a.Row == b.Row &&
		a.Kind == b.Kind &&
		equalSlotCard(a.Card, b.Card) &&
		equalBotItem(a.Mission, b.Mission) &&
		equalTime(a.Since, b.Since)
}

func equalControlRow(a, b state.ControlRow) bool {
	return a.Key == b.Key &&
		a.Owner == b.Owner &&
		a.HostID == b.HostID &&
		a.Offline == b.Offline &&
		equalWorkspace(a.Workspace, b.Workspace) &&
		equalSessionSnapshot(a.Session, b.Session) &&
		equalBotItem(a.Mission, b.Mission) &&
		equalBot(a.Bot, b.Bot) &&
		equalStudioEmployee(a.Staff, b.Staff) &&
		a.Kind == b.Kind &&
		slices.EqualFunc(a.Requests, b.Requests, equalControlRequest) &&
		equalTime(a.At, b.At) &&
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
		equalPtr(a.ExitCode, b.ExitCode) &&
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
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt)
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
		equalPtr(a.Repeat, b.Repeat) &&
		equalPtr(a.Limit, b.Limit) &&
		equalPtr(a.Retry, b.Retry) &&
		a.Severity == b.Severity &&
		a.FromProvider == b.FromProvider &&
		a.ToProvider == b.ToProvider &&
		a.CheckpointRef == b.CheckpointRef &&
		a.EndCheckpointRef == b.EndCheckpointRef &&
		equalPtr(a.TurnDiff, b.TurnDiff) &&
		a.TurnDurationMs == b.TurnDurationMs &&
		a.TurnModel == b.TurnModel &&
		equalPtr(a.TurnUsage, b.TurnUsage) &&
		a.Streaming == b.Streaming &&
		a.PluginID == b.PluginID &&
		a.Title == b.Title &&
		equalAnyMap(a.PluginData, b.PluginData) &&
		a.VisualID == b.VisualID &&
		a.VisualHeight == b.VisualHeight &&
		equalPtr(a.Goal, b.Goal) &&
		equalPtr(a.AutoReview, b.AutoReview) &&
		equalPtr(a.Compaction, b.Compaction) &&
		equalPtr(a.Cancel, b.Cancel) &&
		equalRestackPtr(a.Restack, b.Restack)
}

func equalTimelineRow(a, b protocol.TimelineRow) bool {
	return a.SessionID == b.SessionID &&
		a.Epoch == b.Epoch &&
		a.Sequence == b.Sequence &&
		a.Retired == b.Retired &&
		equalTime(a.Timestamp, b.Timestamp) &&
		equalTimelineItem(a.Item, b.Item)
}

func equalBotLine(a, b botLine) bool {
	return equalTimelineRow(a.Row, b.Row) && slices.EqualFunc(a.Work, b.Work, equalTimelineRow)
}

func equalTeamRoom(a, b teamRoom) bool {
	return a.Key == b.Key && a.Name == b.Name && slices.Equal(a.People, b.People)
}
