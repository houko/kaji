package state

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type projectSearchScratch struct {
	wsSpan  map[string]idxSpan
	nextIdx []int
}

var projectSearchScratchPool = sync.Pool{
	New: func() any {
		return &projectSearchScratch{
			wsSpan: make(map[string]idxSpan, 64),
		}
	},
}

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
	// FreezeTouch: a finger is on the list, or the list still moves from one.
	FreezeTouch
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
		// A touch lasts too short to be told what it held back.
		if n := core.Untracked(cx, sh.SidebarPendingWhileFrozen); n > 0 && was != FreezeTouch {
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
		frozen := sh.SidebarFrozen.Get()
		if frozen == nil {
			return
		}
		view := sh.sidebarView()
		opened := sh.app.SelectedWorkspaceID.Get()
		sh.app.Workspaces.Get()
		cx.Untrack(func() {
			if sh.freezeHeld == 0 {
				return
			}
			if view != sh.frozenView || (opened != "" && !sectionsHave(frozen, opened) && sectionsHave(sh.sidebarSectionsNow(), opened)) {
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
	workspaces := app.Workspaces.Get()
	collapsed := sh.CollapsedSections.Get()
	hidden := sh.HiddenProvenance.Get()
	var b strings.Builder
	b.Grow(64)
	b.WriteString(sh.GroupingNow())
	b.WriteByte(0)
	b.WriteString(strconv.FormatBool(sh.SidebarNested.Get()))
	b.WriteByte(0)
	b.WriteString(app.SidebarFilter.Get())
	b.WriteByte(0)
	b.WriteString(app.SelectedLabelID.Get())
	b.WriteByte(0)
	b.WriteString(strconv.FormatBool(app.ShowArchived.Get()))
	b.WriteByte(0)
	b.WriteString(strconv.FormatBool(app.SidebarActiveFirst.Get()))
	b.WriteByte(0)
	for i, s := range collapsed {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s)
	}
	b.WriteByte(0)
	for i, s := range hidden {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s)
	}
	b.WriteByte(0)
	firstPinned := true
	for i := range workspaces {
		if workspaces[i].Pinned {
			if !firstPinned {
				b.WriteByte(',')
			}
			firstPinned = false
			b.WriteString(workspaces[i].ID)
		}
	}
	return b.String()
}

// sidebarSectionsNow is the sidebar's rows by section (tracked): the status list (InboxSections), or the workspaces grouped by project, Paseo's sidebar-workspace-list, when the user groups by project. By project, the filters, Show archived and Active-first apply, and a project's workspaces nest under their parents while SidebarNested is on.
func (sh *ShellUIState) sidebarSectionsNow() []SidebarSection {
	if sh.GroupingNow() == SidebarGroupStatus {
		return sh.InboxSections()
	}
	if sh.projectSections != nil {
		return sh.projectSections.Get()
	}
	return sh.sidebarSectionsProject()
}

func workspaceMatchesProjectQuery(w protocol.Workspace, query, projectName string, sessions []protocol.SessionSnapshot) bool {
	return WorkspaceSearchMatches(query, w, projectName, sessions)
}

func (sh *ShellUIState) sidebarSectionsProject() []SidebarSection {
	app := sh.app
	all := app.Workspaces.Get()
	sessions := app.Sessions.Get()
	query := app.SidebarFilter.Get()
	labelID := app.SelectedLabelID.Get()
	showArch := app.ShowArchived.Get()
	activeFirst := app.SidebarActiveFirst.Get()
	nested := sh.SidebarNested.Get()
	hidden := sh.HiddenProvenance.Get()
	prov := newProvenanceIndex(sessions, hidden)
	projects := app.Projects.Get()
	projName := make(map[string]string, len(projects))
	for i := range projects {
		projName[projects[i].ID] = projects[i].Name
	}

	matcher := NewSearchMatcher(query)
	hasQuery := !matcher.Empty()
	var queryWSSpan map[string]idxSpan
	var queryNextIdx []int
	if hasQuery && len(sessions) > 0 {
		sc := projectSearchScratchPool.Get().(*projectSearchScratch)
		defer func() {
			clear(sc.wsSpan)
			projectSearchScratchPool.Put(sc)
		}()
		queryWSSpan = sc.wsSpan
		if cap(sc.nextIdx) < len(sessions) {
			sc.nextIdx = make([]int, len(sessions))
		} else {
			sc.nextIdx = sc.nextIdx[:len(sessions)]
		}
		queryNextIdx = sc.nextIdx
		for i := range sessions {
			queryNextIdx[i] = -1
			a := &sessions[i]
			if a.Archived {
				continue
			}
			wsID := a.WorkspaceID
			if sp, ok := queryWSSpan[wsID]; ok {
				queryNextIdx[sp.tail] = i
				sp.tail = i
				queryWSSpan[wsID] = sp
			} else {
				queryWSSpan[wsID] = idxSpan{head: i, tail: i}
			}
		}
	}

	var pinned, regular []protocol.Workspace
	for i := range all {
		w := &all[i]
		if w.Archived != showArch {
			continue
		}
		if labelID != "" && !containsID(w.LabelIDs, labelID) {
			continue
		}
		if hasQuery && !matcher.matchesWorkspaceIndexed(w, projName[w.ProjectID], sessions, queryWSSpan, queryNextIdx) {
			continue
		}
		if prov.hiddenWorkspace(*w) {
			continue
		}
		if w.Pinned {
			pinned = append(pinned, *w)
		} else {
			regular = append(regular, *w)
		}
	}
	if activeFirst && len(regular) > 1 {
		// Precompute urgency bucket per workspace in O(A) instead of scanning sessions inside sort.SliceStable O(W log W * A).
		// 0 = attention, 1 = running, 2 = idle/inactive (represented as absent or 2).
		urgencyByWS := make(map[string]uint8, len(regular))
		for i := range sessions {
			a := &sessions[i]
			if a.Archived {
				continue
			}
			wsID := a.WorkspaceID
			cur, ok := urgencyByWS[wsID]
			if ok && cur == 0 {
				continue
			}
			if sessionNeedsInputPtr(a) {
				urgencyByWS[wsID] = 0
				continue
			}
			if a.SideChatOf != "" {
				continue
			}
			if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
				urgencyByWS[wsID] = 1
			}
		}
		urgencyOf := func(wsID string) uint8 {
			if u, ok := urgencyByWS[wsID]; ok {
				return u
			}
			return 2
		}
		sort.SliceStable(regular, func(i, j int) bool {
			ui, uj := urgencyOf(regular[i].ID), urgencyOf(regular[j].ID)
			if ui != uj {
				return ui < uj
			}
			return regular[i].UpdatedAt.After(regular[j].UpdatedAt)
		})
	}

	var out []SidebarSection
	if len(pinned) > 0 {
		out = append(out, SidebarSection{Kind: "pinned", Key: "pinned", Workspaces: pinned})
	}
	if sh.GroupingNow() == SidebarGroupTimeline {
		return append(out, BuildWorkspaceTimelineSections(regular, time.Now())...)
	}
	index := make(map[string]int, len(projects)+1)
	for _, w := range regular {
		pid := w.ProjectID
		i, ok := index[pid]
		if !ok {
			name := projName[pid]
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
		collapsedList := sh.CollapsedSections.Get()
		var collapsedSet map[string]struct{}
		if len(collapsedList) > 0 {
			collapsedSet = make(map[string]struct{}, len(collapsedList))
			for _, k := range collapsedList {
				collapsedSet[k] = struct{}{}
			}
		}
		isTreeCollapsed := func(id string) bool {
			if len(collapsedSet) == 0 {
				return false
			}
			_, ok := collapsedSet[WorkspaceTreeKey(id)]
			return ok
		}
		for i := range out {
			if out[i].Kind == "project" {
				out[i].Workspaces, out[i].Depth, out[i].Children = NestWorkspaces(out[i].Workspaces, isTreeCollapsed)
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
