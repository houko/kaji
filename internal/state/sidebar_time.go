package state

import (
	"sort"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// Sidebar time buckets (Alma and Amp thread lists): the workspace list groups rows by their last activity, newest first. Rows older than 30 days fall into one bucket per month, named by SidebarMonthLayout.
const (
	// SidebarBucketActive leads the list while active-first sorting is on: workspaces waiting for the user or running.
	SidebarBucketActive    = "active"
	SidebarBucketToday     = "today"
	SidebarBucketYesterday = "yesterday"
	// SidebarBucketWeek is the previous 7 days before yesterday.
	SidebarBucketWeek = "week"
	// SidebarBucketMonth is the previous 30 days before those.
	SidebarBucketMonth = "month"
	// SidebarBucketEarlier holds rows with no recorded activity.
	SidebarBucketEarlier = "earlier"
	// SidebarMonthLayout names a month bucket ("2026-03").
	SidebarMonthLayout = "2006-01"
)

// Sidebar quick filters (Alma's per-project filters): each keeps only the workspaces it describes, and filters that are on combine, a workspace staying only when it matches all of them.
const (
	// SidebarFilterWaiting keeps workspaces with an agent waiting on a permission or a question.
	SidebarFilterWaiting = "waiting"
	// SidebarFilterUnread keeps workspaces with an unread finish or error.
	SidebarFilterUnread = "unread"
	// SidebarFilterNotRenamed keeps workspaces whose title Kaji derived or generated.
	SidebarFilterNotRenamed = "not-renamed"
)

// SidebarQuickFilters lists the quick filters in the order the sidebar shows them.
var SidebarQuickFilters = []string{SidebarFilterWaiting, SidebarFilterUnread, SidebarFilterNotRenamed}

// SidebarProjectRecentDefault is how many top-level workspaces a project section shows before "Show all"; SidebarProjectRecentOptions are the choices settings offers, 0 showing them all.
const SidebarProjectRecentDefault = 5

var SidebarProjectRecentOptions = []int{3, 5, 10, 20, 0}

// SidebarEmptyProjectsKey keys the folded row of projects with no workspace in the list; it starts collapsed.
const SidebarEmptyProjectsKey = "empty-projects"

// sidebarMoreKeyPrefix keys a project section shown past its cap ("more:project:<id>"); those keys start collapsed, so a listed key means expanded.
const sidebarMoreKeyPrefix = "more:"

// SidebarMoreKey is the collapse key of the rows a project section leaves out past its cap.
func SidebarMoreKey(sectionKey string) string { return sidebarMoreKeyPrefix + sectionKey }

// SidebarTimeKey is the key of a time bucket: the section key in the ungrouped list, the bucket key inside project sections.
func SidebarTimeKey(bucket string) string { return "time:" + bucket }

// SidebarBucketAnchor names a time bucket's sub-header inside a project section, for the scrubber to scroll to.
func SidebarBucketAnchor(sectionKey, bucketKey string) string { return sectionKey + "/" + bucketKey }

// SidebarRowAnchor names a workspace row, for the scrubber to scroll to.
func SidebarRowAnchor(workspaceID string) string { return "ws:" + workspaceID }

// sidebarCollapsedByDefault reports whether the sidebar section key starts collapsed, so a remembered key means expanded: the inbox's Working and Done sections, the empty projects row and the rows past a project's cap.
func sidebarCollapsedByDefault(key string) bool {
	return inboxCollapsedByDefault[key] || key == SidebarEmptyProjectsKey || strings.HasPrefix(key, sidebarMoreKeyPrefix)
}

// SidebarBucket is a run of rows of one time bucket inside a project section: Workspaces[Start:End].
type SidebarBucket struct {
	Key, Name  string
	Start, End int
}

// SidebarTimeBucket names the time bucket of activity at, as now's calendar in now's time zone sees it: today, yesterday, the previous 7 days, the previous 30 days, then the month ("2026-03"). A zero time is SidebarBucketEarlier.
func SidebarTimeBucket(at, now time.Time) string {
	if at.IsZero() {
		return SidebarBucketEarlier
	}
	loc := now.Location()
	at = at.In(loc)
	y, m, d := now.Date()
	// Midnights by calendar date, so days that daylight saving makes 23 or 25 hours long still count as one.
	midnight := func(daysAgo int) time.Time { return time.Date(y, m, d-daysAgo, 0, 0, 0, 0, loc) }
	switch {
	case !at.Before(midnight(0)):
		return SidebarBucketToday
	case !at.Before(midnight(1)):
		return SidebarBucketYesterday
	case !at.Before(midnight(7)):
		return SidebarBucketWeek
	case !at.Before(midnight(30)):
		return SidebarBucketMonth
	}
	return at.Format(SidebarMonthLayout)
}

// SidebarInput is what BuildSidebar groups: the workspaces and what decides which of them show, how and where.
type SidebarInput struct {
	Workspaces []protocol.Workspace
	Agents     []protocol.AgentSnapshot
	Projects   []protocol.Project
	// Query, LabelID, ShowArchived and HiddenProvenance are the sidebar's filter field, label chip, archived toggle and provenance filters.
	Query            string
	LabelID          string
	ShowArchived     bool
	HiddenProvenance []string
	// QuickFilters are the quick filters on for the whole list; ProjectFilters adds those on for one project's section, by project ID.
	QuickFilters   []string
	ProjectFilters map[string][]string
	ActiveFirst    bool
	// Mode is the grouping (SidebarGroup*).
	Mode string
	// ProjectRecent caps the top-level rows of a project section; 0 shows them all.
	ProjectRecent int
	// Collapsed reports whether a sidebar key is collapsed (ShellUIState.SectionCollapsed): parent workspaces' trees, and the rows past a project's cap.
	Collapsed func(key string) bool
	// Status names a workspace's status group (ShellUIState.WorkspaceStatusBucket).
	Status func(wsID string) string
	Now    time.Time
}

// sidebarAgentFacts is what a workspace's agents say about it: their latest activity, and whether one waits on the user or has an unread finish or error.
type sidebarAgentFacts struct {
	activity        time.Time
	waiting, unread bool
}

func collectAgentFacts(agents []protocol.AgentSnapshot) map[string]sidebarAgentFacts {
	facts := map[string]sidebarAgentFacts{}
	for _, a := range agents {
		if a.WorkspaceID == "" {
			continue
		}
		f := facts[a.WorkspaceID]
		if a.UpdatedAt.After(f.activity) {
			f.activity = a.UpdatedAt
		}
		if !a.Archived {
			if protocol.AgentNeedsInput(a) {
				f.waiting = true
			}
			if a.AttentionRequired && (a.AttentionReason == protocol.AttentionFinished || a.AttentionReason == protocol.AttentionError) {
				f.unread = true
			}
		}
		facts[a.WorkspaceID] = f
	}
	return facts
}

// matchesQuickFilters reports whether w matches every quick filter in filters.
func matchesQuickFilters(w protocol.Workspace, f sidebarAgentFacts, filters []string) bool {
	for _, q := range filters {
		switch q {
		case SidebarFilterWaiting:
			if !f.waiting {
				return false
			}
		case SidebarFilterUnread:
			if !f.unread {
				return false
			}
		case SidebarFilterNotRenamed:
			if w.TitleSource != protocol.TitleSourceAuto {
				return false
			}
		}
	}
	return true
}

// BuildSidebar filters and groups the sidebar's workspaces (Paseo's sidebar-workspace-list and sidebar-status-list, with Alma's and Amp's time sections). The ungrouped list leads with pinned workspaces, then one "time" section per time bucket; the project grouping sorts each project's rows into time buckets (SidebarSection.Buckets), caps them at ProjectRecent top-level rows, and folds projects left with no rows into one trailing "empty" section; the status grouping is by status alone.
func BuildSidebar(in SidebarInput) []SidebarSection {
	query := strings.ToLower(strings.TrimSpace(in.Query))
	facts := collectAgentFacts(in.Agents)
	all := make(map[string]protocol.Workspace, len(in.Workspaces))
	for _, w := range in.Workspaces {
		all[w.ID] = w
	}
	var pinned, regular []protocol.Workspace
	for _, w := range in.Workspaces {
		if w.Archived != in.ShowArchived {
			continue
		}
		if in.LabelID != "" && !containsID(w.LabelIDs, in.LabelID) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(w.Title+" "+w.Branch+" "+w.Cwd+" "+w.Comment), query) {
			continue
		}
		if workspaceHiddenByProvenance(w, in.Agents, in.HiddenProvenance) {
			continue
		}
		if !matchesQuickFilters(w, facts[w.ID], in.QuickFilters) {
			continue
		}
		if w.Pinned {
			pinned = append(pinned, w)
		} else {
			regular = append(regular, w)
		}
	}

	switch in.Mode {
	case SidebarGroupProject:
		return in.projectSections(pinned, regular, all, facts)
	case SidebarGroupStatus:
		return in.statusSections(pinned, regular)
	}
	var out []SidebarSection
	if len(pinned) > 0 {
		sec := SidebarSection{Kind: "pinned", Key: "pinned"}
		sec.Workspaces, sec.Depth, sec.Children = NestWorkspaces(pinned, all, func(id string) bool { return in.collapsed(WorkspaceTreeKey(id)) })
		out = append(out, sec)
	}
	t := in.tree(regular, all, facts)
	for _, b := range t.buckets(t.rows) {
		rows := t.rows[b.Start:b.End]
		out = append(out, SidebarSection{Kind: "time", Key: b.Key, Name: b.Name, Workspaces: rows, Depth: t.depth, Children: childrenWithin(t.children, rows)})
	}
	return out
}

