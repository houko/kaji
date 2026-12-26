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
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func equalTimePtr(a, b *time.Time) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return reviewdata.EqualTime(*a, *b)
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
		!reviewdata.EqualTimelineRow(a.Row, b.Row) {
		return false
	}
	if len(a.Calls) != len(b.Calls) {
		return false
	}
	if len(a.Calls) == 0 || unsafe.SliceData(a.Calls) == unsafe.SliceData(b.Calls) {
		return true
	}
	return slices.EqualFunc(a.Calls, b.Calls, reviewdata.EqualTimelineRow)
}

func EqualQueuedMessage(a, b protocol.QueuedMessage) bool {
	return a.ID == b.ID &&
		a.Text == b.Text &&
		slices.Equal(a.Attachments, b.Attachments) &&
		reviewdata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.ClientMessageID == b.ClientMessageID &&
		reviewdata.EqualPtr(a.Source, b.Source) &&
		reviewdata.EqualPtr(a.TurnStallMinutes, b.TurnStallMinutes)
}

func equalLaterMessage(a, b protocol.LaterMessage) bool {
	return a.ID == b.ID && a.Text == b.Text && slices.Equal(a.Attachments, b.Attachments) && a.SendAt.Equal(b.SendAt) && a.CreatedAt.Equal(b.CreatedAt) && a.Error == b.Error
}

func EqualPermissionRequest(a, b protocol.SessionPermissionRequest) bool {
	return a.ID == b.ID &&
		a.SessionID == b.SessionID &&
		a.ToolName == b.ToolName &&
		a.Title == b.Title &&
		a.Description == b.Description &&
		a.Command == b.Command &&
		a.FilePath == b.FilePath &&
		reviewdata.EqualAnyMap(a.Input, b.Input) &&
		reviewdata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.Resolved == b.Resolved &&
		a.Decision == b.Decision &&
		slices.Equal(a.AlwaysRules, b.AlwaysRules) &&
		reviewdata.EqualPtr(a.AutoReview, b.AutoReview)
}

func equalQuestionItem(a, b protocol.SessionQuestionItem) bool {
	return a.Header == b.Header &&
		a.Question == b.Question &&
		a.MultiSelect == b.MultiSelect &&
		a.OptionsOnly == b.OptionsOnly &&
		slices.Equal(a.Options, b.Options)
}

func EqualQuestionRequest(a, b protocol.SessionQuestionRequest) bool {
	return a.ID == b.ID &&
		a.SessionID == b.SessionID &&
		a.Kind == b.Kind &&
		a.Title == b.Title &&
		a.PlanText == b.PlanText &&
		slices.EqualFunc(a.Questions, b.Questions, equalQuestionItem) &&
		reviewdata.EqualTime(a.CreatedAt, b.CreatedAt) &&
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
		reviewdata.EqualAnyMap(a.Metadata, b.Metadata)
}

func EqualBackgroundWorkItem(a, b protocol.BackgroundWorkItem) bool {
	return a.ID == b.ID &&
		a.Kind == b.Kind &&
		a.Description == b.Description &&
		a.Command == b.Command &&
		reviewdata.EqualTime(a.StartedAt, b.StartedAt) &&
		a.CanStop == b.CanStop &&
		a.StopToken == b.StopToken &&
		a.Idle == b.Idle
}

