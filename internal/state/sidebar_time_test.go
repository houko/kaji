package state

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

func TestSidebarTimeBucket(t *testing.T) {
	tokyo := time.FixedZone("JST", 9*3600)
	now := time.Date(2026, 3, 1, 0, 30, 0, 0, tokyo)
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"just after midnight", time.Date(2026, 3, 1, 0, 0, 0, 0, tokyo), SidebarBucketToday},
		{"later today", now.Add(time.Hour), SidebarBucketToday},
		{"a second before midnight", time.Date(2026, 2, 28, 23, 59, 59, 0, tokyo), SidebarBucketYesterday},
		// The same instant in UTC is still yesterday in local time.
		{"utc instant", time.Date(2026, 2, 28, 14, 59, 59, 0, time.UTC), SidebarBucketYesterday},
		{"start of yesterday", time.Date(2026, 2, 28, 0, 0, 0, 0, tokyo), SidebarBucketYesterday},
		{"two days ago", time.Date(2026, 2, 27, 23, 0, 0, 0, tokyo), SidebarBucketWeek},
		{"seven days ago", time.Date(2026, 2, 22, 0, 0, 0, 0, tokyo), SidebarBucketWeek},
		{"eight days ago", time.Date(2026, 2, 21, 23, 59, 0, 0, tokyo), SidebarBucketMonth},
		// February has 28 days, so 30 days back crosses into January.
		{"thirty days ago", time.Date(2026, 1, 30, 0, 0, 0, 0, tokyo), SidebarBucketMonth},
		{"thirty-one days ago", time.Date(2026, 1, 29, 23, 0, 0, 0, tokyo), "2026-01"},
		{"last year", time.Date(2025, 12, 31, 23, 0, 0, 0, tokyo), "2025-12"},
		{"no activity", time.Time{}, SidebarBucketEarlier},
	}
	for _, c := range cases {
		if got := SidebarTimeBucket(c.at, now); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// Month ends: on March 31 the previous 30 days reach back to March 1, so the end of February is a month bucket.
	endOfMonth := time.Date(2026, 3, 31, 12, 0, 0, 0, tokyo)
	if got := SidebarTimeBucket(time.Date(2026, 3, 1, 0, 0, 0, 0, tokyo), endOfMonth); got != SidebarBucketMonth {
		t.Errorf("March 1 seen from March 31: %q", got)
	}
	if got := SidebarTimeBucket(time.Date(2026, 2, 28, 23, 0, 0, 0, tokyo), endOfMonth); got != "2026-02" {
		t.Errorf("February 28 seen from March 31: %q", got)
	}
}

// sidebarFixture is a clock and workspaces at known ages for BuildSidebar.
type sidebarFixture struct {
	now time.Time
	ws  []protocol.Workspace
}

func newSidebarFixture() *sidebarFixture {
	return &sidebarFixture{now: time.Date(2026, 3, 15, 15, 0, 0, 0, time.Local)}
}

// add appends a workspace last active daysAgo days (and a few minutes, by order) before now.
func (f *sidebarFixture) add(id, project string, daysAgo int, mods ...func(*protocol.Workspace)) {
	w := protocol.Workspace{ID: id, ProjectID: project, Title: id, TitleSource: protocol.TitleSourceUser, UpdatedAt: f.now.AddDate(0, 0, -daysAgo).Add(-time.Duration(len(f.ws)) * time.Minute)}
	for _, m := range mods {
		m(&w)
	}
	f.ws = append(f.ws, w)
}

func (f *sidebarFixture) input(mode string) SidebarInput {
	return SidebarInput{Workspaces: f.ws, Mode: mode, Now: f.now, ProjectRecent: SidebarProjectRecentDefault}
}

func sectionKeys(secs []SidebarSection) []string {
	keys := make([]string, len(secs))
	for i, s := range secs {
		keys[i] = s.Key
	}
	return keys
}

