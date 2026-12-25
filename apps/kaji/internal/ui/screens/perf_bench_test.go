//go:build !js

package screens

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedFleetBenchData(nWorkspaces, sessionsPerWS int) ([]protocol.Workspace, []protocol.SessionSnapshot) {
	now := time.Now()
	workspaces := make([]protocol.Workspace, nWorkspaces)
	sessions := make([]protocol.SessionSnapshot, 0, nWorkspaces*sessionsPerWS)
	for i := range nWorkspaces {
		wsID := fmt.Sprintf("ws-%04d", i)
		workspaces[i] = protocol.Workspace{
			ID:        wsID,
			ProjectID: fmt.Sprintf("proj-%02d", i%10),
			Title:     fmt.Sprintf("Workspace %04d", i),
			Branch:    fmt.Sprintf("feat/ws-%04d", i),
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		}
		for j := range sessionsPerWS {
			st := protocol.SessionStatusIdle
			var perms []protocol.SessionPermissionRequest
			if i%7 == 0 && j == 0 {
				st = protocol.SessionStatusRunning
			} else if i%11 == 0 && j == 0 {
				perms = []protocol.SessionPermissionRequest{{ID: fmt.Sprintf("perm-%d", i)}}
			}
			sessions = append(sessions, protocol.SessionSnapshot{
				ID:                 fmt.Sprintf("se-%04d-%d", i, j),
				WorkspaceID:        wsID,
				Provider:           "claude",
				Status:             st,
				PendingPermissions: perms,
				LastSequence:       int64(j + 1),
				UpdatedAt:          now.Add(-time.Duration(i+j) * time.Second),
			})
		}
	}
	return workspaces, sessions
}

// BenchmarkFleetLanesUpdate400 measures FleetScreen reactive updates (sorting + KPIs + rows) for 400 workspaces & 1,200 sessions.
func BenchmarkFleetLanesUpdate400(b *testing.B) {
	workspaces, sessions := seedFleetBenchData(400, 3)
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.ActiveNav.Set(state.NavFleet)
		s.FleetViewMode.Set("lanes")
		return FleetScreen(cx, s)
	}, nsgotest.Size(1280, 900), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(50 + i)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

// BenchmarkFleetKanbanUpdate400 measures FleetScreen Kanban mode reactive updates for 400 workspaces & 1,200 sessions.
func BenchmarkFleetKanbanUpdate400(b *testing.B) {
	workspaces, sessions := seedFleetBenchData(400, 3)
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.ActiveNav.Set(state.NavFleet)
		s.FleetViewMode.Set("kanban")
		return FleetScreen(cx, s)
	}, nsgotest.Size(1280, 900), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(50 + i)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

// BenchmarkPhoneControlFrozen500 measures controlView.frozen and controlFront on 500 control rows & 100 deck items.
func BenchmarkPhoneControlFrozen500(b *testing.B) {
	rows := make([]state.ControlRow, 500)
	updated := make([]state.ControlRow, 500)
	for i := range 500 {
		rows[i] = state.ControlRow{Key: fmt.Sprintf("row-%04d", i)}
		updated[i] = state.ControlRow{Key: fmt.Sprintf("row-%04d", 499-i)}
	}
	tasks := make([]state.HomeDispatch, 100)
	updatedTasks := make([]state.HomeDispatch, 100)
	for i := range 100 {
		tasks[i] = state.HomeDispatch{Key: fmt.Sprintf("task-%04d", i)}
		updatedTasks[i] = state.HomeDispatch{Key: fmt.Sprintf("task-%04d", 99-i)}
	}
	deck := make([]state.ControlRequest, 100)
	lastDeck := make([]state.ControlRequest, 100)
	for i := range 100 {
		lastDeck[i] = state.ControlRequest{Key: fmt.Sprintf("req-%04d", i)}
		deck[i] = state.ControlRequest{Key: fmt.Sprintf("req-%04d", 99-i)}
	}
	v := controlView{Rows: rows, Tasks: tasks, Deck: lastDeck, Front: "req-missing"}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		f := v.frozen(updated, updatedTasks)
		front := controlFront(v, deck, "req-also-missing")
		if len(f.Rows) != 500 || front == "" {
			b.Fatal("unexpected result")
		}
	}
}

// BenchmarkStudioWallSnapshot1000 measures wallSnapshot aggregation over 1,000 Studio mission items.
func BenchmarkStudioWallSnapshot1000(b *testing.B) {
	now := time.Now()
	items := make([]protocol.BotItem, 1000)
	for i := range items {
		st := protocol.BotItemInProgress
		phase := "building"
		if i%3 == 0 {
			st = protocol.BotItemClosed
			phase = "review"
		}
		items[i] = protocol.BotItem{
			ID:        fmt.Sprintf("item-%04d", i),
			Status:    st,
			CreatedAt: now.Add(-time.Duration(i%14) * 24 * time.Hour),
			UpdatedAt: now.Add(-time.Duration(i%10) * 24 * time.Hour),
			Studio: &protocol.StudioMission{
				Room:  rooms[i%len(rooms)].id,
				Phase: phase,
				Charges: []protocol.StudioCharge{
					{USD: 0.05, At: now},
				},
			},
		}
	}
	prof := protocol.StudioProfile{Floors: protocol.StudioFloors}
	prefs := officeFloors{}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ws := wallSnapshot(items, prefs, prof, officeSummary{}, now)
		if len(ws.all) != 1000 {
			b.Fatalf("got %d items", len(ws.all))
		}
	}
}

