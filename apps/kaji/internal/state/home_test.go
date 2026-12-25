package state

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioLauncher(t *testing.T) {
	for _, saved := range []string{"", "projects", "home", "settings", "plugins"} {
		nav, open := (BootOptions{LaunchStudio: true}).landing(saved)
		if nav != NavStudio || open != nil {
			t.Fatalf("launch from %q opened %q", saved, nav)
		}
	}
	if nav, _ := (BootOptions{}).landing("projects"); nav != NavProjects {
		t.Fatal("ordinary launch lost its saved destination")
	}
}

func TestLandingNav(t *testing.T) {
	for saved, want := range map[string]NavSection{
		"":            NavHome,
		"home":        NavHome,
		"bots":        NavHome,
		"workspace":   NavHome,
		"gone":        NavHome,
		"fleet":       NavFleet,
		"settings":    NavSettings,
		"projects":    NavProjects,
		"automations": NavAutomations,
		"schedules":   NavAutomations,
		"sessions":    NavHome,
		"usage":       NavHome,
		"plugins":     NavSettings,
	} {
		if got, _ := LandingNav(saved); got != want {
			t.Errorf("LandingNav(%q) = %q, want %q", saved, got, want)
		}
	}
}

func TestMigrateActiveNav(t *testing.T) {
	type opened struct {
		tab           string
		importSession bool
		usage         bool
		settings      string
	}
	for _, tc := range []struct {
		raw  string
		nav  NavSection
		open *opened
	}{
		{"home", NavHome, nil},
		{"workspace", NavWorkspace, nil},
		{"fleet", NavFleet, nil},
		{"bots", NavHome, nil},
		{"projects", NavProjects, nil},
		{"sessions", NavWorkspace, &opened{tab: AutomationsSchedules, importSession: true, settings: SettingsGeneral}},
		{"schedules", NavAutomations, &opened{tab: AutomationsSchedules, settings: SettingsGeneral}},
		{"workflows", NavAutomations, &opened{tab: AutomationsWorkflows, settings: SettingsGeneral}},
		{"usage", "", &opened{tab: AutomationsSchedules, usage: true, settings: SettingsGeneral}},
		{"plugins", NavSettings, &opened{tab: AutomationsSchedules, settings: SettingsPlugins}},
		{"settings", NavSettings, nil},
		{"automations", NavAutomations, nil},
		{"", NavHome, nil},
		{"gone", NavHome, nil},
	} {
		nav, open := MigrateActiveNav(tc.raw)
		if nav != tc.nav {
			t.Errorf("MigrateActiveNav(%q) = %q, want %q", tc.raw, nav, tc.nav)
		}
		if (open != nil) != (tc.open != nil) {
			t.Errorf("MigrateActiveNav(%q) opens something: %v, want %v", tc.raw, open != nil, tc.open != nil)
			continue
		}
		if open == nil {
			continue
		}
		cx := core.NewRoot(core.RootOptions{})
		s := &AppState{AutomationsTab: core.NewSignal(cx, AutomationsSchedules), ImportSessionOpen: core.NewSignal(cx, false), UsageOpen: core.NewSignal(cx, false), SettingsSection: core.NewSignal(cx, SettingsGeneral)}
		open(s)
		got := opened{tab: s.AutomationsTab.GetUntracked(), importSession: s.ImportSessionOpen.GetUntracked(), usage: s.UsageOpen.GetUntracked(), settings: s.SettingsSection.GetUntracked()}
		if got != *tc.open {
			t.Errorf("MigrateActiveNav(%q) opens %+v, want %+v", tc.raw, got, *tc.open)
		}
	}
}

func TestFilterHomeSections(t *testing.T) {
	sections := []SidebarSection{{Kind: "home", Key: HomeNeedsYou}, {Kind: "home", Key: HomeWorking, Workspaces: []protocol.Workspace{{ID: "w1"}}}}
	if got, toggled := FilterHomeSections(sections, []string{"x"}, ""); !reflect.DeepEqual(got, sections) || !reflect.DeepEqual(toggled, []string{"x"}) {
		t.Fatalf("no filter changes nothing: %v %v", got, toggled)
	}
	got, toggled := FilterHomeSections(sections, nil, HomeWorking)
	if len(got) != 1 || got[0].Key != HomeWorking || len(got[0].Workspaces) != 1 {
		t.Fatalf("the filter keeps its section alone: %v", got)
	}
	if HomeSectionCollapsed(HomeWorking, toggled) {
		t.Fatalf("a filtered section shows open, even one collapsed by default: %v", toggled)
	}
	got, toggled = FilterHomeSections(sections, []string{HomeReady}, HomeReady)
	if len(got) != 1 || got[0].Key != HomeReady || len(got[0].Workspaces) != 0 {
		t.Fatalf("a filtered section without rows still shows: %v", got)
	}
	if HomeSectionCollapsed(HomeReady, toggled) {
		t.Fatalf("a filtered section the user collapsed shows open: %v", toggled)
	}
}

func TestMigrateShortcutOverrides(t *testing.T) {
	got, changed := migrateShortcutOverrides(map[string]string{"nav.bots": "mod+9", "theme.cycle": ""})
	if !changed || !reflect.DeepEqual(got, map[string]string{"nav.home": "mod+9", "theme.cycle": ""}) {
		t.Fatalf("a nav.bots key moves to nav.home: %v %v", got, changed)
	}
	got, changed = migrateShortcutOverrides(map[string]string{"nav.bots": "mod+9", "nav.home": "mod+7"})
	if !changed || !reflect.DeepEqual(got, map[string]string{"nav.home": "mod+7"}) {
		t.Fatalf("a nav.home key of its own wins over the old one: %v %v", got, changed)
	}
	cur := map[string]string{"theme.cycle": "mod+t"}
	if got, changed = migrateShortcutOverrides(cur); changed || !reflect.DeepEqual(got, cur) {
		t.Fatalf("overrides without renamed IDs stay: %v %v", got, changed)
	}
}

