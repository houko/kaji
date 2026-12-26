package workspace

import (
	"bytes"
	"maps"
	"reflect"
	"slices"
	"time"
	"unsafe"

	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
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
		equalPtr(a.Handover, b.Handover) &&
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
		equalRestackPtr(a.Restack, b.Restack) &&
		a.Interrupted == b.Interrupted
}

func equalTimelineRow(a, b protocol.TimelineRow) bool {
	return a.Sequence == b.Sequence &&
		a.Epoch == b.Epoch &&
		a.Retired == b.Retired &&
		a.SessionID == b.SessionID &&
		equalTime(a.Timestamp, b.Timestamp) &&
		equalTimelineItem(a.Item, b.Item)
}

func equalChatEntry(a, b chatview.Entry) bool {
	if a.Kind != b.Kind ||
		a.Key != b.Key ||
		a.HostSeq != b.HostSeq ||
		a.Expanded != b.Expanded ||
		a.Nested != b.Nested ||
		a.Summary != b.Summary ||
		a.Live != b.Live ||
		a.FirstReply != b.FirstReply ||
		a.LastReply != b.LastReply ||
		!equalTimelineRow(a.Row, b.Row) {
		return false
	}
	if len(a.Calls) != len(b.Calls) {
		return false
	}
	if len(a.Calls) == 0 || unsafe.SliceData(a.Calls) == unsafe.SliceData(b.Calls) {
		return true
	}
	return slices.EqualFunc(a.Calls, b.Calls, equalTimelineRow)
}

func equalPhoneEntry(a, b chatview.PhoneEntry) bool {
	if a.Kind != b.Kind ||
		a.Key != b.Key ||
		a.Turn != b.Turn ||
		a.Live != b.Live ||
		a.Elapsed != b.Elapsed ||
		!equalTime(a.At, b.At) ||
		!equalTimelineRow(a.Row, b.Row) {
		return false
	}
	if len(a.Steps) != len(b.Steps) {
		return false
	}
	if len(a.Steps) == 0 || unsafe.SliceData(a.Steps) == unsafe.SliceData(b.Steps) {
		return true
	}
	return slices.EqualFunc(a.Steps, b.Steps, equalTimelineRow)
}

func equalStep(a, b chatview.Step) bool {
	if a.Key != b.Key || len(a.Rows) != len(b.Rows) {
		return false
	}
	if len(a.Rows) == 0 || unsafe.SliceData(a.Rows) == unsafe.SliceData(b.Rows) {
		return true
	}
	return slices.EqualFunc(a.Rows, b.Rows, equalTimelineRow)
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

func equalOpenFileTab(a, b state.OpenFileTab) bool {
	return a.Path == b.Path &&
		a.Size == b.Size &&
		a.Language == b.Language &&
		a.Content == b.Content &&
		a.Original == b.Original &&
		a.Revision == b.Revision &&
		a.Kind == b.Kind &&
		a.Binary == b.Binary &&
		bytes.Equal(a.Data, b.Data) &&
		a.DataError == b.DataError &&
		a.SubscriptionID == b.SubscriptionID &&
		a.DiskState == b.DiskState &&
		a.DiskRevision == b.DiskRevision &&
		equalTime(a.OfflineAt, b.OfflineAt)
}

func equalTerminalInfo(a, b protocol.TerminalInfo) bool {
	return a.ID == b.ID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.Title == b.Title &&
		a.Cwd == b.Cwd &&
		a.Shell == b.Shell &&
		a.Rows == b.Rows &&
		a.Cols == b.Cols &&
		a.Slot == b.Slot &&
		a.Active == b.Active &&
		a.Busy == b.Busy &&
		equalPtr(a.ExitCode, b.ExitCode) &&
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalPtr(a.Activity, b.Activity) &&
		a.CommandRunning == b.CommandRunning &&
		a.ProfileID == b.ProfileID &&
		a.Named == b.Named
}

func equalTerminalTab(a, b state.TerminalTab) bool {
	return a.ID == b.ID &&
		a.Active == b.Active &&
		a.Title == b.Title &&
		slices.EqualFunc(a.Terminals, b.Terminals, equalTerminalInfo)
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

func equalOutboxEntry(a, b state.OutboxEntry) bool {
	if a.ID != b.ID ||
		a.SessionID != b.SessionID ||
		a.WorkspaceID != b.WorkspaceID ||
		a.Text != b.Text ||
		!slices.Equal(a.Attachments, b.Attachments) ||
		!slices.Equal(a.Files, b.Files) ||
		!equalTime(a.CreatedAt, b.CreatedAt) {
		return false
	}
	if a.Config == b.Config {
		return true
	}
	if a.Config == nil || b.Config == nil {
		return false
	}
	return reflect.DeepEqual(a.Config, b.Config)
}

func equalScriptStatus(a, b protocol.ScriptStatus) bool {
	return a.ScriptID == b.ScriptID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.Cwd == b.Cwd &&
		a.Name == b.Name &&
		a.Command == b.Command &&
		a.Running == b.Running &&
		a.Healthy == b.Healthy &&
		a.PID == b.PID &&
		a.Port == b.Port &&
		equalPtr(a.ExitCode, b.ExitCode) &&
		a.OutputTail == b.OutputTail &&
		equalTimePtr(a.StartedAt, b.StartedAt) &&
		a.Health == b.Health &&
		a.Service == b.Service
}

func equalFileEntry(a, b protocol.FileEntry) bool {
	return a.Name == b.Name &&
		a.Path == b.Path &&
		a.IsDir == b.IsDir &&
		a.Size == b.Size &&
		a.GitState == b.GitState &&
		equalTime(a.ModTime, b.ModTime)
}

func equalTurnDiff(a, b state.TurnDiff) bool {
	return a.TurnID == b.TurnID &&
		a.Number == b.Number &&
		a.PromptSeq == b.PromptSeq &&
		a.Prompt == b.Prompt &&
		a.FromRef == b.FromRef &&
		a.ToRef == b.ToRef &&
		equalPtr(a.Stat, b.Stat)
}

func equalReviewComment(a, b state.ReviewComment) bool {
	if a.Note != b.Note {
		if a.Note == nil || b.Note == nil || !reflect.DeepEqual(a.Note, b.Note) {
			return false
		}
	}
	if a.Thread != b.Thread {
		if a.Thread == nil || b.Thread == nil || !reflect.DeepEqual(a.Thread, b.Thread) {
			return false
		}
	}
	return true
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
