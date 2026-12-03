package state

import (
	"sync/atomic"

	"github.com/yldm/kaji/pkg/protocol"
)

// workspaceWriteLog numbers the local workspace writes (upsertWorkspace), so a workspace list read from the daemon can tell which workspaces changed after it was read. count is read from any goroutine; last is used on the scope's goroutine only.
type workspaceWriteLog struct {
	count atomic.Uint64
	last  map[string]uint64 // workspace ID -> count at its latest write
}

// mark records a write of the workspace id.
func (l *workspaceWriteLog) mark(id string) {
	n := l.count.Add(1)
	if l.last == nil {
		l.last = map[string]uint64{}
	}
	l.last[id] = n
}

// mergeWorkspaceSnapshot returns fetched, a workspace list read after write number since, with the workspaces written locally since then kept as they are now. The list read can predate them: RefreshAll's snapshot taken at connect lands after the demo or a new workspace was created and selected, and replacing the list with it would drop the selected workspace and unmount the open workspace, with its panes' state, until the next refresh.
func (s *AppState) mergeWorkspaceSnapshot(fetched []protocol.Workspace, since uint64) []protocol.Workspace {
	current := s.Workspaces.GetUntracked()
	newer := map[string]protocol.Workspace{}
	for _, w := range current {
		if s.workspaceWrites.last[w.ID] > since {
			newer[w.ID] = w
		}
	}
	if len(newer) == 0 {
		return fetched
	}
	out := make([]protocol.Workspace, 0, len(fetched)+len(newer))
	for _, w := range fetched {
		if cur, ok := newer[w.ID]; ok {
			delete(newer, w.ID)
			w = cur
		}
		out = append(out, w)
	}
	// Workspaces the list does not have yet go first, where upsertWorkspace puts a new one.
	var created []protocol.Workspace
	for _, w := range current {
		if _, ok := newer[w.ID]; ok {
			created = append(created, w)
		}
	}
	return append(created, out...)
}
