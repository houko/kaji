package state

import (
	"maps"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionFolder is another worktree than its own that a session works in, and WorkspaceID the open workspace of that worktree, "" when it has none.
type SessionFolder struct {
	SessionID   string
	Dir         string
	WorkspaceID string
}

// Name is the last part of the worktree's path.
func (f SessionFolder) Name() string { return baseName(f.Dir) }

// SelectedSessionFolder is where the session on screen works when that is not its own folder, the zero value otherwise and once the user has closed the notice of it (tracked).
func (s *AppState) SelectedSessionFolder() SessionFolder {
	ag := s.SelectedSession()
	if ag == nil || ag.WorkFolder == "" || s.closedFolderNotices.Get()[ag.ID] == ag.WorkFolder {
		return SessionFolder{}
	}
	f := SessionFolder{SessionID: ag.ID, Dir: ag.WorkFolder}
	for _, w := range s.Workspaces.Get() {
		if w.Archived || !sameWorktree(f.Dir, w.Cwd) {
			continue
		}
		if w.ID == ag.WorkspaceID {
			return SessionFolder{}
		}
		f.WorkspaceID = w.ID
		break
	}
	return f
}

// sameWorktree compares the resolved path of a worktree on the host with the folder of a workspace there. Only folders of the same name are looked up on this disk, which is not the host's when it is another computer.
func sameWorktree(resolved, dir string) bool {
	slashes := func(p string) string { return strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/") }
	return slashes(resolved) == slashes(dir) || baseName(resolved) == baseName(dir) && samePath(resolved, dir)
}

// OpenSessionFolder shows the workspace of f, which it first adds when there is none. The session stays in its own.
func (s *AppState) OpenSessionFolder(f SessionFolder) {
	if f.WorkspaceID != "" {
		s.OpenWorkspacePane(f.WorkspaceID, PaneChat)
		return
	}
	project := ""
	if ag := s.Session(f.SessionID); ag != nil {
		for _, w := range s.Workspaces.GetUntracked() {
			if w.ID == ag.WorkspaceID {
				project = w.ProjectID
			}
		}
	}
	s.CreateWorkspace(protocol.CreateWorkspaceRequest{ProjectID: project, Cwd: f.Dir})
}

// CloseFolderNotice hides the notice of f until the session works somewhere else.
func (s *AppState) CloseFolderNotice(f SessionFolder) {
	s.closedFolderNotices.Update(func(closed map[string]string) map[string]string {
		next := maps.Clone(closed)
		if next == nil {
			next = map[string]string{}
		}
		next[f.SessionID] = f.Dir
		return next
	})
}