func TestFleetSessionStatsAndBoardStatus(t *testing.T) {
	workspaces, sessions := seedFleetBenchData(40, 3)
	workspaces[5].BoardStatus = protocol.BoardDone
	workspaces[6].CheckoutStatus = &protocol.CheckoutStatus{Dirty: true}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	stats := buildFleetSessionStats(sessions)
	app.Post(func() {
		for _, w := range workspaces {
			got := effectiveBoardStatusWith(s, w, stats)
			want := s.EffectiveBoardStatus(w)
			if got != want {
				t.Errorf("ws %s: effectiveBoardStatusWith = %q, want %q", w.ID, got, want)
			}
		}
	})
	app.Settle()
}

func TestPhoneControlFrozenAndFront(t *testing.T) {
	v := controlView{
		Rows:  []state.ControlRow{{Key: "a", Kind: state.AttentionIdle}, {Key: "b", Kind: state.AttentionIdle}},
		Tasks: []state.HomeDispatch{{Key: "t1", Text: "old"}},
		Deck:  []state.ControlRequest{{Key: "d1"}, {Key: "d2"}, {Key: "d3"}},
		Front: "d2",
	}
	f := v.frozen(
		[]state.ControlRow{{Key: "b", Kind: state.AttentionWorking}, {Key: "b", Kind: state.AttentionFailed}},
		[]state.HomeDispatch{{Key: "t1", Text: "new"}},
	)
	if f.Rows[0].Key != "a" || f.Rows[0].Kind != state.AttentionIdle || f.Rows[1].Kind != state.AttentionWorking || f.Tasks[0].Text != "new" {
		t.Fatalf("unexpected frozen view: %+v", f)
	}
	if got := controlFront(v, []state.ControlRequest{{Key: "d3"}, {Key: "d1"}}, ""); got != "d3" {
		t.Fatalf("controlFront = %q, want d3", got)
	}
}

func TestPass4ScreensParity(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// 1. fleetSessionNeedsInputPtr parity vs protocol.SessionNeedsInput.
	for _, a := range []protocol.SessionSnapshot{
		{ID: "a"},
		{ID: "b", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
		{ID: "c", PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q"}}},
		{ID: "d", AttentionRequired: true, AttentionReason: protocol.AttentionPermission},
		{ID: "e", AttentionRequired: true, AttentionReason: protocol.AttentionError},
	} {
		if got, want := fleetSessionNeedsInputPtr(&a), protocol.SessionNeedsInput(a); got != want {
			t.Errorf("fleetSessionNeedsInputPtr(%s) = %v, want %v", a.ID, got, want)
		}
	}

	// 2. wallSnapshot ordering parity and pointer helpers.
	items := []protocol.BotItem{
		{ID: "i1", Status: protocol.BotItemInProgress, CreatedAt: now, UpdatedAt: now, Studio: &protocol.StudioMission{Room: rooms[0].id, Phase: "building", Level: 1}},
		{ID: "i2", Status: protocol.BotItemClosed, CreatedAt: now.Add(time.Minute), UpdatedAt: now, Studio: &protocol.StudioMission{Room: rooms[0].id, Phase: "review"}},
		{ID: "i3", Status: protocol.BotItemNeedsYou, CreatedAt: now, UpdatedAt: now.Add(time.Second), Studio: &protocol.StudioMission{Room: rooms[0].id, Phase: "review", Upper: true}},
	}
	prefs := officeFloors{}
	for i := range items {
		if got, want := officePriorityPtr(&items[i]), officePriority(items[i]); got != want {
			t.Errorf("officePriorityPtr(%s) = %d, want %d", items[i].ID, got, want)
		}
		if got, want := prefs.levelForPtr(&items[i]), prefs.levelFor(items[i]); got != want {
			t.Errorf("levelForPtr(%s) = %d, want %d", items[i].ID, got, want)
		}
	}
	ws := wallSnapshot(items, prefs, protocol.StudioProfile{Floors: protocol.StudioFloors}, officeSummary{}, now)
	if len(ws.all) != 3 || ws.all[0].ID != "i3" || ws.all[1].ID != "i2" || ws.all[2].ID != "i1" {
		t.Fatalf("wallSnapshot order = [%s %s %s], want [i3 i2 i1]", ws.all[0].ID, ws.all[1].ID, ws.all[2].ID)
	}
}