// homeFixture is a host with a workspace in each of Home's sections, an archived one and a read idle one; "asking" has two sessions waiting on the user.
func homeFixture(now time.Time) ([]protocol.Workspace, []protocol.SessionSnapshot) {
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	soon, later := at(30), at(90)
	workspaces := []protocol.Workspace{
		{ID: "idle", UpdatedAt: at(-90)},
		{ID: "ready"},
		{ID: "running"},
		{ID: "snoozed-late", SnoozedUntil: &later},
		{ID: "snoozed-soon", SnoozedUntil: &soon},
		{ID: "failed"},
		{ID: "asking"},
		{ID: "archived", Archived: true},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "a-ready", WorkspaceID: "ready", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, AttentionTimestamp: new(at(-10)), UpdatedAt: at(-10)},
		{ID: "a-running", WorkspaceID: "running", Status: protocol.SessionStatusRunning, UpdatedAt: at(-3)},
		{ID: "a-failed", WorkspaceID: "failed", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UpdatedAt: at(-2)},
		{ID: "a-ask", WorkspaceID: "asking", Status: protocol.SessionStatusRunning, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q", SessionID: "a-ask", Kind: "question", CreatedAt: at(-4)}}, UpdatedAt: at(-1)},
		{ID: "a-perm", WorkspaceID: "asking", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p", SessionID: "a-perm", CreatedAt: at(-6)}}, UpdatedAt: at(-1)},
		{ID: "a-snoozed", WorkspaceID: "snoozed-late", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, UpdatedAt: at(-50)},
		{ID: "a-archived", WorkspaceID: "archived", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, UpdatedAt: at(-5)},
	}
	return workspaces, sessions
}

func TestHomeSections(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	workspaces, sessions := homeFixture(now)
	got := map[string][]string{}
	var order []string
	for _, sec := range HomeSections(RankWorkspaces(workspaces, sessions, now)) {
		order = append(order, sec.Key)
		for _, w := range sec.Workspaces {
			got[sec.Key] = append(got[sec.Key], w.ID)
		}
	}
	if !reflect.DeepEqual(order, HomeSectionOrder) {
		t.Fatalf("sections %v, want %v", order, HomeSectionOrder)
	}
	want := map[string][]string{
		HomeNeedsYou: {"asking"},
		HomeFailed:   {"failed"},
		HomeReady:    {"ready"},
		HomeWorking:  {"running"},
		HomeSnoozed:  {"snoozed-late", "snoozed-soon"},
	}
	for key, ids := range want {
		slices.Sort(got[key])
		if !reflect.DeepEqual(got[key], ids) {
			t.Errorf("section %s: got %v, want %v", key, got[key], ids)
		}
	}

	// Without anything to show, only Needs you stays.
	quiet := HomeSections(RankWorkspaces([]protocol.Workspace{{ID: "idle"}}, nil, now))
	if len(quiet) != 1 || quiet[0].Key != HomeNeedsYou || len(quiet[0].Workspaces) != 0 {
		t.Fatalf("an idle host shows %+v", quiet)
	}
}

func TestHomeView(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	workspaces, sessions := homeFixture(now)
	ranking := RankWorkspaces(workspaces, sessions, now)
	sections := HomeSections(ranking)
	keys := func(view []HomeSectionView) map[string][]string {
		out := map[string][]string{}
		for _, v := range view {
			for _, r := range v.Rows {
				out[v.Key] = append(out[v.Key], r.Key)
			}
		}
		return out
	}

	view := HomeView(sections, ranking, sessions, nil, nil)
	rows := keys(view)
	if len(rows[HomeWorking]) != 0 || len(rows[HomeSnoozed]) != 0 {
		t.Fatalf("Working and Snoozed start collapsed: %v", rows)
	}
	for _, v := range view {
		if v.Key == HomeSnoozed && (v.Count != 2 || v.NextWake == nil || !v.NextWake.Equal(now.Add(30*time.Minute))) {
			t.Fatalf("collapsed Snoozed counts its rows and its first wake: %+v", v)
		}
	}
	asking := view[0].Rows[0]
	if !asking.HasCard || asking.Card.Kind != SlotPermission || asking.Session.ID != "a-perm" || len(asking.Subs) != 1 || asking.Subs[0].Session.ID != "a-ask" {
		t.Fatalf("the Needs you row shows its most urgent card and one sub card per other session: %+v", asking)
	}

	expanded := keys(HomeView(sections, ranking, sessions, nil, []string{HomeWorking, "asking", HomeReady}))
	if !reflect.DeepEqual(expanded[HomeNeedsYou], []string{"asking", homeSubKey("asking", "a-ask")}) {
		t.Fatalf("an expanded row shows its sub-rows: %v", expanded[HomeNeedsYou])
	}
	if !reflect.DeepEqual(expanded[HomeWorking], []string{"running"}) || len(expanded[HomeReady]) != 0 {
		t.Fatalf("toggling opens a collapsed section and collapses an open one: %v", expanded)
	}
}