func TestBuildSidebarTimeSections(t *testing.T) {
	f := newSidebarFixture()
	f.add("old", "p", 70)
	f.add("today", "p", 0)
	f.add("pin", "p", 200, func(w *protocol.Workspace) { w.Pinned = true })
	f.add("week", "p", 3)
	f.add("yesterday", "p", 1)
	f.add("month", "p", 20)
	f.add("child", "p", 0, func(w *protocol.Workspace) { w.ParentWorkspaceID = "old" })
	secs := BuildSidebar(f.input(SidebarGroupNone))
	want := []string{"pinned", "time:today", "time:yesterday", "time:week", "time:month"}
	// The old workspace leads its nested child, which was active today, so the pair sits under Today.
	if got := sectionKeys(secs); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	if got := lineageIDs(secs[1].Workspaces); !slices.Equal(got, []string{"today", "old", "child"}) {
		t.Fatalf("today rows %v", got)
	}
	if secs[1].Depth["child"] != 1 || secs[1].Children["old"] != 1 {
		t.Fatalf("today nesting depth %v children %v", secs[1].Depth, secs[1].Children)
	}

	// Without the child, the old workspace falls into its month.
	f.ws = slices.DeleteFunc(f.ws, func(w protocol.Workspace) bool { return w.ID == "child" })
	secs = BuildSidebar(f.input(SidebarGroupNone))
	if last := secs[len(secs)-1]; last.Key != SidebarTimeKey(f.now.AddDate(0, 0, -70).Format(SidebarMonthLayout)) {
		t.Fatalf("last section %q", last.Key)
	}

	// Active-first sorting lifts running and waiting rows into a leading Active bucket.
	in := f.input(SidebarGroupNone)
	in.ActiveFirst = true
	in.Status = func(id string) string {
		if id == "month" {
			return "running"
		}
		return "idle"
	}
	secs = BuildSidebar(in)
	if secs[1].Key != SidebarTimeKey(SidebarBucketActive) || lineageIDs(secs[1].Workspaces)[0] != "month" {
		t.Fatalf("active bucket %v %v", secs[1].Key, lineageIDs(secs[1].Workspaces))
	}
}

func TestBuildSidebarProjectCap(t *testing.T) {
	f := newSidebarFixture()
	for i := range 7 {
		f.add(string(rune('a'+i)), "p", i)
	}
	// The lead's two workers count under it, not against the cap.
	f.add("a-w1", "p", 9, func(w *protocol.Workspace) { w.ParentWorkspaceID = "a" })
	f.add("a-w2", "p", 9, func(w *protocol.Workspace) { w.ParentWorkspaceID = "a" })
	collapsed := map[string]bool{}
	in := f.input(SidebarGroupProject)
	in.ProjectRecent = 3
	in.Collapsed = func(key string) bool {
		if v, ok := collapsed[key]; ok {
			return v
		}
		return sidebarCollapsedByDefault(key)
	}
	sec := BuildSidebar(in)[0]
	if got := lineageIDs(sec.Workspaces); !slices.Equal(got, []string{"a", "a-w1", "a-w2", "b", "c"}) {
		t.Fatalf("capped rows %v", got)
	}
	if sec.More != 4 || sec.Expanded {
		t.Fatalf("more %d expanded %v", sec.More, sec.Expanded)
	}
	if len(sec.Buckets) != 3 || sec.Buckets[0].Name != SidebarBucketToday || sec.Buckets[0].End != 3 || sec.Buckets[2].Name != SidebarBucketWeek {
		t.Fatalf("buckets %+v", sec.Buckets)
	}

	// Show all expands the section, and says so to offer Show less.
	collapsed[SidebarMoreKey(sec.Key)] = false
	sec = BuildSidebar(in)[0]
	if len(sec.Workspaces) != 9 || sec.More != 0 || !sec.Expanded {
		t.Fatalf("expanded rows %d more %d expanded %v", len(sec.Workspaces), sec.More, sec.Expanded)
	}
	if b := sec.Buckets[len(sec.Buckets)-1]; b.End != 9 || b.Name != SidebarBucketWeek {
		t.Fatalf("expanded buckets %+v", sec.Buckets)
	}

	// 0 shows every row.
	in.ProjectRecent = 0
	collapsed = map[string]bool{}
	if sec := BuildSidebar(in)[0]; len(sec.Workspaces) != 9 || sec.Expanded {
		t.Fatalf("uncapped rows %d expanded %v", len(sec.Workspaces), sec.Expanded)
	}
}

