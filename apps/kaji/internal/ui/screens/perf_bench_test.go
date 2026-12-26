//go:build !js

package screens

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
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

// BenchmarkHomeViewUpdate300 measures HomeScreen reactive updates when sessions update across 300 workspaces.
func BenchmarkHomeViewUpdate300(b *testing.B) {
	workspaces, sessions := seedFleetBenchData(300, 3)
	projects := make([]protocol.Project, 10)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("proj-%02d", i), Name: fmt.Sprintf("Project %02d", i), Path: fmt.Sprintf("/repo/proj-%02d", i)}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.ActiveNav.Set(state.NavHome)
		return HomeScreen(cx, s, false)
	}, nsgotest.Size(1280, 900), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(50 + i)
		next[0].UpdatedAt = next[0].UpdatedAt.Add(time.Second)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

// BenchmarkHostsScreenUpdate40 measures reactive updates of the paired computers host list with 40 hosts (including duplicate host names).
func BenchmarkHostsScreenUpdate40(b *testing.B) {
	now := time.Now()
	hosts := make([]state.HostEntry, 40)
	remotes := make(map[string]state.RemoteHost, 40)
	for i := range hosts {
		id := fmt.Sprintf("host-%02d", i)
		hosts[i] = state.HostEntry{
			ID:        id,
			Name:      fmt.Sprintf("Studio Mac %02d", i/2), // intentional duplicate names to exercise disambiguation
			URL:       fmt.Sprintf("ws://10.0.0.%d:6767/ws", i+1),
			Transport: state.HostTransportSSH,
			SSHTarget: fmt.Sprintf("dev@host-%02d.local", i),
		}
		st := state.RemoteOnline
		if i%3 == 0 {
			st = state.RemoteOffline
		}
		remotes[id] = state.RemoteHost{ID: id, Name: hosts[i].Name, Status: st, Lost: now.Add(-time.Duration(i+1) * time.Minute)}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Hosts.Set(hosts)
		s.ActiveHostID.Set("host-00")
		s.RemoteSessions.Set(remotes)
		return settingsComputers(cx, s)
	}, nsgotest.Size(420, 900), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make(map[string]state.RemoteHost, len(remotes))
		for k, v := range remotes {
			next[k] = v
		}
		id := fmt.Sprintf("host-%02d", (i%39)+1)
		h := next[id]
		if h.Status == state.RemoteOnline {
			h.Status = state.RemoteOffline
		} else {
			h.Status = state.RemoteOnline
		}
		next[id] = h
		app.Post(func() { s.RemoteSessions.Set(next) })
		app.Settle()
	}
}

// BenchmarkUsageScreenUpdate measures reactive updates of the Usage Quotas screen across 10 providers.
func BenchmarkUsageScreenUpdate(b *testing.B) {
	now := time.Now()
	snaps := make([]protocol.UsageSnapshot, 10)
	for i := range snaps {
		snaps[i] = protocol.UsageSnapshot{
			Provider:    fmt.Sprintf("prov-%02d", i),
			Label:       fmt.Sprintf("Provider %02d", i),
			Status:      "ok",
			Plan:        "pro",
			UsedPercent: float64(20 + i*7),
			CostUSD:     float64(i+1) * 1.25,
			InputTokens: int64(100000 * (i + 1)),
			OutputToken: int64(25000 * (i + 1)),
			Sessions:    10 + i,
			FetchedAt:   now,
		}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UsageSnapshots.Set(snaps)
		return usageQuotas(cx, s)
	}, nsgotest.Size(820, 720), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.UsageSnapshot, len(snaps))
		copy(next, snaps)
		next[0].InputTokens += int64(1000 + i)
		next[0].CostUSD += 0.01 * float64(i%10)
		app.Post(func() { s.UsageSnapshots.Set(next) })
		app.Settle()
	}
}