// collapsed is in.Collapsed, or each key's default while it is nil.
func (in SidebarInput) collapsed(key string) bool {
	if in.Collapsed == nil {
		return sidebarCollapsedByDefault(key)
	}
	return in.Collapsed(key)
}

// status is in.Status, or "inactive" while it is nil.
func (in SidebarInput) status(wsID string) string {
	if in.Status == nil {
		return "inactive"
	}
	return in.Status(wsID)
}

func (in SidebarInput) urgency(wsID string) int {
	switch in.status(wsID) {
	case "attention":
		return 0
	case "running":
		return 1
	}
	return 2
}

func (in SidebarInput) statusSections(pinned, regular []protocol.Workspace) []SidebarSection {
	if in.ActiveFirst {
		sort.SliceStable(regular, func(i, j int) bool {
			ui, uj := in.urgency(regular[i].ID), in.urgency(regular[j].ID)
			if ui != uj {
				return ui < uj
			}
			return regular[i].UpdatedAt.After(regular[j].UpdatedAt)
		})
	}
	buckets := map[string][]protocol.Workspace{}
	for _, w := range append(append([]protocol.Workspace(nil), pinned...), regular...) {
		b := in.status(w.ID)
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

func (in SidebarInput) projectSections(pinned, regular []protocol.Workspace, all map[string]protocol.Workspace, facts map[string]sidebarAgentFacts) []SidebarSection {
	var out []SidebarSection
	if len(pinned) > 0 {
		out = append(out, SidebarSection{Kind: "pinned", Key: "pinned", Workspaces: pinned})
	}
	listed := map[string]bool{}
	for _, w := range pinned {
		listed[w.ProjectID] = true
	}
	var order []string
	byProject := map[string][]protocol.Workspace{}
	for _, w := range regular {
		if _, ok := byProject[w.ProjectID]; !ok {
			order = append(order, w.ProjectID)
		}
		byProject[w.ProjectID] = append(byProject[w.ProjectID], w)
		listed[w.ProjectID] = true
	}
	names := map[string]string{}
	for _, p := range in.Projects {
		names[p.ID] = p.Name
	}

	type built struct {
		sec     SidebarSection
		lead    time.Time
		urgency int
	}
	var secs []built
	for _, pid := range order {
		name := names[pid]
		if name == "" && pid != "" {
			name = baseName(byProject[pid][0].Cwd)
		}
		sec := SidebarSection{Kind: "project", Key: "project:" + pid, Name: name, ProjectID: pid}
		var rows []protocol.Workspace
		filters := in.ProjectFilters[pid]
		for _, w := range byProject[pid] {
			if matchesQuickFilters(w, facts[w.ID], filters) {
				rows = append(rows, w)
			}
		}
		// A section its own filters empty still shows, so its header menu can turn them off.
		t := in.tree(rows, all, facts)
		b := built{sec: sec, urgency: 2}
		if len(t.rows) > 0 {
			lead := t.rows[0].ID
			b.lead, b.urgency = t.activity[lead], t.urgency[lead]
		}
		shown := t.rows
		if limit := in.ProjectRecent; limit > 0 {
			active, roots := 0, 0
			for _, w := range t.rows {
				if t.depth[w.ID] == 0 && t.bucket[w.ID] == SidebarBucketActive {
					active++
				}
			}
			// Rows waiting for the user or running stay in view past the cap.
			limit = max(limit, active)
			cut := len(t.rows)
			for i, w := range t.rows {
				if t.depth[w.ID] == 0 {
					roots++
					if roots > limit {
						cut = i
						break
					}
				}
			}
			if cut < len(t.rows) {
				if in.collapsed(SidebarMoreKey(sec.Key)) {
					b.sec.More = len(t.rows) - cut
					shown = t.rows[:cut]
				} else {
					b.sec.Expanded = true
				}
			}
		}
		b.sec.Workspaces, b.sec.Depth, b.sec.Children = shown, t.depth, childrenWithin(t.children, shown)
		b.sec.Buckets = t.buckets(shown)
		secs = append(secs, b)
	}
	// Projects with recent work come first; while active-first sorting is on, those with a workspace waiting or running lead.
	sort.SliceStable(secs, func(i, j int) bool {
		a, b := secs[i], secs[j]
		if (len(a.sec.Workspaces) == 0) != (len(b.sec.Workspaces) == 0) {
			return len(b.sec.Workspaces) == 0
		}
		if in.ActiveFirst && a.urgency != b.urgency {
			return a.urgency < b.urgency
		}
		return a.lead.After(b.lead)
	})
	for _, b := range secs {
		out = append(out, b.sec)
	}

	var empty []protocol.Project
	for _, p := range in.Projects {
		if !listed[p.ID] {
			empty = append(empty, p)
		}
	}
	if len(empty) > 0 {
		sort.SliceStable(empty, func(i, j int) bool { return strings.ToLower(empty[i].Name) < strings.ToLower(empty[j].Name) })
		out = append(out, SidebarSection{Kind: "empty", Key: SidebarEmptyProjectsKey, EmptyProjects: empty})
	}
	return out
}

// sidebarTree is a list of rows ordered as a tree, most recently active first: a top-level row comes with the rows nested under it, and all of them take its time bucket.
type sidebarTree struct {
	rows            []protocol.Workspace
	depth, children map[string]int
	// activity and urgency are each row's, folded with the rows nested under it: the latest activity and the most urgent status.
	activity map[string]time.Time
	urgency  map[string]int
	bucket   map[string]string
}

func (in SidebarInput) tree(list []protocol.Workspace, all map[string]protocol.Workspace, facts map[string]sidebarAgentFacts) sidebarTree {
	listed := make(map[string]protocol.Workspace, len(list))
	for _, w := range list {
		listed[w.ID] = w
	}
	parent := listedParents(list, listed, all)
	t := sidebarTree{activity: map[string]time.Time{}, urgency: map[string]int{}, bucket: map[string]string{}}
	for _, w := range list {
		at := w.UpdatedAt
		if f := facts[w.ID].activity; f.After(at) {
			at = f
		}
		u := in.urgency(w.ID)
		seen := map[string]bool{}
		for id := w.ID; id != "" && !seen[id]; id = parent[id] {
			seen[id] = true
			if at.After(t.activity[id]) {
				t.activity[id] = at
			}
			if cur, ok := t.urgency[id]; !ok || u < cur {
				t.urgency[id] = u
			}
		}
	}
	sorted := append([]protocol.Workspace(nil), list...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i].ID, sorted[j].ID
		if in.ActiveFirst && t.urgency[a] != t.urgency[b] {
			return t.urgency[a] < t.urgency[b]
		}
		return t.activity[a].After(t.activity[b])
	})
	t.rows, t.depth, t.children = NestWorkspaces(sorted, all, func(id string) bool { return in.collapsed(WorkspaceTreeKey(id)) })
	root := ""
	for _, w := range t.rows {
		if t.depth[w.ID] == 0 {
			root = SidebarTimeBucket(t.activity[w.ID], in.Now)
			if in.ActiveFirst && t.urgency[w.ID] < 2 {
				root = SidebarBucketActive
			}
		}
		t.bucket[w.ID] = root
	}
	return t
}

