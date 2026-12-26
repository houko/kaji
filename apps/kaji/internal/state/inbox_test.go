package state

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func sectionIDs(secs []SidebarSection) map[string][]string {
	out := map[string][]string{}
	for _, sec := range secs {
		ids := []string{}
		for _, w := range sec.Workspaces {
			ids = append(ids, w.ID)
		}
		out[sec.Name] = ids
	}
	return out
}

func TestInboxSessionSection(t *testing.T) {
	cases := []struct {
		name string
		a    protocol.SessionSnapshot
		want string
	}{
		{"question", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q"}}}, InboxNeedsYou},
		{"permission", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}}, InboxNeedsYou},
		{"unread finish", protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished}, InboxNeedsYou},
		{"unread error", protocol.SessionSnapshot{Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError}, InboxNeedsYou},
		{"running", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning}, InboxWorking},
		{"initializing", protocol.SessionSnapshot{Status: protocol.SessionStatusInitializing}, InboxWorking},
		{"read idle", protocol.SessionSnapshot{Status: protocol.SessionStatusIdle}, ""},
		{"archived", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, Archived: true}, ""},
	}
	for _, c := range cases {
		if got := InboxSessionSection(c.a); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestInboxSessions(t *testing.T) {
	t0 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	sessions := []protocol.SessionSnapshot{
		{ID: "old-run", Status: protocol.SessionStatusRunning, UpdatedAt: t0},
		{ID: "ask", Status: protocol.SessionStatusRunning, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q"}}, UpdatedAt: t0},
		{ID: "new-run", Status: protocol.SessionStatusRunning, UpdatedAt: t0.Add(time.Minute)},
		{ID: "read", Status: protocol.SessionStatusIdle, UpdatedAt: t0},
		{ID: "snoozed", WorkspaceID: "ws-later", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, UpdatedAt: t0},
	}
	later := t0.Add(time.Hour)
	needs, working := InboxSessions(sessions, []protocol.Workspace{{ID: "ws-later", SnoozedUntil: &later}}, t0)
	if len(needs) != 1 || needs[0].ID != "ask" {
		t.Fatalf("needs: %+v", needs)
	}
	if len(working) != 2 || working[0].ID != "new-run" || working[1].ID != "old-run" {
		t.Fatalf("working: %+v", working)
	}
}

func TestAutomatedWorkspaces(t *testing.T) {
	sessions := []protocol.SessionSnapshot{
		{ID: "a1", WorkspaceID: "ws-heartbeat"},
		{ID: "a2", WorkspaceID: "ws-pr"},
		{ID: "a3", WorkspaceID: "ws-merged"},
		{ID: "gone", WorkspaceID: "ws-gone", Archived: true},
	}
	schedules := []protocol.Schedule{
		{ID: "s1", TargetSessionID: "a1"},
		{ID: "s2", WorkspaceID: "ws-cron"},
		{ID: "s3", WorkspaceID: "ws-paused", Paused: true},
		{ID: "s4", WorkspaceID: "ws-isolated", Isolation: "worktree"},
		{ID: "s5", WorkspaceID: "ws-finished", Completed: true},
		{ID: "s6", TargetSessionID: "gone"},
	}
	watches := []protocol.ChangeRequestWatch{
		{SessionID: "a2", State: "open"},
		{SessionID: "a3", State: "merged"},
	}
	got := AutomatedWorkspaces(schedules, watches, sessions)
	want := map[string]bool{"ws-heartbeat": true, "ws-cron": true, "ws-pr": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestBuildInbox(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	ptr := func(t time.Time) *time.Time { return &t }
	indefinite := protocol.SnoozeIndefinite
	workspaces := []protocol.Workspace{
		{ID: "finished", Title: "Finished", UpdatedAt: at(-50)},
		{ID: "asking", Title: "Asking", UpdatedAt: at(-60)},
		{ID: "running", Title: "Running", UpdatedAt: at(-10)},
		{ID: "automated", Title: "Heartbeat", UpdatedAt: at(-5)},
		{ID: "read", Title: "Read", UpdatedAt: at(-40)},
		{ID: "snooze-late", Title: "Later", SnoozedUntil: ptr(at(120))},
		{ID: "snooze-forever", Title: "Someday", SnoozedUntil: &indefinite},
		{ID: "snooze-soon", Title: "Soon", SnoozedUntil: ptr(at(30))},
		{ID: "snooze-expired", Title: "Woke", SnoozedUntil: ptr(at(-1)), UpdatedAt: at(-70)},
		{ID: "done-old", Title: "Old", Archived: true, ArchivedAt: ptr(at(-300))},
		{ID: "done-new", Title: "New", Archived: true, ArchivedAt: ptr(at(-3))},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "a-finished", WorkspaceID: "finished", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, UpdatedAt: at(-2), LastAssistantText: "Shipped the release notes"},
		{ID: "a-asking", WorkspaceID: "asking", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}, UpdatedAt: at(-1)},
		{ID: "a-running", WorkspaceID: "running", Status: protocol.SessionStatusRunning, UpdatedAt: at(-10)},
		{ID: "a-read", WorkspaceID: "read", Status: protocol.SessionStatusIdle, UpdatedAt: at(-40)},
		{ID: "a-snoozed", WorkspaceID: "snooze-soon", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished},
	}
	secs := BuildInbox(InboxInput{Workspaces: workspaces, Sessions: sessions, Automated: map[string]bool{"automated": true}, Now: now})
	got := sectionIDs(secs)
	// A workspace no session worked on is a draft, a read one Ready until marked Done.
	want := map[string][]string{
		InboxDrafts:   {"snooze-expired"},
		InboxNeedsYou: {"asking"},
		InboxReady:    {"finished", "read"},
		InboxWorking:  {"automated", "running"},
		InboxSnoozed:  {"snooze-soon", "snooze-late", "snooze-forever"},
		InboxDone:     {"done-new", "done-old"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sections:\n got %v\nwant %v", got, want)
	}
	var keys []string
	for _, sec := range secs {
		keys = append(keys, sec.Name)
	}
	if want := []string{InboxDrafts, InboxNeedsYou, InboxReady, InboxWorking, InboxSnoozed, InboxDone}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("section order %v, want %v", keys, want)
	}

	// The filter searches previews too, and an empty Needs you stays so its all-clear state can show.
	secs = BuildInbox(InboxInput{Workspaces: workspaces, Sessions: sessions, Now: now, Query: "release notes"})
	if got := sectionIDs(secs); !reflect.DeepEqual(got, map[string][]string{InboxNeedsYou: {}, InboxReady: {"finished"}}) {
		t.Fatalf("filtered: %v", got)
	}
	secs = BuildInbox(InboxInput{Workspaces: workspaces[2:4], Sessions: sessions, Automated: map[string]bool{"automated": true}, Now: now})
	if len(secs) != 2 || secs[0].Name != InboxNeedsYou || len(secs[0].Workspaces) != 0 {
		t.Fatalf("empty needs: %+v", secs)
	}
}

// The rows at work keep their places whatever moves their sessions' and workspaces' UpdatedAt, on the sidebar as on Home.
func TestWorkingRowsHoldStill(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	workspaces := []protocol.Workspace{
		{ID: "early", CreatedAt: at(-90), UpdatedAt: at(-30)},
		{ID: "late", CreatedAt: at(-95), UpdatedAt: at(-10)},
		{ID: "draft-old", CreatedAt: at(-80), UpdatedAt: at(-80)},
		{ID: "draft-new", CreatedAt: at(-70), UpdatedAt: at(-70)},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "a-early", WorkspaceID: "early", Status: protocol.SessionStatusRunning, CreatedAt: at(-90), TurnStartedAt: new(at(-30)), UpdatedAt: at(-30)},
		{ID: "a-late", WorkspaceID: "late", Status: protocol.SessionStatusRunning, CreatedAt: at(-95), TurnStartedAt: new(at(-10)), UpdatedAt: at(-10)},
	}
	check := func(when string, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, working ...string) {
		t.Helper()
		got := sectionIDs(BuildInbox(InboxInput{Workspaces: workspaces, Sessions: sessions, Now: now}))
		if !slices.Equal(got[InboxWorking], working) || !slices.Equal(got[InboxDrafts], []string{"draft-new", "draft-old"}) {
			t.Errorf("%s: sidebar shows working %v and drafts %v, want %v", when, got[InboxWorking], got[InboxDrafts], working)
		}
		for _, sec := range HomeSections(RankWorkspaces(workspaces, sessions, now)) {
			if ids := sectionIDs([]SidebarSection{sec})[""]; sec.Key == HomeWorking && !slices.Equal(ids, working) {
				t.Errorf("%s: Home shows %v, want %v", when, ids, working)
			}
		}
	}
	check("at first", workspaces, sessions, "late", "early")

	touched := slices.Clone(sessions)
	touched[0].Title, touched[0].UpdatedAt = "Renamed", at(-1)
	check("a session renamed or read", workspaces, touched, "late", "early")
	child := protocol.SessionSnapshot{ID: "child", ParentSessionID: "a-early", WorkspaceID: "early", Status: protocol.SessionStatusRunning, CreatedAt: at(-2), TurnStartedAt: new(at(-2)), UpdatedAt: at(-1)}
	check("a subagent at work", workspaces, append(slices.Clone(sessions), child), "late", "early")
	renamed := slices.Clone(workspaces)
	renamed[0].UpdatedAt, renamed[2].UpdatedAt = at(-1), at(-1)
	check("a workspace and a draft renamed", renamed, sessions, "late", "early")

	next := slices.Clone(sessions)
	next[0].TurnStartedAt = new(at(-3))
	check("a new turn", workspaces, next, "early", "late")

	// A daemon that does not say when a turn started leaves the sessions' creation, and equal times the IDs.
	unknown := slices.Clone(sessions)
	unknown[0].TurnStartedAt, unknown[1].TurnStartedAt = nil, nil
	check("no turn start", workspaces, unknown, "early", "late")
	unknown[1].CreatedAt = unknown[0].CreatedAt
	for _, list := range [][]protocol.Workspace{workspaces, {workspaces[1], workspaces[0], workspaces[3], workspaces[2]}} {
		check("equal times", list, unknown, "early", "late")
	}
}

func TestFreezeInboxLayout(t *testing.T) {
	ws := func(ids ...string) []protocol.Workspace {
		out := make([]protocol.Workspace, 0, len(ids))
		for _, id := range ids {
			out = append(out, protocol.Workspace{ID: id, Title: id})
		}
		return out
	}
	sec := func(name string, ids ...string) SidebarSection {
		return SidebarSection{Kind: "inbox", Key: "inbox:" + name, Name: name, Workspaces: ws(ids...)}
	}
	frozen := []SidebarSection{sec(InboxNeedsYou, "a", "b", "c"), sec(InboxWorking, "d"), sec(InboxDone, "x")}
	// a finished being read (stays put), b was marked Done (moves now), c started running (held), d finished (held), e is new (waits).
	fresh := []SidebarSection{sec(InboxNeedsYou, "d", "e", "a"), sec(InboxWorking, "c"), sec(InboxDone, "b", "x")}
	got := sectionIDs(FreezeInboxLayout(fresh, frozen))
	want := map[string][]string{
		InboxNeedsYou: {"a", "c"},
		InboxWorking:  {"d"},
		InboxDone:     {"b", "x"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("frozen layout:\n got %v\nwant %v", got, want)
	}
	// A snooze applies at once too, even into a section the frozen layout did not have.
	fresh = []SidebarSection{sec(InboxNeedsYou, "b", "c"), sec(InboxWorking, "d"), sec(InboxSnoozed, "a"), sec(InboxDone, "x")}
	got = sectionIDs(FreezeInboxLayout(fresh, frozen))
	want = map[string][]string{
		InboxNeedsYou: {"b", "c"},
		InboxWorking:  {"d"},
		InboxSnoozed:  {"a"},
		InboxDone:     {"x"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("snoozed while frozen:\n got %v\nwant %v", got, want)
	}
}

func TestNextAfterDoneAndNextAttention(t *testing.T) {
	needs := []string{"a", "b", "c"}
	for cur, want := range map[string]string{"a": "b", "b": "c", "c": "b", "z": ""} {
		if got := NextAfterDone(needs, cur); got != want {
			t.Errorf("NextAfterDone(%s) = %q, want %q", cur, got, want)
		}
	}
	if got := NextAfterDone([]string{"a"}, "a"); got != "" {
		t.Errorf("last row: %q", got)
	}
	for cur, want := range map[string]string{"a": "b", "c": "a", "": "a", "elsewhere": "a"} {
		if got := NextAttention(needs, cur); got != want {
			t.Errorf("NextAttention(%s) = %q, want %q", cur, got, want)
		}
	}
	if got := NextAttention(nil, "a"); got != "" {
		t.Errorf("empty: %q", got)
	}
}

func TestSnoozePresets(t *testing.T) {
	ids := func(ps []SnoozePreset) []string {
		out := []string{}
		for _, p := range ps {
			out = append(out, p.ID)
		}
		return out
	}
	until := func(ps []SnoozePreset, id string) time.Time {
		for _, p := range ps {
			if p.ID == id {
				return p.Until
			}
		}
		t.Fatalf("no preset %s", id)
		return time.Time{}
	}
	loc := time.FixedZone("JST", 9*3600)
	wed := time.Date(2026, 12, 2, 10, 15, 0, 0, loc)
	ps := SnoozePresets(wed)
	if got := ids(ps); !reflect.DeepEqual(got, []string{SnoozeOneHour, SnoozeThreeHours, SnoozeTonight, SnoozeTomorrow, SnoozeNextWeek}) {
		t.Fatalf("presets: %v", got)
	}
	if !until(ps, SnoozeOneHour).Equal(wed.Add(time.Hour)) || !until(ps, SnoozeThreeHours).Equal(wed.Add(3*time.Hour)) {
		t.Fatalf("durations: %+v", ps)
	}
	if want := time.Date(2026, 12, 2, 18, 0, 0, 0, loc); !until(ps, SnoozeTonight).Equal(want) {
		t.Fatalf("tonight: %v", until(ps, SnoozeTonight))
	}
	if want := time.Date(2026, 12, 3, 9, 0, 0, 0, loc); !until(ps, SnoozeTomorrow).Equal(want) {
		t.Fatalf("tomorrow: %v", until(ps, SnoozeTomorrow))
	}
	if want := time.Date(2026, 12, 7, 9, 0, 0, 0, loc); !until(ps, SnoozeNextWeek).Equal(want) {
		t.Fatalf("next week: %v", until(ps, SnoozeNextWeek))
	}

	// Tonight is left out once 18:00 has passed.
	if got := ids(SnoozePresets(time.Date(2026, 12, 2, 18, 0, 0, 0, loc))); slices.Contains(got, SnoozeTonight) {
		t.Fatalf("tonight after 18:00: %v", got)
	}
	// Next week is always the following Monday: tomorrow from a Sunday, a week ahead from a Monday.
	if got := until(SnoozePresets(time.Date(2026, 12, 6, 20, 0, 0, 0, loc)), SnoozeNextWeek); !got.Equal(time.Date(2026, 12, 7, 9, 0, 0, 0, loc)) {
		t.Fatalf("from Sunday: %v", got)
	}
	if got := until(SnoozePresets(time.Date(2026, 12, 7, 8, 0, 0, 0, loc)), SnoozeNextWeek); !got.Equal(time.Date(2026, 12, 14, 9, 0, 0, 0, loc)) {
		t.Fatalf("from Monday: %v", got)
	}

	// Calendar presets keep their clock time across a daylight saving change.
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tz database")
	}
	sat := time.Date(2026, 3, 7, 22, 0, 0, 0, ny)
	if got := until(SnoozePresets(sat), SnoozeTomorrow); got.Hour() != 9 || got.Day() != 8 {
		t.Fatalf("tomorrow across DST: %v", got)
	}
}

func TestValidCustomSnoozeAndWakeKind(t *testing.T) {
	now := time.Date(2026, 12, 3, 23, 30, 0, 0, time.UTC)
	if ValidCustomSnooze(now, now) || ValidCustomSnooze(now.Add(-time.Minute), now) || ValidCustomSnooze(now.Add(367*24*time.Hour), now) {
		t.Fatal("past, present and over a year ahead must be rejected")
	}
	if !ValidCustomSnooze(now.Add(time.Minute), now) || !ValidCustomSnooze(now.Add(365*24*time.Hour), now) {
		t.Fatal("future times within a year must be accepted")
	}
	cases := map[time.Time]string{
		now.Add(20 * time.Minute): WakeToday,
		now.Add(time.Hour):        WakeTomorrow,
		now.Add(30 * time.Hour):   WakeLater,
	}
	for at, want := range cases {
		if got := SnoozeWakeKind(at, now); got != want {
			t.Errorf("SnoozeWakeKind(%v) = %s, want %s", at, got, want)
		}
	}
}
