package state

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SidebarSection is one group of rows of the sidebar or of Home. Kind is "inbox" for a section of the status list, "pinned" or "project" when grouped by project, "home" on Home; Key identifies it for collapsing ("inbox:needs", "project:<id>"); Name is the status list's section or the project's name.
type SidebarSection struct {
	Kind       string
	Key        string
	Name       string
	ProjectID  string
	Workspaces []protocol.Workspace
	// Depth and Children nest the rows of project sections under their parent workspaces: each row's level and each parent's number of nested workspaces (see NestWorkspaces). Both are nil in other sections, whose rows are flat.
	Depth    map[string]int
	Children map[string]int
}

// FreezeReason is why the sidebar holds its layout (FreezeLayout). The views that see each one report when it starts and ends (ShellUIState.FreezeSidebar); the layout holds while any is on.
type FreezeReason uint8

const (
	// FreezePointer: the pointer rests on the list.
	FreezePointer FreezeReason = 1 << iota
	// FreezeFocus: the keyboard focus is in the list.
	FreezeFocus
	// FreezeModifier: mod is held.
	FreezeModifier
)

// SidebarSections is the sidebar's rows by section (tracked): fresh from sidebarSectionsNow, or held in place while the sidebar is frozen and the user has not changed what it shows since.
func (sh *ShellUIState) SidebarSections() []SidebarSection {
	fresh := sh.sidebarSectionsNow()
	if frozen := sh.SidebarFrozen.Get(); frozen != nil && sh.frozenView == sh.sidebarView() {
		return FreezeLayout(fresh, frozen)
	}
	return fresh
}

// SidebarPendingWhileFrozen is how many rows the frozen sidebar holds back (tracked).
func (sh *ShellUIState) SidebarPendingWhileFrozen() int {
	fresh := sh.sidebarSectionsNow()
	if frozen := sh.SidebarFrozen.Get(); frozen != nil && sh.frozenView == sh.sidebarView() {
		return PendingWhileFrozen(fresh, FreezeLayout(fresh, frozen))
	}
	return 0
}

// FreezeSidebar turns reason on or off. The first reason on holds the layout on screen; the last one off lets it go and has the screen reader say how many rows it held back.
func (sh *ShellUIState) FreezeSidebar(reason FreezeReason, on bool) {
	was := sh.freezeHeld
	sh.freezeHeld &^= reason
	if on {
		sh.freezeHeld |= reason
	}
	switch {
	case was == 0 && sh.freezeHeld != 0:
		sh.snapshotSidebar()
	case was != 0 && sh.freezeHeld == 0:
		cx := sh.app.Scope
		if n := core.Untracked(cx, sh.SidebarPendingWhileFrozen); n > 0 {
			cx.Announce(locales.SidebarNewWhileFrozen(cx, strconv.Itoa(n)))
		}
		sh.SidebarFrozen.Set(nil)
	}
}

// snapshotSidebar holds the layout the sidebar shows now.
func (sh *ShellUIState) snapshotSidebar() {
	cx := sh.app.Scope
	sh.frozenView = core.Untracked(cx, sh.sidebarView)
	sh.SidebarFrozen.Set(core.Untracked(cx, sh.sidebarSectionsNow))
}

// watchSidebarFreeze holds the new layout when the user changes what the sidebar shows while it is frozen (a grouping, filter, collapsed tree or pin), or opens a workspace the frozen layout does not have (one just made from the empty list's demo button, the New Workspace dialog or the command palette), so rows the user brought in show at once instead of waiting as new rows.
func (sh *ShellUIState) watchSidebarFreeze(cx *core.Scope) {
	cx.Effect(func() {
		view := sh.sidebarView()
		opened := sh.app.SelectedWorkspaceID.Get()
		sh.app.Workspaces.Get()
		cx.Untrack(func() {
			if sh.freezeHeld == 0 {
				return
			}
			if view != sh.frozenView || (opened != "" && !sectionsHave(sh.SidebarFrozen.Get(), opened) && sectionsHave(sh.sidebarSectionsNow(), opened)) {
				sh.snapshotSidebar()
			}
		})
	})
}

// sectionsHave reports whether a row of secs is workspace wsID.
func sectionsHave(secs []SidebarSection, wsID string) bool {
	for _, sec := range secs {
		for _, w := range sec.Workspaces {
			if w.ID == wsID {
				return true
			}
		}
	}
	return false
}

// sidebarView names what the sidebar is asked to show (tracked), apart from the workspaces' state: the grouping, filters, collapsed trees and the pinned workspaces, which only the user changes, so a row the user pins or unpins from its menu moves at once.
func (sh *ShellUIState) sidebarView() string {
	app := sh.app
	var pinned []string
	for _, w := range app.Workspaces.Get() {
		if w.Pinned {
			pinned = append(pinned, w.ID)
		}
	}
	return strings.Join([]string{
		sh.GroupingNow(), strconv.FormatBool(sh.SidebarNested.Get()), app.SidebarFilter.Get(), app.SelectedLabelID.Get(),
		strconv.FormatBool(app.ShowArchived.Get()), strconv.FormatBool(app.SidebarActiveFirst.Get()),
		strings.Join(sh.CollapsedSections.Get(), ","), strings.Join(sh.HiddenProvenance.Get(), ","), strings.Join(pinned, ","),
	}, "\x00")
}

// sidebarSectionsNow is the sidebar's rows by section (tracked): the status list (InboxSections), or the workspaces grouped by project, Paseo's sidebar-workspace-list, when the user groups by project. By project, the filters, Show archived and Active-first apply, and a project's workspaces nest under their parents while SidebarNested is on.
func (sh *ShellUIState) sidebarSectionsNow() []SidebarSection {
	if sh.GroupingNow() == SidebarGroupStatus {
		return sh.InboxSections()
	}
	app := sh.app
	all := app.Workspaces.Get()
	agents := app.Agents.Get()
	query := strings.ToLower(strings.TrimSpace(app.SidebarFilter.Get()))
	labelID := app.SelectedLabelID.Get()
	showArch := app.ShowArchived.Get()
	activeFirst := app.SidebarActiveFirst.Get()
	nested := sh.SidebarNested.Get()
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

	projects := app.Projects.Get()
	var out []SidebarSection
	if len(pinned) > 0 {
		out = append(out, SidebarSection{Kind: "pinned", Key: "pinned", Workspaces: pinned})
	}
	if sh.GroupingNow() == SidebarGroupTimeline {
		return append(out, BuildWorkspaceTimelineSections(regular, time.Now())...)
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
	if nested {
		for i := range out {
			if out[i].Kind == "project" {
				sh.nestSection(&out[i])
			}
		}
	}
	return out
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
