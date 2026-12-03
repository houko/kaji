package state

import (
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// SidebarSection is one group of sidebar rows. Kind is "pinned", "time" (a time bucket of the ungrouped list), "project", "status", "inbox" or "empty" (the projects with no rows); Key identifies it for collapsing ("time:today", "project:<id>", "status:running", "inbox:needs"); Name is the time bucket (SidebarBucket* or a "2026-03" month), the project's name, the status bucket or the inbox section.
type SidebarSection struct {
	Kind       string
	Key        string
	Name       string
	ProjectID  string
	Workspaces []protocol.Workspace
	// Depth and Children nest the rows of the ungrouped list and of project sections under their parent workspaces: each row's level and each parent's number of nested workspaces (see NestWorkspaces). Both are nil in other sections, whose rows are flat.
	Depth    map[string]int
	Children map[string]int
	// Buckets splits a project section's rows into time buckets, shown as sub-headers.
	Buckets []SidebarBucket
	// More counts the rows a project section leaves out past its cap ("Show all · N more"); Expanded says the section shows rows past its cap because the user asked for all of them.
	More     int
	Expanded bool
	// EmptyProjects are the projects of an "empty" section.
	EmptyProjects []protocol.Project
}

// Status buckets in the order the status grouping shows them.
var sidebarStatusOrder = []string{"attention", "running", "idle", "inactive"}

// SidebarSections filters and groups the sidebar's workspaces as the grouping mode says (see BuildSidebar), or projects them into the inbox in inbox mode (tracked).
func (sh *ShellUIState) SidebarSections() []SidebarSection {
	if sh.SidebarMode.Get() == SidebarModeInbox {
		return sh.InboxSections()
	}
	app := sh.app
	agents := app.Agents.Get()
	return BuildSidebar(SidebarInput{
		Workspaces:       app.Workspaces.Get(),
		Agents:           agents,
		Projects:         app.Projects.Get(),
		Query:            app.SidebarFilter.Get(),
		LabelID:          app.SelectedLabelID.Get(),
		ShowArchived:     app.ShowArchived.Get(),
		HiddenProvenance: sh.HiddenProvenance.Get(),
		QuickFilters:     sh.QuickFilters.Get(),
		ProjectFilters:   sh.ProjectQuickFilters.Get(),
		ActiveFirst:      app.SidebarActiveFirst.Get(),
		Mode:             sh.SidebarGroupMode.Get(),
		ProjectRecent:    sh.SidebarProjectRecent.Get(),
		Collapsed:        sh.SectionCollapsed,
		Status:           func(wsID string) string { return sh.WorkspaceStatusBucket(wsID, agents) },
		Now:              sh.sidebarToday.Get(),
	})
}

// VisibleWorkspaceOrder is the sidebar rows top to bottom, collapsed sections left out (tracked), for keyboard navigation and Shift-click ranges.
func (sh *ShellUIState) VisibleWorkspaceOrder() []string {
	var ids []string
	for _, sec := range sh.SidebarSections() {
		if sh.SectionCollapsed(sec.Key) {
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
