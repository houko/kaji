package state

import (
	"sync/atomic"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// writeLog numbers the local writes of one kind of entity (upsertWorkspace, upsertSession), so a list read from the daemon can tell which entries changed after it was read. count is read from any goroutine; last is used on the scope's goroutine only.
type writeLog struct {
	count atomic.Uint64
	last  map[string]uint64 // entity ID -> count at its latest write
}

// mark records a write of the entity id.
func (l *writeLog) mark(id string) {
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

// mergeSessionSnapshot returns fetched, a session list read after session write number since and already merged entry by entry, with the sessions written locally since then and missing from it put first, where upsertSession puts a new one. RefreshAll reads the sessions before its other requests, so a session created or pushed while those run is not in the list it applies, and replacing the list would drop it until the next refresh.
func (s *AppState) mergeSessionSnapshot(fetched []protocol.SessionSnapshot, since uint64) []protocol.SessionSnapshot {
	listed := make(map[string]bool, len(fetched))
	for _, a := range fetched {
		listed[a.ID] = true
	}
	var created []protocol.SessionSnapshot
	for _, a := range s.Sessions.GetUntracked() {
		if !listed[a.ID] && s.sessionWrites.last[a.ID] > since {
			created = append(created, a)
		}
	}
	if len(created) == 0 {
		return fetched
	}
	return append(created, fetched...)
}
