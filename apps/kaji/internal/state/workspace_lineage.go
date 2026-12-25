package state

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Sidebar provenance filters (Orca sidebar layout filters): each one hides the workspaces of one origin from the workspace list.
const (
	// SidebarHideAutomation hides the per-run workspaces schedules create.
	SidebarHideAutomation = "automation"
	// SidebarHideCLI hides workspaces created with the kaji command line.
	SidebarHideCLI = "cli"
	// SidebarHideOtherClient hides workspaces created from the mobile app or a browser.
	SidebarHideOtherClient = "other_client"
)

// treeKeyPrefix keys a parent workspace's collapsed children in ShellUIState.CollapsedSections.
const treeKeyPrefix = "tree:"

// WorkspaceTreeKey is the collapse key of a parent workspace's nested rows.
func WorkspaceTreeKey(workspaceID string) string { return treeKeyPrefix + workspaceID }

// provenanceFilter is the sidebar filter that hides workspaces of provenance p, "" when none does.
func provenanceFilter(p protocol.WorkspaceProvenance) string {
	switch p {
	case protocol.ProvenanceSchedule:
		return SidebarHideAutomation
	case protocol.ProvenanceCLI:
		return SidebarHideCLI
	case protocol.ProvenanceOtherClient:
		return SidebarHideOtherClient
	}
	return ""
}

// ProvenanceHidden reports whether the sidebar filter is on (tracked).
func (sh *ShellUIState) ProvenanceHidden(filter string) bool {
	return containsID(sh.HiddenProvenance.Get(), filter)
}

// ToggleProvenanceFilter turns a sidebar provenance filter on or off and remembers it across launches.
func (sh *ShellUIState) ToggleProvenanceFilter(filter string) {
	_ = sh.HiddenProvenance.Update(func(list []string) []string {
		next := make([]string, 0, len(list)+1)
		found := false
		for _, f := range list {
			if f == filter {
				found = true
				continue
			}
			next = append(next, f)
		}
		if !found {
			next = append(next, filter)
		}
		return next
	})
}

// workspaceHiddenByProvenance reports whether one of the hidden filters covers the workspace's provenance.
func workspaceHiddenByProvenance(w protocol.Workspace, sessions []protocol.SessionSnapshot, hidden []string) bool {
	if len(hidden) == 0 {
		return false
	}
	f := provenanceFilter(w.Provenance(sessions))
	return f != "" && containsID(hidden, f)
}

// NestWorkspaces orders list as a tree: each workspace follows its parent one level deeper, siblings keep their order in list, and a workspace whose parent is not in list stays at the top level. Rows under a parent that collapsed reports true for are left out. It returns the rows, each row's depth and each parent's number of nested workspaces in list.
func NestWorkspaces(list []protocol.Workspace, collapsed func(parentID string) bool) ([]protocol.Workspace, map[string]int, map[string]int) {
	byID := make(map[string]protocol.Workspace, len(list))
	for _, w := range list {
		byID[w.ID] = w
	}
	kids := map[string][]protocol.Workspace{}
	var roots []protocol.Workspace
	for _, w := range list {
		if _, ok := byID[w.ParentWorkspaceID]; ok && w.ParentWorkspaceID != w.ID {
			kids[w.ParentWorkspaceID] = append(kids[w.ParentWorkspaceID], w)
			continue
		}
		roots = append(roots, w)
	}
	children := map[string]int{}
	for id, k := range kids {
		children[id] = len(k)
	}
	depth := map[string]int{}
	out := make([]protocol.Workspace, 0, len(list))
	placed := map[string]bool{}
	var walk func(w protocol.Workspace, d int)
	walk = func(w protocol.Workspace, d int) {
		if placed[w.ID] {
			return
		}
		placed[w.ID] = true
		out = append(out, w)
		depth[w.ID] = d
		if collapsed != nil && collapsed(w.ID) {
			return
		}
		for _, k := range kids[w.ID] {
			walk(k, d+1)
		}
	}
	for _, w := range roots {
		walk(w, 0)
	}
	// A parent chain that loops has no root; show its members flat rather than lose them.
	for _, w := range list {
		if !placed[w.ID] && !underCollapsed(w, byID, collapsed) {
			walk(w, 0)
		}
	}
	return out, depth, children
}

