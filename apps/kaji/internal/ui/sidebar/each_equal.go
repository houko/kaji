package sidebar

import (
	"maps"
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

func equalSidebarSection(a, b state.SidebarSection) bool {
	return a.Kind == b.Kind &&
		a.Key == b.Key &&
		a.Name == b.Name &&
		a.ProjectID == b.ProjectID &&
		(a.Depth == nil) == (b.Depth == nil) &&
		(a.Children == nil) == (b.Children == nil) &&
		maps.Equal(a.Depth, b.Depth) &&
		maps.Equal(a.Children, b.Children) &&
		slices.EqualFunc(a.Workspaces, b.Workspaces, equalWorkspace)
}

func equalHostWorkspace(a, b state.HostWorkspace) bool {
	return a.HostID == b.HostID &&
		a.HostName == b.HostName &&
		a.HostColor == b.HostColor &&
		a.ServerID == b.ServerID &&
		equalWorkspace(a.Workspace, b.Workspace)
}

func equalHostGroup(a, b state.HostGroup) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Color == b.Color &&
		a.Offline == b.Offline &&
		slices.EqualFunc(a.Workspaces, b.Workspaces, equalHostWorkspace)
}

func equalTaskEntry(a, b state.TaskEntry) bool {
	return a.SessionID == b.SessionID &&
		a.TranscriptID == b.TranscriptID &&
		a.Title == b.Title &&
		a.Kind == b.Kind &&
		equalTime(a.Updated, b.Updated) &&
		a.Canceled == b.Canceled &&
		a.Waiting == b.Waiting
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
