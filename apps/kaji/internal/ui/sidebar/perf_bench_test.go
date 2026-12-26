//go:build !js

package sidebar

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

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
		var st WsSessionSummary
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
				var st WsSessionSummary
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
		var got, want WsSessionSummary
		if i, ok := byWS[w.ID]; ok {
			got = entries[i].summary
		}
		if i, ok := fresh.byWS[w.ID]; ok {
			want = fresh.entries[i].summary
		}
		if got != want {
			t.Errorf("%s: reused summary = %+v, want %+v", w.ID, got, want)
		}
		if gotP, wantP := ProvenanceOfSummary(w, got), fresh.provenanceOf(w); gotP != wantP {
			t.Errorf("%s: provenanceOfSummary = %q, want %q", w.ID, gotP, wantP)
		}
	}

	// Verify sidebarIndex tintFor, labelsFor, keyed summaryFor, and keyed pickedFor.
	var s *state.AppState
	var idx *SidebarIndex
	var sumW1 func() WsSessionSummary
	var pickW1, pickW2 func() bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Labels.Set(labels)
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		idx = NewSidebarIndex(cx, s, func() []string { return []string{"w1", "w2", "w3", "w4"} }, func() string { return "" })
		sumW1 = idx.SummaryFor(cx, "w1")
		pickW1 = idx.PickedFor(cx, "w1")
		pickW2 = idx.PickedFor(cx, "w2")
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	app.Post(func() {
		for _, w := range workspaces {
			if got, want := idx.TintFor(w), s.WorkspaceTint(w); got != want {
				t.Errorf("%s: tintFor = %q, want %q", w.ID, got, want)
			}
			gotL, wantL := idx.LabelsFor(w), s.WorkspaceLabels(w)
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
