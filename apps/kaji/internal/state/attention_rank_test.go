package state

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSessionAttention(t *testing.T) {
	reset := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		a    protocol.SessionSnapshot
		want AttentionKind
	}{
		{"permission request", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}}, AttentionPermission},
		{"permission reason before its request loads", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, AttentionRequired: true, AttentionReason: "permission:Bash"}, AttentionPermission},
		{"permission beside a question", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q"}}}, AttentionPermission},
		{"question", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q"}}}, AttentionQuestion},
		{"plan by reason", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, AttentionRequired: true, AttentionReason: "question:plan"}, AttentionQuestion},
		{"unread error", protocol.SessionSnapshot{Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError}, AttentionFailed},
		{"usage limit without a reset", protocol.SessionSnapshot{Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UsageLimit: &protocol.SessionUsageLimit{RunID: "r"}}, AttentionFailed},
		{"usage limit waiting for its reset", protocol.SessionSnapshot{Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UsageLimit: &protocol.SessionUsageLimit{RunID: "r", ResetAt: &reset, AutoResume: true}}, AttentionUsageLimited},
		{"unread finish", protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished}, AttentionReady},
		{"running", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning}, AttentionWorking},
		{"initializing", protocol.SessionSnapshot{Status: protocol.SessionStatusInitializing}, AttentionWorking},
		{"waiting for other sessions", protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, WaitingOn: &protocol.SessionWaitingOn{SessionIDs: []string{"a"}}}, AttentionWorking},
		{"waiting over an unread finish", protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, WaitingOn: &protocol.SessionWaitingOn{Lock: "build"}}, AttentionWorking},
		{"subagent after the turn", protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "s", Status: protocol.ProviderSubagentRunning}}}, AttentionWorking},
		{"dismissed subagent", protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "s", Status: protocol.ProviderSubagentRunning, Dismissed: true}}}, AttentionIdle},
		{"read idle", protocol.SessionSnapshot{Status: protocol.SessionStatusIdle}, AttentionIdle},
		{"read error", protocol.SessionSnapshot{Status: protocol.SessionStatusError}, AttentionIdle},
		{"archived", protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, Archived: true, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}}, AttentionIdle},
	}
	for _, c := range cases {
		if got := SessionAttention(c.a); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
		// The state bucket classifies the same session for other parts of the app and must agree.
		buckets := map[AttentionKind]string{AttentionPermission: protocol.BucketNeedsInput, AttentionQuestion: protocol.BucketNeedsInput, AttentionFailed: protocol.BucketFailed, AttentionUsageLimited: protocol.BucketWaitingReset, AttentionReady: protocol.BucketAttention, AttentionWorking: protocol.BucketRunning, AttentionIdle: protocol.BucketDone}
		if got := protocol.SessionStateBucket(c.a); !c.a.Archived && got != buckets[c.want] {
			t.Errorf("%s: bucket %s, want %s", c.name, got, buckets[c.want])
		}
	}
}