// buckets splits rows, a prefix of the tree's rows, into runs of one time bucket.
func (t sidebarTree) buckets(rows []protocol.Workspace) []SidebarBucket {
	var out []SidebarBucket
	for i, w := range rows {
		b := t.bucket[w.ID]
		if n := len(out); n > 0 && out[n-1].Name == b {
			out[n-1].End = i + 1
			continue
		}
		out = append(out, SidebarBucket{Key: SidebarTimeKey(b), Name: b, Start: i, End: i + 1})
	}
	return out
}

// childrenWithin keeps the nested-workspace counts of the parents among rows.
func childrenWithin(children map[string]int, rows []protocol.Workspace) map[string]int {
	out := map[string]int{}
	for _, w := range rows {
		if n := children[w.ID]; n > 0 {
			out[w.ID] = n
		}
	}
	return out
}

// SidebarScrubberTick is one time bucket on the sidebar's scrubber (Alma): how many rows it holds, the projects they belong to, and the anchor choosing it scrolls to.
type SidebarScrubberTick struct {
	Bucket   string
	Count    int
	Anchor   string
	Projects []SidebarScrubberProject
}

// SidebarScrubberProject is a project's share of a scrubber tick and where its rows of that bucket start.
type SidebarScrubberProject struct {
	ProjectID, Name string
	Count           int
	Anchor          string
}