// BenchmarkSettingsBackupModelsUpdate measures reactive updates of Settings backup models across 20 ready providers (300 models).
func BenchmarkSettingsBackupModelsUpdate(b *testing.B) {
	provs := make([]protocol.ProviderSnapshotEntry, 20)
	for i := range provs {
		models := make([]protocol.AgentModelDefinition, 15)
		for j := range models {
			models[j] = protocol.AgentModelDefinition{ID: fmt.Sprintf("m-%d-%d", i, j), Label: fmt.Sprintf("Model %d.%d", i, j)}
		}
		provs[i] = protocol.ProviderSnapshotEntry{
			Provider: fmt.Sprintf("prov-%02d", i),
			Label:    fmt.Sprintf("Provider %02d", i),
			Enabled:  true,
			Status:   protocol.ProviderStatusReady,
			Models:   models,
		}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		info := s.ServerInfo.GetUntracked()
		info.Features.BackupModels = true
		s.ServerInfo.Set(info)
		s.Providers.Set(provs)
		cfg := s.DaemonConfig.GetUntracked()
		cfg.BackupModels = []protocol.BackupModel{{Provider: "prov-00", Model: "m-0-0"}, {Provider: "prov-01", Model: "m-1-0"}}
		s.DaemonConfig.Set(cfg)
		return settingsBackupModels(cx, s)
	}, nsgotest.Size(800, 700), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		cfg := s.DaemonConfig.GetUntracked()
		if i%2 == 0 {
			cfg.BackupModels = []protocol.BackupModel{{Provider: "prov-01", Model: "m-1-0"}, {Provider: "prov-00", Model: "m-0-0"}}
		} else {
			cfg.BackupModels = []protocol.BackupModel{{Provider: "prov-00", Model: "m-0-0"}, {Provider: "prov-01", Model: "m-1-0"}}
		}
		app.Post(func() { s.DaemonConfig.Set(cfg) })
		app.Settle()
	}
}

