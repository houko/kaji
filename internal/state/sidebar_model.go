package state

import (
	"sort"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// SidebarSection is one group of sidebar rows. Kind is "all" for the ungrouped list, "pinned", "project", "status" or "inbox"; Key identifies it for collapsing ("project:<id>", "status:running", "inbox:needs"); Name is the project's name, the status bucket or the inbox section.
type SidebarSection struct {
	Kind       string
	Key        string
	Name       string
	ProjectID  string
	Workspaces []protocol.Workspace
	// Depth and Children nest the rows of the ungrouped list and of project sections under their parent workspaces: each row's level and each parent's number of nested workspaces (see NestWorkspaces). Both are nil in other sections, whose rows are flat.
	Depth    map[string]int
	Children map[string]int
}

// Status buckets in the order the status grouping shows them.
var sidebarStatusOrder = []string{"attention", "running", "idle", "inactive"}

// SidebarSections filters and groups the sidebar's workspaces as the grouping mode says, or projects them into the inbox in inbox mode (tracked): Paseo's sidebar-workspace-list (by project) and sidebar-status-list (by status).
func (sh *ShellUIState) SidebarSections() []SidebarSection {
	if sh.SidebarMode.Get() == SidebarModeInbox {
		return sh.InboxSections()
	}
	app := sh.app
	all := app.Workspaces.Get()
	agents := app.Agents.Get()
	query := strings.ToLower(strings.TrimSpace(app.SidebarFilter.Get()))
	labelID := app.SelectedLabelID.Get()
	showArch := app.ShowArchived.Get()
	activeFirst := app.SidebarActiveFirst.Get()
	mode := sh.SidebarGroupMode.Get()
	hidden := sh.HiddenProvenance.Get()

	urgency := func(wsID string) int {
		switch sh.WorkspaceStatusBucket(wsID, agents) {
		case "attention":
			return 0
		case "running":
			return 1
		}
		return 2
	}

	var pinned, regular []protocol.Workspace
	for _, w := range all {
		if w.Archived != showArch {
			continue
		}
		if labelID != "" && !containsID(w.LabelIDs, labelID) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(w.Title+" "+w.Branch+" "+w.Cwd+" "+w.Comment), query) {
			continue
		}
		if workspaceHiddenByProvenance(w, agents, hidden) {
			continue
		}
		if w.Pinned {
			pinned = append(pinned, w)
		} else {
			regular = append(regular, w)
		}
	}
	if activeFirst {
		sort.SliceStable(regular, func(i, j int) bool {
			ui, uj := urgency(regular[i].ID), urgency(regular[j].ID)
			if ui != uj {
				return ui < uj
			}
			return regular[i].UpdatedAt.After(regular[j].UpdatedAt)
		})
	}

	switch mode {
	case SidebarGroupProject:
		projects := app.Projects.Get()
		var out []SidebarSection
		if len(pinned) > 0 {
			out = append(out, SidebarSection{Kind: "pinned", Key: "pinned", Workspaces: pinned})
		}
		index := map[string]int{}
		for _, w := range regular {
			pid := w.ProjectID
			i, ok := index[pid]
			if !ok {
				name := ""
				for _, p := range projects {
					if p.ID == pid {
						name = p.Name
					}
				}
				if name == "" && pid != "" {
					name = baseName(w.Cwd)
				}
				out = append(out, SidebarSection{Kind: "project", Key: "project:" + pid, Name: name, ProjectID: pid})
				i = len(out) - 1
				index[pid] = i
			}
			out[i].Workspaces = append(out[i].Workspaces, w)
		}
		for i := range out {
			if out[i].Kind == "project" {
				sh.nestSection(&out[i])
			}
		}
		return out
	case SidebarGroupStatus:
		buckets := map[string][]protocol.Workspace{}
		for _, w := range append(append([]protocol.Workspace(nil), pinned...), regular...) {
			b := sh.WorkspaceStatusBucket(w.ID, agents)
			buckets[b] = append(buckets[b], w)
		}
		var out []SidebarSection
		for _, b := range sidebarStatusOrder {
			if len(buckets[b]) > 0 {
				out = append(out, SidebarSection{Kind: "status", Key: "status:" + b, Name: b, Workspaces: buckets[b]})
			}
		}
		return out
	}
	flat := SidebarSection{Kind: "all", Key: "all", Workspaces: append(pinned, regular...)}
	sh.nestSection(&flat)
	return []SidebarSection{flat}
}

// nestSection orders the section's rows as a tree under their parent workspaces, leaving out the rows of collapsed parents.
func (sh *ShellUIState) nestSection(sec *SidebarSection) {
	sec.Workspaces, sec.Depth, sec.Children = NestWorkspaces(sec.Workspaces, func(id string) bool {
		return sh.SectionCollapsed(WorkspaceTreeKey(id))
	})
}

// VisibleWorkspaceOrder is the sidebar rows top to bottom, collapsed sections left out (tracked), for keyboard navigation and Shift-click ranges.
func (sh *ShellUIState) VisibleWorkspaceOrder() []string {
	var ids []string
	for _, sec := range sh.SidebarSections() {
		if sec.Kind != "all" && sh.SectionCollapsed(sec.Key) {
			continue
		}
		for _, w := range sec.Workspaces {
			ids = append(ids, w.ID)
		}
	}
	return ids
}

func baseName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}
