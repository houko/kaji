//go:build !js

package sidebar

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedSidebarBenchData(nWorkspaces, sessionsPerWS int) ([]protocol.Project, []protocol.Workspace, []protocol.SessionSnapshot) {
	now := time.Now()
	projects := make([]protocol.Project, 20)
	for i := range projects {
		projects[i] = protocol.Project{
			ID:   fmt.Sprintf("proj-%02d", i),
			Name: fmt.Sprintf("Project %02d", i),
			Path: fmt.Sprintf("/repo/proj-%02d", i),
		}
	}
	workspaces := make([]protocol.Workspace, nWorkspaces)
	sessions := make([]protocol.SessionSnapshot, 0, nWorkspaces*sessionsPerWS)
	for i := range nWorkspaces {
		wsID := fmt.Sprintf("ws-%04d", i)
		projID := projects[i%len(projects)].ID
		parentID := ""
		if i > 0 && i%10 == 0 {
			parentID = fmt.Sprintf("ws-%04d", i-1)
		}
		workspaces[i] = protocol.Workspace{
			ID:                wsID,
			ProjectID:         projID,
			ParentWorkspaceID: parentID,
			Title:             fmt.Sprintf("Workspace %04d feature branch", i),
			Branch:            fmt.Sprintf("feat/task-%04d", i),
			UpdatedAt:         now.Add(-time.Duration(i) * time.Minute),
			CheckoutStatus: &protocol.CheckoutStatus{
				Additions: i % 50,
				Deletions: i % 20,
			},
		}
		for j := range sessionsPerWS {
			st := protocol.SessionStatusIdle
			var turnStart *time.Time
			if i%5 == 0 && j == 0 {
				st = protocol.SessionStatusRunning
				t0 := now.Add(-2 * time.Minute)
				turnStart = &t0
			}
			sessions = append(sessions, protocol.SessionSnapshot{
				ID:            fmt.Sprintf("se-%04d-%d", i, j),
				WorkspaceID:   wsID,
				Title:         fmt.Sprintf("Session %d", j),
				Provider:      "claude",
				Status:        st,
				TurnStartedAt: turnStart,
				UpdatedAt:     now.Add(-time.Duration(i+j) * time.Second),
				LastSequence:  int64(j + 1),
			})
		}
	}
	return projects, workspaces, sessions
}

func startSidebarBench(b *testing.B, nWorkspaces, sessionsPerWS int) (*nsgotest.App, *state.AppState, []protocol.SessionSnapshot) {
	b.Helper()
	projects, workspaces, sessions := seedSidebarBenchData(nWorkspaces, sessionsPerWS)
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.SelectedWorkspaceID.Set(workspaces[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(320, 900), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	return app, s, sessions
}

// BenchmarkSidebarSessionsUpdate300 measures reactive update cost of a mounted 300-workspace / 900-session sidebar when sessions update.
func BenchmarkSidebarSessionsUpdate300(b *testing.B) {
	app, s, sessions := startSidebarBench(b, 300, 3)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(100 + i)
		next[0].UpdatedAt = next[0].UpdatedAt.Add(time.Second)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

// BenchmarkSidebarSelectSwitch300 measures reactive update cost of switching SelectedWorkspaceID in a 300-workspace sidebar.
func BenchmarkSidebarSelectSwitch300(b *testing.B) {
	app, s, _ := startSidebarBench(b, 300, 3)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		id := fmt.Sprintf("ws-%04d", i%300)
		app.Post(func() { s.SelectedWorkspaceID.Set(id) })
		app.Settle()
	}
}

// BenchmarkSidebarRowStates300 measures toggling picked selection, keyboard cursor, and snooze menu across 300 mounted sidebar rows.
func BenchmarkSidebarRowStates300(b *testing.B) {
	app, s, _ := startSidebarBench(b, 300, 3)
	pickedSets := make([][]string, 10)
	for k := range pickedSets {
		set := make([]string, 20)
		for j := range set {
			set[j] = fmt.Sprintf("ws-%04d", (k*17+j)%300)
		}
		pickedSets[k] = set
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		cur := fmt.Sprintf("ws-%04d", i%300)
		picked := pickedSets[i%len(pickedSets)]
		app.Post(func() {
			s.Shell.SidebarCursor.Set(cur)
			s.Shell.SelectedWorkspaceIDs.Set(picked)
		})
		app.Settle()
	}
}

// BenchmarkSidebarPhoneArchived1000 measures grouping and filtering 1,000 archived workspaces across 50 projects.
func BenchmarkSidebarPhoneArchived1000(b *testing.B) {
	now := time.Now()
	projects := make([]protocol.Project, 50)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("p-%02d", i), Name: fmt.Sprintf("Project %02d", i)}
	}
	workspaces := make([]protocol.Workspace, 1000)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{
			ID:        fmt.Sprintf("ws-%04d", i),
			ProjectID: projects[i%len(projects)].ID,
			Title:     fmt.Sprintf("Archived task %04d", i),
			Branch:    fmt.Sprintf("archive/branch-%04d", i),
			Comment:   "completed work",
			Archived:  true,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var secs []state.SidebarSection
		app.Post(func() {
			secs = phoneArchived(s)
		})
		app.Settle()
		if len(secs) != 50 {
			b.Fatalf("got %d sections, want 50", len(secs))
		}
	}
}

