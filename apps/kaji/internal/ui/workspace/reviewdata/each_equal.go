package reviewdata

import (
	"reflect"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func EqualTime(a, b time.Time) bool {
	return a == b || a.Equal(b)
}

func EqualPtr[T comparable](a, b *T) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func EqualAnyMap(a, b map[string]any) bool {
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
		EqualPtr(a.ExitCode, b.ExitCode) &&
		a.Output == b.Output &&
		a.FilePath == b.FilePath &&
		a.OldString == b.OldString &&
		a.NewString == b.NewString &&
		a.Content == b.Content &&
		a.Query == b.Query &&
		a.URL == b.URL &&
		a.SubAgentID == b.SubAgentID &&
		a.Description == b.Description &&
		slices.Equal(a.Pictures, b.Pictures) &&
		EqualAnyMap(a.RawInput, b.RawInput)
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
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualTimelineItem(a, b protocol.TimelineItem) bool {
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
		EqualPtr(a.Repeat, b.Repeat) &&
		EqualPtr(a.Limit, b.Limit) &&
		EqualPtr(a.Retry, b.Retry) &&
		a.Severity == b.Severity &&
		EqualPtr(a.Handover, b.Handover) &&
		a.FromProvider == b.FromProvider &&
		a.ToProvider == b.ToProvider &&
		a.CheckpointRef == b.CheckpointRef &&
		a.EndCheckpointRef == b.EndCheckpointRef &&
		EqualPtr(a.TurnDiff, b.TurnDiff) &&
		a.TurnDurationMs == b.TurnDurationMs &&
		a.TurnModel == b.TurnModel &&
		EqualPtr(a.TurnUsage, b.TurnUsage) &&
		a.Streaming == b.Streaming &&
		a.PluginID == b.PluginID &&
		a.Title == b.Title &&
		EqualAnyMap(a.PluginData, b.PluginData) &&
		a.VisualID == b.VisualID &&
		a.VisualHeight == b.VisualHeight &&
		EqualPtr(a.Goal, b.Goal) &&
		EqualPtr(a.AutoReview, b.AutoReview) &&
		EqualPtr(a.Compaction, b.Compaction) &&
		EqualPtr(a.Cancel, b.Cancel) &&
		equalRestackPtr(a.Restack, b.Restack) &&
		a.Interrupted == b.Interrupted
}

func EqualTimelineRow(a, b protocol.TimelineRow) bool {
	return a.Sequence == b.Sequence &&
		a.Epoch == b.Epoch &&
		a.Retired == b.Retired &&
		a.SessionID == b.SessionID &&
		EqualTime(a.Timestamp, b.Timestamp) &&
		EqualTimelineItem(a.Item, b.Item)
}