func EqualProviderSubagent(a, b protocol.ProviderSubagent) bool {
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
		reviewdata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		reviewdata.EqualTime(a.UpdatedAt, b.UpdatedAt)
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
		reviewdata.EqualTime(a.StartedAt, b.StartedAt) &&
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
	return reviewdata.EqualPtr(a.TurnMaxMinutes, b.TurnMaxMinutes) &&
		reviewdata.EqualPtr(a.TurnMaxCostUSD, b.TurnMaxCostUSD) &&
		reviewdata.EqualPtr(a.MaxCostUSD, b.MaxCostUSD) &&
		reviewdata.EqualPtr(a.Budget, b.Budget) &&
		a.CostUsedUSD == b.CostUsedUSD &&
		reviewdata.EqualPtr(a.Stop, b.Stop)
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
		reviewdata.EqualTime(a.RequestedAt, b.RequestedAt)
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
		reviewdata.EqualPtr(a.Usage, b.Usage) &&
		slices.Equal(a.Metrics, b.Metrics) &&
		slices.EqualFunc(a.PendingPermissions, b.PendingPermissions, EqualPermissionRequest) &&
		slices.EqualFunc(a.PendingQuestions, b.PendingQuestions, EqualQuestionRequest) &&
		slices.EqualFunc(a.QueuedMessages, b.QueuedMessages, EqualQueuedMessage) &&
		slices.EqualFunc(a.LaterMessages, b.LaterMessages, equalLaterMessage) &&
		maps.Equal(a.Labels, b.Labels) &&
		reviewdata.EqualAnyMap(a.ProviderOptions, b.ProviderOptions) &&
		a.Epoch == b.Epoch &&
		a.LastSequence == b.LastSequence &&
		a.Sequence == b.Sequence &&
		reviewdata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		reviewdata.EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		equalTimePtr(a.TurnStartedAt, b.TurnStartedAt) &&
		a.Activity == b.Activity &&
		slices.EqualFunc(a.BackgroundWork, b.BackgroundWork, EqualBackgroundWorkItem) &&
		slices.EqualFunc(a.ProviderSubagents, b.ProviderSubagents, EqualProviderSubagent) &&
		equalWaitingOnPtr(a.WaitingOn, b.WaitingOn) &&
		equalUsageLimitPtr(a.UsageLimit, b.UsageLimit) &&
		equalSessionGoalPtr(a.Goal, b.Goal) &&
		equalSessionLimitsPtr(a.Limits, b.Limits) &&
		a.LastUserText == b.LastUserText &&
		a.LastAssistantText == b.LastAssistantText &&
		reviewdata.EqualPtr(a.Recap, b.Recap) &&
		a.SideChatOf == b.SideChatOf &&
		equalMoveProposalPtr(a.MoveProposal, b.MoveProposal) &&
		slices.Equal(a.RuleProposals, b.RuleProposals) &&
		reviewdata.EqualPtr(a.AutoCompact, b.AutoCompact) &&
		slices.Equal(a.PermissionRules, b.PermissionRules) &&
		a.CompactionCount == b.CompactionCount &&
		a.Muted == b.Muted &&
		equalTimePtr(a.MutedUntil, b.MutedUntil) &&
		a.ProfileID == b.ProfileID &&
		a.ProfileName == b.ProfileName &&
		slices.Equal(a.Rules, b.Rules)
}

func EqualOpenFileTab(a, b state.OpenFileTab) bool {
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
		reviewdata.EqualTime(a.OfflineAt, b.OfflineAt)
}

func EqualTerminalInfo(a, b protocol.TerminalInfo) bool {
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
		reviewdata.EqualPtr(a.ExitCode, b.ExitCode) &&
		reviewdata.EqualTime(a.CreatedAt, b.CreatedAt) &&
		reviewdata.EqualPtr(a.Activity, b.Activity) &&
		a.CommandRunning == b.CommandRunning &&
		a.ProfileID == b.ProfileID &&
		a.Named == b.Named
}

func equalTerminalTab(a, b state.TerminalTab) bool {
	return a.ID == b.ID &&
		a.Active == b.Active &&
		a.Title == b.Title &&
		slices.EqualFunc(a.Terminals, b.Terminals, EqualTerminalInfo)
}

func EqualOutboxEntry(a, b state.OutboxEntry) bool {
	if a.ID != b.ID ||
		a.SessionID != b.SessionID ||
		a.WorkspaceID != b.WorkspaceID ||
		a.Text != b.Text ||
		!slices.Equal(a.Attachments, b.Attachments) ||
		!slices.Equal(a.Files, b.Files) ||
		!reviewdata.EqualTime(a.CreatedAt, b.CreatedAt) {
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

func EqualScriptStatus(a, b protocol.ScriptStatus) bool {
	return a.ScriptID == b.ScriptID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.Cwd == b.Cwd &&
		a.Name == b.Name &&
		a.Command == b.Command &&
		a.Running == b.Running &&
		a.Healthy == b.Healthy &&
		a.PID == b.PID &&
		a.Port == b.Port &&
		reviewdata.EqualPtr(a.ExitCode, b.ExitCode) &&
		a.OutputTail == b.OutputTail &&
		equalTimePtr(a.StartedAt, b.StartedAt) &&
		a.Health == b.Health &&
		a.Service == b.Service
}

func EqualFileEntry(a, b protocol.FileEntry) bool {
	return a.Name == b.Name &&
		a.Path == b.Path &&
		a.IsDir == b.IsDir &&
		a.Size == b.Size &&
		a.GitState == b.GitState &&
		reviewdata.EqualTime(a.ModTime, b.ModTime)
}

func EqualTurnDiff(a, b state.TurnDiff) bool {
	return a.TurnID == b.TurnID &&
		a.Number == b.Number &&
		a.PromptSeq == b.PromptSeq &&
		a.Prompt == b.Prompt &&
		a.FromRef == b.FromRef &&
		a.ToRef == b.ToRef &&
		reviewdata.EqualPtr(a.Stat, b.Stat)
}

func EqualReviewComment(a, b state.ReviewComment) bool {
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
		reviewdata.EqualTime(a.CreatedAt, b.CreatedAt)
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
		!slices.EqualFunc(a.Comments, b.Comments, equalBotItemComment) ||
		a.Source != b.Source ||
		a.AskedBy != b.AskedBy ||
		!reviewdata.EqualTime(a.CreatedAt, b.CreatedAt) ||
		!reviewdata.EqualTime(a.UpdatedAt, b.UpdatedAt) {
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