func TestSidebarIndexHelpers(t *testing.T) {
	now := time.Now()
	sessions := []protocol.SessionSnapshot{
		{ID: "child", WorkspaceID: "ws-1", ParentSessionID: "root", Title: "Child", UpdatedAt: now.Add(time.Minute)},
		{ID: "archived", WorkspaceID: "ws-1", Archived: true, Title: "Old", UpdatedAt: now.Add(2 * time.Minute)},
		{ID: "root-old", WorkspaceID: "ws-1", Title: "Root Old", UpdatedAt: now.Add(-time.Minute)},
		{ID: "root-new", WorkspaceID: "ws-1", Title: "Root New", UpdatedAt: now},
	}
	if id, title := rowSessionFrom(sessions); id != "root-new" || title != "Root New" {
		t.Fatalf("rowSessionFrom = (%q, %q), want (root-new, Root New)", id, title)
	}
	if id, title := rowSessionFrom(nil); id != "" || title != "" {
		t.Fatalf("rowSessionFrom(nil) = (%q, %q), want empty", id, title)
	}

	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set([]protocol.Project{{ID: "p1", Name: "Alpha"}, {ID: "p2", Name: "Beta"}})
		s.Workspaces.Set([]protocol.Workspace{
			{ID: "w1", ProjectID: "p1", Title: "Fix bug", Branch: "fix/a", Archived: true, UpdatedAt: now},
			{ID: "w2", ProjectID: "p2", Title: "Add feat", Branch: "feat/b", Comment: "ready", Archived: true, UpdatedAt: now.Add(-time.Minute)},
			{ID: "w3", ProjectID: "p1", Title: "Active", Archived: false, UpdatedAt: now},
		})
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	var secs []state.SidebarSection
	app.Post(func() { secs = phoneArchived(s) })
	app.Settle()
	if len(secs) != 2 || secs[0].Name != "Alpha" || secs[1].Name != "Beta" {
		t.Fatalf("phoneArchived() = %+v", secs)
	}
	app.Post(func() {
		s.SidebarFilter.Set("feat/b ready")
		secs = phoneArchived(s)
	})
	app.Settle()
	if len(secs) != 1 || len(secs[0].Workspaces) != 1 || secs[0].Workspaces[0].ID != "w2" {
		t.Fatalf("phoneArchived(cross-field query) = %+v", secs)
	}
}