func TestBuildSidebarEmptyProjects(t *testing.T) {
	f := newSidebarFixture()
	f.add("w1", "busy", 0)
	f.add("w2", "filtered", 2, func(w *protocol.Workspace) { w.Title = "release notes" })
	in := f.input(SidebarGroupProject)
	in.Projects = []protocol.Project{{ID: "busy", Name: "Busy"}, {ID: "idle", Name: "zeta"}, {ID: "filtered", Name: "Alpha"}, {ID: "pinned-only", Name: "Pins"}}
	f.add("pin", "pinned-only", 0, func(w *protocol.Workspace) { w.Pinned = true })
	in.Workspaces = f.ws
	in.Query = "w1"
	secs := BuildSidebar(in)
	last := secs[len(secs)-1]
	if last.Kind != "empty" || last.Key != SidebarEmptyProjectsKey {
		t.Fatalf("last section %+v", last)
	}
	var names []string
	for _, p := range last.EmptyProjects {
		names = append(names, p.Name)
	}
	// The filter hides the pin too, so its project folds as well.
	if !slices.Equal(names, []string{"Alpha", "Pins", "zeta"}) {
		t.Fatalf("empty projects %v", names)
	}
	in.Query = ""
	secs = BuildSidebar(in)
	if got := sectionKeys(secs); !slices.Equal(got, []string{"pinned", "project:busy", "project:filtered", SidebarEmptyProjectsKey}) {
		t.Fatalf("sections %v", got)
	}
	if names := secs[3].EmptyProjects; len(names) != 1 || names[0].ID != "idle" {
		t.Fatalf("a project with only a pinned row is not empty: %+v", names)
	}
}

func TestBuildSidebarQuickFilters(t *testing.T) {
	f := newSidebarFixture()
	f.add("asking", "p", 0, func(w *protocol.Workspace) { w.TitleSource = protocol.TitleSourceAuto })
	f.add("finished", "p", 0, func(w *protocol.Workspace) { w.TitleSource = protocol.TitleSourceAuto })
	f.add("failed", "q", 0)
	f.add("quiet", "q", 0, func(w *protocol.Workspace) { w.TitleSource = protocol.TitleSourceAuto })
	f.add("read", "q", 0)
	agents := []protocol.AgentSnapshot{
		{ID: "a1", WorkspaceID: "asking", Status: protocol.AgentStatusRunning, AttentionRequired: true, AttentionReason: "permission:Bash"},
		{ID: "a2", WorkspaceID: "asking", Status: protocol.AgentStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished},
		{ID: "a3", WorkspaceID: "finished", Status: protocol.AgentStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished},
		{ID: "a4", WorkspaceID: "failed", Status: protocol.AgentStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError},
		{ID: "a5", WorkspaceID: "read", Status: protocol.AgentStatusIdle},
		{ID: "a6", WorkspaceID: "quiet", Status: protocol.AgentStatusRunning, PendingQuestions: []protocol.AgentQuestionRequest{{ID: "q"}}, Archived: true},
	}
	rows := func(in SidebarInput) []string {
		var ids []string
		for _, sec := range BuildSidebar(in) {
			ids = append(ids, lineageIDs(sec.Workspaces)...)
		}
		slices.Sort(ids)
		return ids
	}
	cases := []struct {
		filters []string
		want    []string
	}{
		{[]string{SidebarFilterWaiting}, []string{"asking"}},
		{[]string{SidebarFilterUnread}, []string{"asking", "failed", "finished"}},
		{[]string{SidebarFilterNotRenamed}, []string{"asking", "finished", "quiet"}},
		{[]string{SidebarFilterUnread, SidebarFilterNotRenamed}, []string{"asking", "finished"}},
		{[]string{SidebarFilterWaiting, SidebarFilterUnread, SidebarFilterNotRenamed}, []string{"asking"}},
		{nil, []string{"asking", "failed", "finished", "quiet", "read"}},
	}
	for _, c := range cases {
		in := f.input(SidebarGroupNone)
		in.Agents = agents
		in.QuickFilters = c.filters
		if got := rows(in); !slices.Equal(got, c.want) {
			t.Errorf("filters %v: got %v, want %v", c.filters, got, c.want)
		}
	}

	// A project's own filters narrow only its section, which stays to keep its menu in reach.
	in := f.input(SidebarGroupProject)
	in.Agents = agents
	in.ProjectFilters = map[string][]string{"q": {SidebarFilterWaiting}}
	secs := BuildSidebar(in)
	if got := sectionKeys(secs); !slices.Equal(got, []string{"project:p", "project:q"}) {
		t.Fatalf("sections %v", got)
	}
	if len(secs[0].Workspaces) != 2 || len(secs[1].Workspaces) != 0 {
		t.Fatalf("project-filtered rows %v / %v", lineageIDs(secs[0].Workspaces), lineageIDs(secs[1].Workspaces))
	}
}

