package company

import (
	"reflect"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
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
		EqualPtr(a.Mergeable, b.Mergeable) &&
		a.MergeStateStatus == b.MergeStateStatus &&
		a.AutoMerge == b.AutoMerge &&
		slices.EqualFunc(a.Checks, b.Checks, equalCICheck) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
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
		EqualPtr(a.SignedIn, b.SignedIn)
}

func EqualCheckoutStatusPtr(a, b *protocol.CheckoutStatus) bool {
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
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		a.HeadSHA == b.HeadSHA &&
		a.HasOrigin == b.HasOrigin &&
		a.Unmerged == b.Unmerged &&
		equalForgeInfoPtr(a.Forge, b.Forge) &&
		slices.Equal(a.ConflictFiles, b.ConflictFiles) &&
		a.Operation == b.Operation
}

func EqualHomeDispatch(a, b state.HomeDispatch) bool {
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

func EqualProject(a, b protocol.Project) bool {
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
		!EqualTime(a.CreatedAt, b.CreatedAt) ||
		!EqualTime(a.UpdatedAt, b.UpdatedAt) ||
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

func EqualHomeProject(a, b state.HomeProject) bool {
	return EqualProject(a.Project, b.Project) &&
		a.Pinned == b.Pinned &&
		a.Draft == b.Draft &&
		a.Branch == b.Branch &&
		a.Owner == b.Owner &&
		EqualTime(a.Latest, b.Latest) &&
		EqualCheckoutStatusPtr(a.Checkout, b.Checkout)
}

func EqualHomeProjectGroup(a, b state.HomeProjectGroup) bool {
	return a.Key == b.Key &&
		a.Owner == b.Owner &&
		slices.EqualFunc(a.Items, b.Items, EqualHomeProject)
}