func TestPass4SidebarSummaryParity(t *testing.T) {
	now := time.Now()
	tStart := now.Add(-3 * time.Minute)
	workspaces := []protocol.Workspace{
		{ID: "ws-write", Title: "Writing", UpdatedAt: now},
		{ID: "ws-lock", Title: "Locked", UpdatedAt: now},
		{ID: "ws-wait-child", Title: "Child wait", UpdatedAt: now},
		{ID: "ws-idle", Title: "Idle", UpdatedAt: now},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "s1", WorkspaceID: "ws-write", Status: protocol.SessionStatusRunning, Activity: protocol.ActivityWriting, TurnStartedAt: &tStart, UpdatedAt: now},
		{ID: "s2", WorkspaceID: "ws-lock", Status: protocol.SessionStatusIdle, WaitingOn: &protocol.SessionWaitingOn{Lock: "cargo"}, UpdatedAt: now},
		{ID: "s3", WorkspaceID: "ws-wait-child", Status: protocol.SessionStatusIdle, WaitingOn: &protocol.SessionWaitingOn{SessionIDs: []string{"other"}, Subagents: 1}, UpdatedAt: now.Add(-time.Minute)},
		{ID: "s3-child", WorkspaceID: "ws-wait-child", ParentSessionID: "s3", Status: protocol.SessionStatusRunning, Activity: protocol.ActivityWaiting, UpdatedAt: now},
		{ID: "s4", WorkspaceID: "ws-idle", Status: protocol.SessionStatusIdle, UpdatedAt: now},
	}
	ix := buildSessionIndex(sessions)
	for _, w := range workspaces {
		var wsSess []protocol.SessionSnapshot
		for _, a := range sessions {
			if a.WorkspaceID == w.ID {
				wsSess = append(wsSess, a)
			}
		}
		var st wsSessionSummary
		if i, ok := ix.byWS[w.ID]; ok {
			st = ix.entries[i].summary
		}
		if got, want := st.activity, state.WorkspaceActivity(wsSess, w.ID); got != want {
			t.Errorf("%s: summary.activity = %q, want %q", w.ID, got, want)
		}
		wantRank := state.RankWorkspace(w, wsSess, now)
		if st.kind != wantRank.Kind {
			t.Errorf("%s: summary.kind = %v, want %v", w.ID, st.kind, wantRank.Kind)
		}
		if w.ID == "ws-lock" && (!st.hasWaitingOn || st.waitingLock != "cargo") {
			t.Errorf("ws-lock: waiting = (%v, %q), want (true, cargo)", st.hasWaitingOn, st.waitingLock)
		}
		if w.ID == "ws-wait-child" && (!st.hasWaitingOn || st.waitingCount != 2) {
			t.Errorf("ws-wait-child: waiting = (%v, %d), want (true, 2)", st.hasWaitingOn, st.waitingCount)
		}
		if w.ID == "ws-idle" && !st.hasSettled {
			t.Errorf("ws-idle: expected hasSettled=true")
		}
	}
}

func TestPass6SidebarSplitCandidateParity(t *testing.T) {
	now := time.Now()
	sessions := []protocol.SessionSnapshot{
		{ID: "s-none-arch", WorkspaceID: "ws-none", Archived: true, UpdatedAt: now},
		{ID: "s-none-side", WorkspaceID: "ws-none", SideChatOf: "root", UpdatedAt: now},
		{ID: "s-one", WorkspaceID: "ws-one", UpdatedAt: now},
		{ID: "s-one-side", WorkspaceID: "ws-one", SideChatOf: "s-one", UpdatedAt: now},
		{ID: "s-two-a", WorkspaceID: "ws-two", UpdatedAt: now},
		{ID: "s-two-b", WorkspaceID: "ws-two", UpdatedAt: now},
	}
	ix := buildSessionIndex(sessions)
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Sessions.Set(sessions)
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	for _, sel := range []string{"", "s-one", "s-two-a", "other"} {
		app.Post(func() {
			s.SelectedSessionID.Set(sel)
			for _, wsID := range []string{"ws-empty", "ws-none", "ws-one", "ws-two"} {
				var st wsSessionSummary
				if i, ok := ix.byWS[wsID]; ok {
					st = ix.entries[i].summary
				}
				got := st.canOpenInSplit(s.SelectedSessionID.Get)
				want := s.CanOpenWorkspaceInSplit(wsID)
				if got != want {
					t.Errorf("sel=%q ws=%q: canOpenInSplit=%v, want %v", sel, wsID, got, want)
				}
			}
		})
		app.Settle()
	}
}