func TestWorkspaceAttention(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	session := func(id string, minute int, mut func(*protocol.SessionSnapshot)) protocol.SessionSnapshot {
		a := protocol.SessionSnapshot{ID: id, WorkspaceID: "ws", Status: protocol.SessionStatusIdle, UpdatedAt: now.Add(time.Duration(minute) * time.Minute)}
		if mut != nil {
			mut(&a)
		}
		return a
	}
	permission := func(a *protocol.SessionSnapshot) {
		a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p"}}
	}
	unread := func(a *protocol.SessionSnapshot) {
		a.AttentionRequired, a.AttentionReason = true, protocol.AttentionFinished
	}
	running := func(a *protocol.SessionSnapshot) { a.Status = protocol.SessionStatusRunning }
	childOf := func(parent string, then func(*protocol.SessionSnapshot)) func(*protocol.SessionSnapshot) {
		return func(a *protocol.SessionSnapshot) {
			a.ParentSessionID = parent
			then(a)
		}
	}
	for _, tc := range []struct {
		name     string
		ws       protocol.Workspace
		sessions []protocol.SessionSnapshot
		kind     AttentionKind
		top      string
		others   int
	}{
		{"the most urgent session wins", protocol.Workspace{ID: "ws"}, []protocol.SessionSnapshot{session("a", 9, unread), session("b", 1, permission), session("c", 5, running)}, AttentionPermission, "b", 1},
		{"an unread finish outranks a running sibling", protocol.Workspace{ID: "ws"}, []protocol.SessionSnapshot{session("a", 9, running), session("b", 1, unread)}, AttentionReady, "b", 0},
		{"the most recent of equal kind", protocol.Workspace{ID: "ws"}, []protocol.SessionSnapshot{session("a", 1, unread), session("b", 5, unread)}, AttentionReady, "b", 1},
		{"a child waits through its top-level session", protocol.Workspace{ID: "ws"}, []protocol.SessionSnapshot{session("root", 1, nil), session("mid", 2, childOf("root", running)), session("leaf", 3, childOf("mid", permission)), session("other", 4, unread)}, AttentionPermission, "root", 1},
		{"children of one parent count once", protocol.Workspace{ID: "ws"}, []protocol.SessionSnapshot{session("root", 1, unread), session("c1", 2, childOf("root", permission)), session("c2", 3, childOf("root", unread))}, AttentionPermission, "root", 0},
		{"working", protocol.Workspace{ID: "ws"}, []protocol.SessionSnapshot{session("a", 1, nil), session("b", 2, running)}, AttentionWorking, "b", 0},
		{"idle", protocol.Workspace{ID: "ws"}, []protocol.SessionSnapshot{session("a", 1, nil)}, AttentionIdle, "", 0},
		{"snoozed keeps its session", protocol.Workspace{ID: "ws", SnoozedUntil: &later}, []protocol.SessionSnapshot{session("a", 1, permission)}, AttentionSnoozed, "a", 0},
		{"archived", protocol.Workspace{ID: "ws", Archived: true}, []protocol.SessionSnapshot{session("a", 1, permission)}, AttentionIdle, "", 0},
		{"other workspaces are ignored", protocol.Workspace{ID: "ws"}, []protocol.SessionSnapshot{session("a", 1, func(a *protocol.SessionSnapshot) { a.WorkspaceID = "elsewhere"; permission(a) })}, AttentionIdle, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind, top, others := WorkspaceAttention(tc.ws, tc.sessions, now)
			if kind != tc.kind || top.ID != tc.top || others != tc.others {
				t.Fatalf("got (%d, %q, %d), want (%d, %q, %d)", kind, top.ID, others, tc.kind, tc.top, tc.others)
			}
		})
	}
}

