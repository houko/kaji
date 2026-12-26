package state

import (
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RepositoryPaneAvailable reports whether the open workspace has a repository view (tracked): a desktop window on a Git checkout, whose daemon runs git for its clients and lets this one open terminals.
func (s *AppState) RepositoryPaneAvailable() bool {
	if s.ActiveRepository() != "" {
		return false
	}
	if !repositoryPaneBuilt || s.CompactLayout.Get() || s.SelectedWorkspaceID.Get() == "" {
		return false
	}
	info := s.ServerInfo.Get()
	if !info.Features.GitHost || !info.Access.Allows(protocol.PermWorkspaceWrite) {
		return false
	}
	checkout := s.CheckoutStatus.Get()
	return checkout != nil && checkout.IsGitRepo
}

// repositoryPaneOpen reports whether the repository view has a tab in the workspace or shows (tracked).
func (s *AppState) repositoryPaneOpen() bool {
	if s.ActivePane.Get() == PaneRepository || s.SplitPane.Get() == PaneRepository {
		return true
	}
	for _, k := range s.OpenToolPanes.Get() {
		if k == PaneRepository {
			return true
		}
	}
	return false
}

// RepositoryPaneWorkspace is the workspace whose repository view is kept, also while another tab shows over it, or "" once its tab closes (tracked).
func (s *AppState) RepositoryPaneWorkspace() string {
	if !s.repositoryPaneOpen() || !s.RepositoryPaneAvailable() {
		return ""
	}
	return s.SelectedWorkspaceID.Get()
}

// RepositoryPaneShown reports whether the repository view is on screen (tracked), not only kept behind another tab.
func (s *AppState) RepositoryPaneShown() bool {
	return s.ActivePane.Get() == PaneRepository || s.SplitPane.Get() == PaneRepository
}

// SessionsWorkingIn names the sessions at work in the checkout whose top directory is tops, in every spelling known, and in workspace wsID unless it is empty. A session in a folder of the checkout counts, one in another of the repository's worktrees that lies inside it does not.
func (s *AppState) SessionsWorkingIn(wsID string, tops, worktrees []string) []string {
	normTops := make([]string, 0, len(tops))
	for _, top := range tops {
		if top = checkoutPath(top); top != "" {
			normTops = append(normTops, top)
		}
	}
	normTrees := make([]string, 0, len(worktrees))
	for _, tree := range worktrees {
		if tree = checkoutPath(tree); tree != "" {
			normTrees = append(normTrees, tree)
		}
	}
	inside := func(cwd string) bool {
		for _, top := range normTops {
			if !pathWithin(cwd, top) {
				continue
			}
			if !slices.ContainsFunc(normTrees, func(tree string) bool {
				return tree != top && pathWithin(tree, top) && pathWithin(cwd, tree)
			}) {
				return true
			}
		}
		return false
	}
	var names []string
	for _, a := range s.Sessions.GetUntracked() {
		if a.Archived || !protocol.SessionWorking(a) {
			continue
		}
		if wsID != "" && a.WorkspaceID == wsID || inside(checkoutPath(a.Cwd)) {
			names = append(names, a.Title)
		}
	}
	return names
}

// pathWithin reports whether path is dir or below it, both as checkoutPath spells them.
func pathWithin(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+"/")
}

// checkoutPath is a daemon path in one spelling, as git prints Windows paths with forward slashes.
func checkoutPath(path string) string {
	return strings.TrimRight(strings.ReplaceAll(path, `\`, "/"), "/")
}