func TestPass7SidebarIndexParity(t *testing.T) {
	now := time.Now()
	projects := []protocol.Project{
		{ID: "p1", Name: "Alpha", IconColor: "coral"},
		{ID: "p2", Name: "Beta", IconColor: "not-a-token"},
	}
	labels := []protocol.WorkspaceLabel{
		{ID: "l1", Name: "Bug"},
		{ID: "l2", Name: "Docs"},
	}
	workspaces := []protocol.Workspace{
		{ID: "w1", ProjectID: "p1", Title: "One", LabelIDs: []string{"l2", "missing", "l1"}, UpdatedAt: now},
		{ID: "w2", ProjectID: "p1", Color: "sage", Title: "Two", UpdatedAt: now},
		{ID: "w3", ProjectID: "p2", Title: "Three", CreatedBy: protocol.ProvenanceCLI, UpdatedAt: now},
		{ID: "w4", ProjectID: "p2", Title: "Four", UpdatedAt: now},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "s1", WorkspaceID: "w1", Status: protocol.SessionStatusRunning, UpdatedAt: now},
		{ID: "s2", WorkspaceID: "w1", Status: protocol.SessionStatusIdle, UpdatedAt: now.Add(-time.Second)},
		{ID: "s3", WorkspaceID: "w4", Status: protocol.SessionStatusIdle, Labels: map[string]string{protocol.LabelScheduleRun: "1"}, UpdatedAt: now},
	}

	// Verify fillSessionIndex reuse matches fresh buildSessionIndex.
	fresh := buildSessionIndex(sessions)
	byWS, entries := fillSessionIndex(sessions, nil, nil)
	byWS, entries = fillSessionIndex(sessions, byWS, entries)
	for _, w := range workspaces {
		var got, want wsSessionSummary
		if i, ok := byWS[w.ID]; ok {
			got = entries[i].summary
		}
		if i, ok := fresh.byWS[w.ID]; ok {
			want = fresh.entries[i].summary
		}
		if got != want {
			t.Errorf("%s: reused summary = %+v, want %+v", w.ID, got, want)
		}
		if gotP, wantP := provenanceOfSummary(w, got), fresh.provenanceOf(w); gotP != wantP {
			t.Errorf("%s: provenanceOfSummary = %q, want %q", w.ID, gotP, wantP)
		}
	}

	// Verify sidebarIndex tintFor, labelsFor, keyed summaryFor, and keyed pickedFor.
	var s *state.AppState
	var idx *sidebarIndex
	var sumW1 func() wsSessionSummary
	var pickW1, pickW2 func() bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Labels.Set(labels)
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		idx = newSidebarIndex(cx, s, func() []string { return []string{"w1", "w2", "w3", "w4"} }, func() string { return "" })
		sumW1 = idx.summaryFor(cx, "w1")
		pickW1 = idx.pickedFor(cx, "w1")
		pickW2 = idx.pickedFor(cx, "w2")
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	app.Post(func() {
		for _, w := range workspaces {
			if got, want := idx.tintFor(w), s.WorkspaceTint(w); got != want {
				t.Errorf("%s: tintFor = %q, want %q", w.ID, got, want)
			}
			gotL, wantL := idx.labelsFor(w), s.WorkspaceLabels(w)
			if len(gotL) != len(wantL) {
				t.Errorf("%s: labelsFor len = %d, want %d", w.ID, len(gotL), len(wantL))
			} else {
				for i := range gotL {
					if gotL[i] != wantL[i] {
						t.Errorf("%s: label[%d] = %+v, want %+v", w.ID, i, gotL[i], wantL[i])
					}
				}
			}
		}
		if sumW1().kind != state.AttentionWorking {
			t.Errorf("initial sumW1.kind = %v, want working", sumW1().kind)
		}
		if pickW1() || pickW2() {
			t.Errorf("initial picked = (%v, %v), want (false, false)", pickW1(), pickW2())
		}
		s.Shell.SelectedWorkspaceIDs.Set([]string{"w1"})
	})
	app.Settle()

	app.Post(func() {
		if !pickW1() || pickW2() {
			t.Errorf("after pick w1: picked = (%v, %v), want (true, false)", pickW1(), pickW2())
		}
		s.Shell.SelectedWorkspaceIDs.Set([]string{"w2"})
		next := append([]protocol.SessionSnapshot(nil), sessions...)
		next[0].Status = protocol.SessionStatusIdle
		s.Sessions.Set(next)
	})
	app.Settle()

	app.Post(func() {
		if pickW1() || !pickW2() {
			t.Errorf("after swap pick w2: picked = (%v, %v), want (false, true)", pickW1(), pickW2())
		}
		if sumW1().kind != state.AttentionIdle {
			t.Errorf("after idle: sumW1.kind = %v, want idle", sumW1().kind)
		}
	})
	app.Settle()
}