// BenchmarkQuickTaskDispatchBar measures quick-task / Home dispatchBar reactive updates with 100 projects and 15 providers.
func BenchmarkQuickTaskDispatchBar(b *testing.B) {
	projects := make([]protocol.Project, 100)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("proj-%03d", i), Name: fmt.Sprintf("Project %03d", i), Path: fmt.Sprintf("/repo/proj-%03d", i), IsGitRepo: true}
	}
	provs := make([]protocol.ProviderSnapshotEntry, 15)
	for i := range provs {
		models := make([]protocol.AgentModelDefinition, 10)
		for j := range models {
			models[j] = protocol.AgentModelDefinition{ID: fmt.Sprintf("model-%d-%d", i, j), Label: fmt.Sprintf("Model %d.%d", i, j)}
		}
		provs[i] = protocol.ProviderSnapshotEntry{
			Provider: fmt.Sprintf("prov-%02d", i),
			Label:    fmt.Sprintf("Provider %02d", i),
			Enabled:  true,
			Status:   protocol.ProviderStatusReady,
			Models:   models,
		}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Providers.Set(provs)
		return dispatchBar(cx, s, &core.Ref{}, true, true, func(bool) {})
	}, nsgotest.Size(720, 520), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	drafts := []string{"f", "fi", "fix", "fix ", "fix a", "fix au", "fix aut", "fix auth"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		d := drafts[i%len(drafts)]
		app.Post(func() { s.Home.SetDraft(d) })
		app.Settle()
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

func TestPass6ScreensParity(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := protocol.UsageSnapshot{
		Provider: "claude", Label: "Claude", Status: "ok", Plan: "pro",
		UsedPercent: 42, CostUSD: 1.5, InputTokens: 100, OutputToken: 50, Sessions: 3,
		Metrics:   []protocol.UsageMetric{{ID: "five_hour", Label: "5h", UsedPercent: 42}},
		FetchedAt: now,
	}
	b := a
	b.Metrics = append([]protocol.UsageMetric(nil), a.Metrics...)
	if !equalUsageSnapshot(a, b) {
		t.Fatalf("expected equalUsageSnapshot(a, b) == true")
	}
	b.Metrics[0].UsedPercent = 43
	if equalUsageSnapshot(a, b) {
		t.Fatalf("expected equalUsageSnapshot(a, b) == false after metric change")
	}

	hosts := []state.HostEntry{
		{ID: "h1", Name: "Studio", URL: "ws://10.0.0.1:6767/ws", Transport: state.HostTransportSSH, SSHTarget: "dev@a.local"},
		{ID: "h2", Name: "Studio", URL: "ws://10.0.0.2:6767/ws", Transport: state.HostTransportSSH, SSHTarget: "dev@b.local"},
		{ID: "h3", Name: "Unique", URL: "ws://10.0.0.3:6767/ws"},
	}
	var s *state.AppState
	var idx *hostListIndex
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Hosts.Set(hosts)
		idx = newHostListIndex(cx, s)
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	app.Post(func() {
		dups := idx.dupNames.Get()
		for _, h := range hosts {
			var got string
			if _, ok := dups[hostview.Name(h)]; ok {
				got = settingsHostAddressFrom(h)
			}
			want := hostview.Address(s, h)
			if got != want {
				t.Errorf("host %s: fast address = %q, want %q", h.ID, got, want)
			}
		}
	})
	app.Settle()
}

func TestPass7HostStateAndFleetStatsParity(t *testing.T) {
	now := time.Now()
	hosts := []state.HostEntry{
		{ID: "h0", Name: "Active", URL: "ws://10.0.0.1:6767/ws"},
		{ID: "h1", Name: "Online", URL: "ws://10.0.0.2:6767/ws"},
		{ID: "h2", Name: "Dialing", URL: "ws://10.0.0.3:6767/ws"},
		{ID: "h3", Name: "Offline", URL: "ws://10.0.0.4:6767/ws"},
	}
	remotes := map[string]state.RemoteHost{
		"h1": {ID: "h1", Status: state.RemoteOnline},
		"h3": {ID: "h3", Status: state.RemoteOffline, Lost: now.Add(-5 * time.Minute)},
	}
	dialing := map[string]bool{"h2": true}

	var s *state.AppState
	var idx *hostListIndex
	stateFns := make(map[string]func() hostview.State, len(hosts))
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Hosts.Set(hosts)
		s.ActiveHostID.Set("h0")
		s.ConnStatus.Set("connected")
		s.RemoteSessions.Set(remotes)
		s.DialingHosts.Set(dialing)
		idx = newHostListIndex(cx, s)
		for _, h := range hosts {
			stateFns[h.ID] = idx.stateFor(cx, h.ID)
		}
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	app.Post(func() {
		for _, h := range hosts {
			if got, want := stateFns[h.ID](), hostview.StateOf(s, h); got != want {
				t.Errorf("initial %s: stateFor = %+v, want %+v", h.ID, got, want)
			}
		}
		next := map[string]state.RemoteHost{
			"h1": {ID: "h1", Status: state.RemoteOffline, Lost: now.Add(-time.Minute)},
			"h3": {ID: "h3", Status: state.RemoteOnline},
		}
		s.RemoteSessions.Set(next)
	})
	app.Settle()

	app.Post(func() {
		for _, h := range hosts {
			if got, want := stateFns[h.ID](), hostview.StateOf(s, h); got != want {
				t.Errorf("updated %s: stateFor = %+v, want %+v", h.ID, got, want)
			}
		}
	})
	app.Settle()

	// Verify fillFleetSessionStats handles both grouped and interleaved sessions identically.
	grouped := []protocol.SessionSnapshot{
		{ID: "a1", WorkspaceID: "w1", Status: protocol.SessionStatusRunning},
		{ID: "a2", WorkspaceID: "w1", Status: protocol.SessionStatusIdle, LastSequence: 2},
		{ID: "b1", WorkspaceID: "w2", Status: protocol.SessionStatusIdle, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
		{ID: "b2", WorkspaceID: "w2", Status: protocol.SessionStatusIdle, Archived: true},
	}
	interleaved := []protocol.SessionSnapshot{grouped[0], grouped[2], grouped[1], grouped[3]}
	sg := buildFleetSessionStats(grouped)
	si := buildFleetSessionStats(interleaved)
	for _, wsID := range []string{"w1", "w2"} {
		if sg[wsID] != si[wsID] {
			t.Errorf("%s: grouped %+v != interleaved %+v", wsID, sg[wsID], si[wsID])
		}
	}
}