// SidebarScrubber gathers the time buckets of sections, in list order, for the scrubber: the ungrouped list's time sections, or the buckets inside project sections, merged across projects. Pinned rows have no bucket and are left out.
func SidebarScrubber(sections []SidebarSection) []SidebarScrubberTick {
	var ticks []SidebarScrubberTick
	index := map[string]int{}
	add := func(bucket, anchor, pid, name, projectAnchor string, n int) {
		i, ok := index[bucket]
		if !ok {
			ticks = append(ticks, SidebarScrubberTick{Bucket: bucket, Anchor: anchor})
			i = len(ticks) - 1
			index[bucket] = i
		}
		tk := &ticks[i]
		tk.Count += n
		for j := range tk.Projects {
			if tk.Projects[j].ProjectID == pid {
				tk.Projects[j].Count += n
				return
			}
		}
		tk.Projects = append(tk.Projects, SidebarScrubberProject{ProjectID: pid, Name: name, Count: n, Anchor: projectAnchor})
	}
	for _, sec := range sections {
		switch sec.Kind {
		case "time":
			for _, w := range sec.Workspaces {
				add(sec.Name, sec.Key, w.ProjectID, "", SidebarRowAnchor(w.ID), 1)
			}
		case "project":
			for _, b := range sec.Buckets {
				anchor := SidebarBucketAnchor(sec.Key, b.Key)
				add(b.Name, anchor, sec.ProjectID, sec.Name, anchor, b.End-b.Start)
			}
		}
	}
	// Months sort newest first wherever the projects listed them, after the named buckets.
	rank := func(b string) string {
		switch b {
		case SidebarBucketActive:
			return "0"
		case SidebarBucketToday:
			return "1"
		case SidebarBucketYesterday:
			return "2"
		case SidebarBucketWeek:
			return "3"
		case SidebarBucketMonth:
			return "4"
		case SidebarBucketEarlier:
			return "9"
		}
		return "5"
	}
	sort.SliceStable(ticks, func(i, j int) bool {
		ri, rj := rank(ticks[i].Bucket), rank(ticks[j].Bucket)
		if ri != rj {
			return ri < rj
		}
		return ticks[i].Bucket > ticks[j].Bucket
	})
	for i := range ticks {
		sort.SliceStable(ticks[i].Projects, func(a, b int) bool { return ticks[i].Projects[a].Count > ticks[i].Projects[b].Count })
	}
	return ticks
}

