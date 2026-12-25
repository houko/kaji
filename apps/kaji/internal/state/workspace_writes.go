package state

import (
	"sync/atomic"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// writeLog numbers the local writes of one kind of entity (upsertWorkspace, upsertAgent), so a list read from the daemon can tell which entries changed after it was read. count is read from any goroutine; last is used on the scope's goroutine only.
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

// mergeWorkspaceSnapshot returns fetched, a workspace list read after write number since, with the workspaces written locally since then kept as they are now. The list read can predate them: RefreshAll's snapshot taken at connect lands after the demo or a new workspace was created and selected, and replacing the list with it would drop the selected workspace and unmount the open workspace, with its panes' state, until the next refresh. A checkout status pushed since the list was read is no such write. Of either record the status read last is kept.
func (s *AppState) mergeWorkspaceSnapshot(fetched []protocol.Workspace, since uint64) []protocol.Workspace {
	current := s.Workspaces.GetUntracked()
	known := make(map[string]protocol.Workspace, len(current))
	newer := map[string]protocol.Workspace{}
	for _, w := range current {
		known[w.ID] = w
		if s.workspaceWrites.last[w.ID] > since {
			newer[w.ID] = w
		}
	}
	out := make([]protocol.Workspace, 0, len(fetched)+len(newer))
	for _, w := range fetched {
		if cur, ok := newer[w.ID]; ok {
			delete(newer, w.ID)
			w = withNewestStatus(cur, w)
		} else {
			w = withNewestStatus(w, known[w.ID])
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

// withNewestStatus returns w with the checkout status of other, another record of the same workspace, when that was read later. The daemon stores a status only now and then, so the record it sends after a rename or a label can carry one from the creation of the workspace.
func withNewestStatus(w, other protocol.Workspace) protocol.Workspace {
	if other.CheckoutStatus == nil || other.Cwd != w.Cwd || w.CheckoutStatus != nil && !other.CheckoutStatus.UpdatedAt.After(w.CheckoutStatus.UpdatedAt) {
		return w
	}
	st := *other.CheckoutStatus
	if w.BaseBranch != "" {
		st.BaseBranch = w.BaseBranch
	}
	w.CheckoutStatus = &st
	return w
}

// mergeAgentSnapshot returns fetched, an agent list read after agent write number since and already merged entry by entry, with the agents written locally since then and missing from it put first, where upsertAgent puts a new one. RefreshAll reads the agents before its other requests, so an agent created or pushed while those run is not in the list it applies, and replacing the list would drop it until the next refresh.
func (s *AppState) mergeAgentSnapshot(fetched []protocol.AgentSnapshot, since uint64) []protocol.AgentSnapshot {
	listed := make(map[string]bool, len(fetched))
	for _, a := range fetched {
		listed[a.ID] = true
	}
	var created []protocol.AgentSnapshot
	for _, a := range s.Agents.GetUntracked() {
		if !listed[a.ID] && s.agentWrites.last[a.ID] > since {
			created = append(created, a)
		}
	}
	if len(created) == 0 {
		return fetched
	}
	return append(created, fetched...)
}