func TestNestWorkspacesNearestListedAncestor(t *testing.T) {
	all := map[string]protocol.Workspace{
		"lead":     {ID: "lead"},
		"archived": {ID: "archived", ParentWorkspaceID: "lead", Archived: true},
		"hidden":   {ID: "hidden", ParentWorkspaceID: "archived"},
		"worker":   {ID: "worker", ParentWorkspaceID: "hidden"},
		"stray":    {ID: "stray", ParentWorkspaceID: "gone"},
		"loop-a":   {ID: "loop-a", ParentWorkspaceID: "loop-b"},
		"loop-b":   {ID: "loop-b", ParentWorkspaceID: "loop-a"},
		"looped":   {ID: "looped", ParentWorkspaceID: "loop-a"},
	}
	// The worker's parent is filtered out and its grandparent archived: it nests under the lead, one level down.
	list := []protocol.Workspace{all["worker"], all["lead"], all["stray"], all["looped"]}
	rows, depth, children := NestWorkspaces(list, all, nil)
	if got := lineageIDs(rows); !slices.Equal(got, []string{"lead", "worker", "stray", "looped"}) {
		t.Fatalf("rows %v", got)
	}
	if depth["worker"] != 1 || children["lead"] != 1 || depth["stray"] != 0 || depth["looped"] != 0 {
		t.Fatalf("depth %v children %v", depth, children)
	}
	// Without the full map only listed parents count, as before.
	if _, depth, _ := NestWorkspaces(list, nil, nil); depth["worker"] != 0 {
		t.Fatalf("worker nested without the full map: %v", depth)
	}
	// Collapsing the lead hides the worker that moved up under it.
	if rows, _, _ := NestWorkspaces(list, all, func(id string) bool { return id == "lead" }); slices.Contains(lineageIDs(rows), "worker") {
		t.Fatalf("collapsed rows %v", lineageIDs(rows))
	}
}

func TestSidebarScrubber(t *testing.T) {
	f := newSidebarFixture()
	f.add("a1", "alpha", 0)
	f.add("b1", "beta", 0)
	f.add("b2", "beta", 0)
	f.add("a2", "alpha", 1)
	f.add("b3", "beta", 45)
	in := f.input(SidebarGroupProject)
	in.Projects = []protocol.Project{{ID: "alpha", Name: "Alpha"}, {ID: "beta", Name: "Beta"}}
	ticks := SidebarScrubber(BuildSidebar(in))
	month := f.now.AddDate(0, 0, -45).Format(SidebarMonthLayout)
	if len(ticks) != 3 || ticks[0].Bucket != SidebarBucketToday || ticks[1].Bucket != SidebarBucketYesterday || ticks[2].Bucket != month {
		t.Fatalf("ticks %+v", ticks)
	}
	today := ticks[0]
	if today.Count != 3 || len(today.Projects) != 2 || today.Projects[0].ProjectID != "beta" || today.Projects[0].Count != 2 {
		t.Fatalf("today %+v", today)
	}
	if today.Anchor != SidebarBucketAnchor("project:alpha", SidebarTimeKey(SidebarBucketToday)) || today.Projects[0].Anchor != SidebarBucketAnchor("project:beta", SidebarTimeKey(SidebarBucketToday)) {
		t.Fatalf("anchors %q %q", today.Anchor, today.Projects[0].Anchor)
	}

	// The ungrouped list anchors a tick on its section and a project on its first row there.
	ticks = SidebarScrubber(BuildSidebar(f.input(SidebarGroupNone)))
	if ticks[0].Anchor != SidebarTimeKey(SidebarBucketToday) || ticks[0].Projects[0].Anchor != SidebarRowAnchor("b1") {
		t.Fatalf("ungrouped anchors %+v", ticks[0])
	}
}
