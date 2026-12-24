package state

import (
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RepositoryPaneAvailable reports whether the open workspace has a repository view (tracked): a desktop window on a Git checkout, whose daemon runs git for its clients and lets this one open terminals.
func (s *AppState) RepositoryPaneAvailable() bool {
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

// AgentsWorkingIn names the agents at work in the checkout at dir, which belongs to workspace wsID unless wsID is empty.
func (s *AppState) AgentsWorkingIn(wsID, dir string) []string {
	cwds := map[string]bool{checkoutPath(dir): true}
	for _, w := range s.Workspaces.GetUntracked() {
		if wsID != "" && w.ID == wsID {
			cwds[checkoutPath(w.Cwd)] = true
		}
	}
	delete(cwds, "")
	var names []string
	for _, a := range s.Agents.GetUntracked() {
		if a.Archived || a.Status != protocol.AgentStatusRunning && a.Status != protocol.AgentStatusInitializing {
			continue
		}
		if wsID != "" && a.WorkspaceID == wsID || cwds[checkoutPath(a.Cwd)] {
			names = append(names, a.Title)
		}
	}
	return names
}

// checkoutPath is a daemon path in one spelling, as git prints Windows paths with forward slashes.
func checkoutPath(path string) string {
	return strings.TrimRight(strings.ReplaceAll(path, `\`, "/"), "/")
}