func TestRankWorkspaces(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	later := at(60)
	workspaces := []protocol.Workspace{
		{ID: "idle-old", UpdatedAt: at(-90)},
		{ID: "ready-new"},
		{ID: "running-old"},
		{ID: "snoozed", SnoozedUntil: &later},
		{ID: "ready-old"},
		{ID: "idle-new", UpdatedAt: at(-5)},
		{ID: "failed"},
		{ID: "running-new"},
		{ID: "asking"},
	}
	sessions := []protocol.SessionSnapshot{
		// Finished at -40 and touched since: the wait counts from the attention.
		{ID: "a1", WorkspaceID: "ready-old", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, AttentionTimestamp: new(at(-40)), UpdatedAt: at(-1)},
		{ID: "a2", WorkspaceID: "ready-new", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, AttentionTimestamp: new(at(-10)), UpdatedAt: at(-10)},
		{ID: "a3", WorkspaceID: "running-old", Status: protocol.SessionStatusRunning, UpdatedAt: at(-30)},
		{ID: "a4", WorkspaceID: "running-new", Status: protocol.SessionStatusRunning, UpdatedAt: at(-3)},
		{ID: "a5", WorkspaceID: "failed", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UpdatedAt: at(-2)},
		{ID: "a6", WorkspaceID: "asking", Status: protocol.SessionStatusRunning, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q"}}, UpdatedAt: at(-1)},
		{ID: "a7", WorkspaceID: "snoozed", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, UpdatedAt: at(-50)},
	}
	var got []string
	for _, r := range RankWorkspaces(workspaces, sessions, now) {
		got = append(got, r.Workspace.ID)
	}
	want := []string{"asking", "failed", "ready-old", "ready-new", "running-new", "running-old", "snoozed", "idle-new", "idle-old"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ranking:\n got %v\nwant %v", got, want)
	}
}

// TestAttentionKindsPlaced keeps the kinds exhaustive: every kind is listed in AttentionKinds in rank order and has an inbox section, so a new kind fails here until it is placed.
func TestAttentionKindsPlaced(t *testing.T) {
	for i, k := range AttentionKinds {
		if int(k) != i {
			t.Fatalf("AttentionKinds[%d] = %d: list every kind once, most urgent first", i, k)
		}
		for _, automated := range []bool{false, true} {
			if attentionInboxSection(k, automated) == "" {
				t.Errorf("kind %d (automated %v) has no inbox section", k, automated)
			}
		}
	}
	if last := AttentionKinds[len(AttentionKinds)-1]; last != AttentionIdle {
		t.Fatalf("AttentionKinds ends at %d, want AttentionIdle", last)
	}
	if attentionInboxSection(AttentionIdle+1, false) != "" {
		t.Fatal("a kind past AttentionIdle has an inbox section; list it in AttentionKinds")
	}
}

func TestBadgeCount(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	reset := now.Add(2 * time.Hour)
	workspaces := []protocol.Workspace{{ID: "asking"}, {ID: "limited"}, {ID: "ready"}, {ID: "running"}, {ID: "snoozed", SnoozedUntil: &later}, {ID: "archived", Archived: true}}
	sessions := []protocol.SessionSnapshot{
		{ID: "a1", WorkspaceID: "asking", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
		{ID: "a2", WorkspaceID: "limited", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UsageLimit: &protocol.SessionUsageLimit{RunID: "r", ResetAt: &reset, AutoResume: true}},
		{ID: "a3", WorkspaceID: "ready", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished},
		{ID: "a4", WorkspaceID: "running", Status: protocol.SessionStatusRunning},
		{ID: "a5", WorkspaceID: "snoozed", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
		{ID: "a6", WorkspaceID: "archived", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
	}
	if got := BadgeCount(workspaces, sessions, now); got != 2 {
		t.Fatalf("BadgeCount = %d, want 2 (the permission prompt and the usage limit)", got)
	}
}

func TestFreezeLayoutList(t *testing.T) {
	ws := func(ids ...string) []protocol.Workspace {
		out := make([]protocol.Workspace, 0, len(ids))
		for _, id := range ids {
			out = append(out, protocol.Workspace{ID: id, Title: id})
		}
		return out
	}
	project := func(id string, rows []string, depth map[string]int) SidebarSection {
		return SidebarSection{Kind: "project", Key: "project:" + id, Name: id, ProjectID: id, Workspaces: ws(rows...), Depth: depth, Children: map[string]int{}}
	}
	frozen := []SidebarSection{project("p1", []string{"a", "b"}, map[string]int{"a": 0, "b": 0}), project("p2", []string{"c"}, map[string]int{"c": 0})}
	// a and b swap, b gains a nested child d (new, waits), c leaves, and the new project p3 brings only new rows.
	fresh := []SidebarSection{
		{Kind: "project", Key: "project:p3", Name: "p3", ProjectID: "p3", Workspaces: ws("e"), Depth: map[string]int{"e": 0}, Children: map[string]int{}},
		{Kind: "project", Key: "project:p1", Name: "Renamed", ProjectID: "p1", Workspaces: ws("b", "d", "a"), Depth: map[string]int{"b": 0, "d": 1, "a": 0}, Children: map[string]int{"b": 1}},
	}
	shown := FreezeLayout(fresh, frozen)
	if len(shown) != 1 || shown[0].Key != "project:p1" || shown[0].Name != "Renamed" {
		t.Fatalf("sections: %+v", shown)
	}
	if got := sectionIDs(shown)["Renamed"]; !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("rows: %v", got)
	}
	if shown[0].Children["b"] != 1 || shown[0].Depth["a"] != 0 {
		t.Fatalf("tree maps: %+v %+v", shown[0].Depth, shown[0].Children)
	}
	if got := PendingWhileFrozen(fresh, shown); got != 2 {
		t.Fatalf("PendingWhileFrozen = %d, want 2 (d and e)", got)
	}
	if got := PendingWhileFrozen(fresh, fresh); got != 0 {
		t.Fatalf("PendingWhileFrozen of an unfrozen layout = %d", got)
	}
	// A section only fresh has joins after the fresh section before it: a snooze while frozen lands between Working and Done.
	inbox := func(name string, ids ...string) SidebarSection {
		return SidebarSection{Kind: "inbox", Key: "inbox:" + name, Name: name, Workspaces: ws(ids...)}
	}
	frozen = []SidebarSection{inbox(InboxNeedsYou, "a", "b"), inbox(InboxWorking, "c"), inbox(InboxDone, "x")}
	fresh = []SidebarSection{inbox(InboxNeedsYou, "b"), inbox(InboxWorking, "c"), inbox(InboxSnoozed, "a"), inbox(InboxDone, "x")}
	var keys []string
	for _, sec := range FreezeLayout(fresh, frozen) {
		keys = append(keys, sec.Key)
	}
	if want := []string{"inbox:needs", "inbox:working", "inbox:snoozed", "inbox:done"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("section order: %v, want %v", keys, want)
	}
}