// toggledID returns list with id removed when it is there, appended when it is not.
func toggledID(list []string, id string) []string {
	next := make([]string, 0, len(list)+1)
	found := false
	for _, v := range list {
		if v == id {
			found = true
			continue
		}
		next = append(next, v)
	}
	if !found {
		next = append(next, id)
	}
	return next
}

// QuickFilterOn reports whether the sidebar quick filter is on for the whole list (tracked).
func (sh *ShellUIState) QuickFilterOn(filter string) bool {
	return containsID(sh.QuickFilters.Get(), filter)
}

// ToggleQuickFilter turns a sidebar quick filter on or off for the whole list and remembers it across launches.
func (sh *ShellUIState) ToggleQuickFilter(filter string) {
	_ = sh.QuickFilters.Update(func(list []string) []string { return toggledID(list, filter) })
}

// ProjectQuickFilterOn reports whether the quick filter is on for the project's section (tracked).
func (sh *ShellUIState) ProjectQuickFilterOn(projectID, filter string) bool {
	return containsID(sh.ProjectQuickFilters.Get()[projectID], filter)
}

// ProjectFiltered reports whether any quick filter is on for the project's section (tracked).
func (sh *ShellUIState) ProjectFiltered(projectID string) bool {
	return len(sh.ProjectQuickFilters.Get()[projectID]) > 0
}

// ToggleProjectQuickFilter turns a quick filter on or off for one project's section and remembers it across launches.
func (sh *ShellUIState) ToggleProjectQuickFilter(projectID, filter string) {
	_ = sh.ProjectQuickFilters.Update(func(m map[string][]string) map[string][]string {
		next := make(map[string][]string, len(m)+1)
		for k, v := range m {
			next[k] = v
		}
		if list := toggledID(m[projectID], filter); len(list) > 0 {
			next[projectID] = list
		} else {
			delete(next, projectID)
		}
		return next
	})
}