// underCollapsed reports whether one of w's ancestors in byID is collapsed, so its absence from the tree is intended.
func underCollapsed(w protocol.Workspace, byID map[string]protocol.Workspace, collapsed func(string) bool) bool {
	if collapsed == nil {
		return false
	}
	seen := map[string]bool{w.ID: true}
	for p := w.ParentWorkspaceID; p != "" && !seen[p]; {
		parent, ok := byID[p]
		if !ok {
			return false
		}
		if collapsed(p) {
			return true
		}
		seen[p] = true
		p = parent.ParentWorkspaceID
	}
	return false
}

// WorkspaceDescendantIDs lists the active workspaces nested, at any depth, under the workspaces ids, leaving out ids themselves.
func WorkspaceDescendantIDs(all []protocol.Workspace, ids []string) []string {
	kids := map[string][]string{}
	for _, w := range all {
		if !w.Archived && w.ParentWorkspaceID != "" {
			kids[w.ParentWorkspaceID] = append(kids[w.ParentWorkspaceID], w.ID)
		}
	}
	seen := map[string]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	var out []string
	queue := append([]string(nil), ids...)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, k := range kids[id] {
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, k)
			queue = append(queue, k)
		}
	}
	return out
}

// ActiveDescendants lists the active workspaces nested under the workspaces ids (tracked).
func (sh *ShellUIState) ActiveDescendants(ids []string) []string {
	return WorkspaceDescendantIDs(sh.app.Workspaces.Get(), ids)
}

// RequestArchiveWithDescendants archives the workspaces ids together with every active workspace nested under them, asking first as RequestArchiveWorkspaces does (Orca sleep with descendants).
func (sh *ShellUIState) RequestArchiveWithDescendants(ids []string) {
	all := append(append([]string(nil), ids...), WorkspaceDescendantIDs(sh.app.Workspaces.GetUntracked(), ids)...)
	sh.RequestArchiveWorkspaces(all)
}

// WorkspaceDetailsDraft is what the workspace details dialog showed when it opened (Opened*) and what it holds now; only the fields the user edited are saved, so a title or comment a session wrote while the dialog was open is not overwritten with the stale copy.
type WorkspaceDetailsDraft struct {
	OpenedTitle, OpenedComment string
	Title, Comment             string
}

// SaveWorkspaceDetails renames a workspace and replaces its status comment, sending only what the user edited, and closes the details dialog once both are saved.
func (s *AppState) SaveWorkspaceDetails(workspaceID string, d WorkspaceDetailsDraft) {
	cl := s.Client()
	title := strings.TrimSpace(d.Title)
	comment := strings.TrimSpace(d.Comment)
	if cl == nil || workspaceID == "" {
		return
	}
	rename := title != "" && title != strings.TrimSpace(d.OpenedTitle)
	recomment := comment != strings.TrimSpace(d.OpenedComment)
	if !rename && !recomment {
		s.RenameWorkspaceID.Set("")
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var saved []protocol.Workspace
		var err error
		if rename {
			var ws protocol.Workspace
			if ws, err = cl.RenameWorkspace(ctx, workspaceID, title); err == nil {
				saved = append(saved, ws)
			}
		}
		if err == nil && recomment {
			var ws protocol.Workspace
			if ws, err = cl.SetWorkspaceStatus(ctx, protocol.WorkspaceStatusRequest{WorkspaceID: workspaceID, Comment: &comment}); err == nil {
				saved = append(saved, ws)
			}
		}
		s.Scope.Post(func() {
			for _, ws := range saved {
				s.upsertWorkspace(ws)
			}
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.RenameWorkspaceID.Set("")
		})
	}()
}

// WorkspaceProvenanceText says where a workspace came from, naming the session that created it while that session is still known.
func WorkspaceProvenanceText(cx *core.Scope, w protocol.Workspace, sessions []protocol.SessionSnapshot) string {
	switch w.Provenance(sessions) {
	case protocol.ProvenanceCLI:
		return locales.WorkspaceCreatedByCLI(cx)
	case protocol.ProvenanceMCPSession:
		for _, a := range sessions {
			if w.CreatorSessionID != "" && a.ID == w.CreatorSessionID && a.Title != "" {
				return locales.WorkspaceCreatedByNamedSession(cx, a.Title)
			}
		}
		return locales.WorkspaceCreatedBySession(cx)
	case protocol.ProvenanceOtherClient:
		return locales.WorkspaceCreatedByOtherClient(cx)
	case protocol.ProvenanceSchedule:
		return locales.WorkspaceCreatedBySchedule(cx)
	case protocol.ProvenanceArena:
		return locales.WorkspaceCreatedByArena(cx)
	}
	return locales.WorkspaceCreatedByUser(cx)
}
