package state

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TaskEntry points either to a chat or to a provider transcript owned by that chat.
type TaskEntry struct {
	AgentID, TranscriptID string
	Title                 string
	Kind                  AttentionKind
	Updated               time.Time
	Canceled              bool
	Waiting               bool
}

type TaskFamily struct {
	Main               TaskEntry
	Working, Completed []TaskEntry
}

func (f TaskFamily) HasSubtasks() bool { return len(f.Working)+len(f.Completed) > 0 }

func taskEntry(a *protocol.AgentSnapshot) TaskEntry {
	entry := TaskEntry{AgentID: a.ID, Title: cmp.Or(strings.TrimSpace(a.Title), a.Model, a.Provider), Updated: a.UpdatedAt, Kind: AgentAttention(*a)}
	switch {
	case entry.Kind == AttentionPermission || entry.Kind == AttentionQuestion || entry.Kind == AttentionUsageLimited:
		return entry
	case a.Status == protocol.AgentStatusError:
		entry.Kind = AttentionFailed
	case a.ActiveTurnID != "" || len(a.QueuedMessages) > 0 || slices.ContainsFunc(a.BackgroundWork, func(w protocol.BackgroundWorkItem) bool { return !w.Idle }):
		entry.Kind = AttentionWorking
	case entry.Kind == AttentionIdle && a.Status == protocol.AgentStatusIdle && a.LastSequence == 0 && a.LastUserText == "" && a.LastAssistantText == "":
		entry.Waiting = true
	}
	return entry
}

// BuildTaskFamily follows the selection back to its main task, then includes
// all reachable descendants, even when a child has a separate worktree.
func BuildTaskFamily(agents []protocol.AgentSnapshot, selected string) TaskFamily {
	if selected == "" || len(agents) == 0 {
		return TaskFamily{}
	}
	// Fast path: locate selected agent and check if any agent participates in a parent/child relationship.
	var sel *protocol.AgentSnapshot
	hasChildOfSel := false
	hasAnyParent := false
	for i := range agents {
		a := &agents[i]
		if a.Archived || a.SideChatOf != "" || a.ID == "" {
			continue
		}
		if a.ID == selected {
			sel = a
		}
		if a.ParentAgentID != "" {
			hasAnyParent = true
			if a.ParentAgentID == selected {
				hasChildOfSel = true
			}
		}
	}
	if sel == nil {
		return TaskFamily{}
	}
	// Standalone root agent with no children: zero map allocations.
	if sel.ParentAgentID == "" && !hasChildOfSel {
		family := TaskFamily{Main: taskEntry(sel)}
		if len(sel.ProviderSubagents) == 0 {
			return family
		}
		for _, sub := range sel.ProviderSubagents {
			if sub.Dismissed || sub.ID == "" {
				continue
			}
			e := TaskEntry{AgentID: sel.ID, TranscriptID: sub.ID, Updated: sub.UpdatedAt,
				Title: cmp.Or(strings.TrimSpace(sub.Description), strings.TrimSpace(sub.Title), sub.Provider), Kind: AttentionWorking}
			switch sub.Status {
			case protocol.ProviderSubagentFailed:
				e.Kind = AttentionFailed
			case protocol.ProviderSubagentCompleted, protocol.ProviderSubagentCanceled:
				e.Kind = AttentionIdle
				e.Canceled = sub.Status == protocol.ProviderSubagentCanceled
			}
			if !e.Waiting && (e.Kind == AttentionIdle || e.Kind == AttentionReady) {
				family.Completed = append(family.Completed, e)
			} else {
				family.Working = append(family.Working, e)
			}
		}
		recent := func(a, b TaskEntry) int {
			return cmp.Or(b.Updated.Compare(a.Updated), cmp.Compare(a.AgentID, b.AgentID), cmp.Compare(a.TranscriptID, b.TranscriptID))
		}
		slices.SortFunc(family.Working, recent)
		slices.SortFunc(family.Completed, recent)
		return family
	}
	if !hasAnyParent {
		return TaskFamily{Main: taskEntry(sel)}
	}
	live := make(map[string]*protocol.AgentSnapshot, len(agents))
	children := make(map[string][]*protocol.AgentSnapshot)
	for i := range agents {
		a := &agents[i]
		if a.Archived || a.SideChatOf != "" || a.ID == "" {
			continue
		}
		live[a.ID] = a
		if a.ParentAgentID != "" {
			children[a.ParentAgentID] = append(children[a.ParentAgentID], a)
		}
	}
	root := live[selected]
	if root == nil {
		return TaskFamily{}
	}
	for depth := 0; live[root.ParentAgentID] != nil; depth++ {
		if depth >= len(live) {
			return TaskFamily{}
		}
		root = live[root.ParentAgentID]
	}
	family := TaskFamily{Main: taskEntry(root)}
	add := func(e TaskEntry) {
		if !e.Waiting && (e.Kind == AttentionIdle || e.Kind == AttentionReady) {
			family.Completed = append(family.Completed, e)
		} else {
			family.Working = append(family.Working, e)
		}
	}
	pending := []*protocol.AgentSnapshot{root}
	for len(pending) > 0 {
		a := pending[0]
		pending = append(pending[1:], children[a.ID]...)
		if a != root {
			add(taskEntry(a))
		}
		for _, sub := range a.ProviderSubagents {
			if sub.Dismissed || sub.ID == "" {
				continue
			}
			e := TaskEntry{AgentID: a.ID, TranscriptID: sub.ID, Updated: sub.UpdatedAt,
				Title: cmp.Or(strings.TrimSpace(sub.Description), strings.TrimSpace(sub.Title), sub.Provider), Kind: AttentionWorking}
			switch sub.Status {
			case protocol.ProviderSubagentFailed:
				e.Kind = AttentionFailed
			case protocol.ProviderSubagentCompleted, protocol.ProviderSubagentCanceled:
				e.Kind = AttentionIdle
				e.Canceled = sub.Status == protocol.ProviderSubagentCanceled
			}
			add(e)
		}
	}
	recent := func(a, b TaskEntry) int {
		return cmp.Or(b.Updated.Compare(a.Updated), cmp.Compare(a.AgentID, b.AgentID), cmp.Compare(a.TranscriptID, b.TranscriptID))
	}
	slices.SortFunc(family.Working, recent)
	slices.SortFunc(family.Completed, recent)
	return family
}

// OpenTaskEntry keeps the current workspace and its open tools mounted on
// same-workspace switches. Provider transcripts are read-only overlays.
func (s *AppState) OpenTaskEntry(entry TaskEntry) {
	a := s.agentUntracked(entry.AgentID)
	if !splitCandidate(a) {
		return
	}
	if entry.TranscriptID != "" {
		for _, sub := range a.ProviderSubagents {
			if sub.ID == entry.TranscriptID && !sub.Dismissed {
				s.ActivePane.Set(PaneChat)
				s.OpenSubagentTranscript(a.ID, sub.ID)
				return
			}
		}
		return
	}
	s.Scope.Batch(func() {
		if a.WorkspaceID != s.SelectedWorkspaceID.GetUntracked() {
			s.OpenAgent(a.ID)
		} else if a.ID != s.SelectedAgentID.GetUntracked() {
			s.SelectAgent(a.ID)
		}
		s.ActivePane.Set(PaneChat)
		s.FocusedChatPane.Set(ChatPaneMain)
	})
}
