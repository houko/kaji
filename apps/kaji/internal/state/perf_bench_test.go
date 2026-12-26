package state

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchTimeline(sessionID string, turns, rowsPerTurn int) []protocol.TimelineRow {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	rows := make([]protocol.TimelineRow, 0, turns*rowsPerTurn)
	var seq int64 = 1
	for turn := 0; turn < turns; turn++ {
		turnID := fmt.Sprintf("turn-%d", turn)
		endRef := fmt.Sprintf("ref-end-%d", turn)
		if turn == turns-1 {
			endRef = ""
		}
		rows = append(rows, protocol.TimelineRow{
			SessionID: sessionID,
			Epoch:     1,
			Sequence:  seq,
			Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{
				Type:             protocol.TimelineUserMessage,
				TurnID:           turnID,
				Text:             fmt.Sprintf("Fix issue #%d in the server handler", turn),
				CheckpointRef:    fmt.Sprintf("ref-start-%d", turn),
				EndCheckpointRef: endRef,
			},
		})
		seq++
		for r := 1; r < rowsPerTurn-1; r++ {
			item := protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				TurnID:     turnID,
				ToolName:   "Read",
				ToolStatus: protocol.ToolCallCompleted,
				Detail:     &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: fmt.Sprintf("pkg/mod%d/file%d.go", turn%10, r)},
			}
			if r%5 == 1 {
				item = protocol.TimelineItem{Type: protocol.TimelineReasoning, TurnID: turnID, Text: "Analyzing dependencies..."}
			}
			rows = append(rows, protocol.TimelineRow{
				SessionID: sessionID,
				Epoch:     1,
				Sequence:  seq,
				Timestamp: t0.Add(time.Duration(seq) * time.Second),
				Item:      item,
			})
			seq++
		}
		rows = append(rows, protocol.TimelineRow{
			SessionID: sessionID,
			Epoch:     1,
			Sequence:  seq,
			Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				TurnID:    turnID,
				Text:      fmt.Sprintf("Completed turn %d with all tests passing.", turn),
				Streaming: turn == turns-1,
			},
		})
		seq++
	}
	return rows
}

func makeBenchFleet(nProjects, nWorkspaces, nSessions int) ([]protocol.Project, []protocol.Workspace, []protocol.SessionSnapshot) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	projects := make([]protocol.Project, nProjects)
	for i := 0; i < nProjects; i++ {
		projects[i] = protocol.Project{
			ID:        fmt.Sprintf("proj-%d", i),
			Name:      fmt.Sprintf("Project %d", i),
			Path:      fmt.Sprintf("/repo/proj-%d", i),
			IsGitRepo: true,
		}
	}
	workspaces := make([]protocol.Workspace, nWorkspaces)
	for i := 0; i < nWorkspaces; i++ {
		pid := projects[i%nProjects].ID
		var parentWS string
		if i%4 == 3 && i > 0 {
			parentWS = fmt.Sprintf("ws-%d", i-1)
		}
		var snoozed *time.Time
		if i%25 == 24 {
			u := t0.Add(4 * time.Hour)
			snoozed = &u
		}
		workspaces[i] = protocol.Workspace{
			ID:                fmt.Sprintf("ws-%d", i),
			ProjectID:         pid,
			ParentWorkspaceID: parentWS,
			Title:             fmt.Sprintf("Task workspace %d", i),
			Branch:            fmt.Sprintf("feat/task-%d", i),
			Cwd:               fmt.Sprintf("/repo/proj-%d/wt-%d", i%nProjects, i),
			Kind:              protocol.WorkspaceKindWorktree,
			Pinned:            i < 5,
			Archived:          i >= nWorkspaces-20,
			SnoozedUntil:      snoozed,
			LabelIDs:          []string{fmt.Sprintf("lbl-%d", i%4)},
			CreatedAt:         t0.Add(-time.Duration(i) * time.Minute),
			UpdatedAt:         t0.Add(-time.Duration(i) * time.Second),
		}
	}
	sessions := make([]protocol.SessionSnapshot, nSessions)
	for i := 0; i < nSessions; i++ {
		wsIdx := i % nWorkspaces
		wsID := workspaces[wsIdx].ID
		var parentID string
		if i >= nWorkspaces {
			parentID = fmt.Sprintf("se-%d", i-nWorkspaces)
		}
		status := protocol.SessionStatusIdle
		attn := false
		reason := ""
		var perms []protocol.SessionPermissionRequest
		var quests []protocol.SessionQuestionRequest
		switch i % 10 {
		case 0:
			status = protocol.SessionStatusRunning
			attn = true
			reason = protocol.AttentionPermission
			perms = []protocol.SessionPermissionRequest{{ID: fmt.Sprintf("perm-%d", i), ToolName: "Bash", Command: "go test ./...", CreatedAt: t0.Add(time.Duration(i) * time.Second)}}
		case 1:
			status = protocol.SessionStatusRunning
			attn = true
			reason = "question:clarify"
			quests = []protocol.SessionQuestionRequest{{ID: fmt.Sprintf("q-%d", i), Title: "Choose option", CreatedAt: t0.Add(time.Duration(i) * time.Second)}}
		case 2:
			status = protocol.SessionStatusError
			attn = true
			reason = protocol.AttentionError
		case 3, 4:
			status = protocol.SessionStatusRunning
		case 5, 6:
			status = protocol.SessionStatusIdle
			attn = true
			reason = protocol.AttentionFinished
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:                 fmt.Sprintf("se-%d", i),
			WorkspaceID:        wsID,
			ParentSessionID:    parentID,
			Title:              fmt.Sprintf("Session %d", i),
			Provider:           "claude",
			Model:              "claude-sonnet",
			Status:             status,
			AttentionRequired:  attn,
			AttentionReason:    reason,
			PendingPermissions: perms,
			PendingQuestions:   quests,
			LastAssistantText:  fmt.Sprintf("Summary output for session %d in workspace %s", i, wsID),
			LastSequence:       int64(20 + i%50),
			Epoch:              1,
			Sequence:           int64(i + 1),
			UpdatedAt:          t0.Add(time.Duration(i) * time.Second),
		}
	}
	return projects, workspaces, sessions
}

func newBenchAppState(b *testing.B) (*AppState, *core.Scope) {
	b.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := NewAppState(cx, BootOptions{
		DaemonURL:    "ws://127.0.0.1:1/ws",
		SkipFirstRun: true,
	})
	b.Cleanup(cx.Dispose)
	return s, cx
}

func BenchmarkStreamDeltaIngest_2000Rows(b *testing.B) {
	s, _ := newBenchAppState(b)
	sessionID := "se-0"
	base := makeBenchTimeline(sessionID, 100, 20) // 2,000 rows
	lastSeq := base[len(base)-1].Sequence
	s.SelectedSessionID.Set(sessionID)
	s.TimelineSignal(sessionID).Set(base)
	s.tsync.mu.Lock()
	s.tsync.windows[sessionID] = &timelineWindow{
		epoch:         1,
		endSeq:        lastSeq,
		unsettledFrom: lastSeq,
	}
	s.tsync.mu.Unlock()
	// Prime DiffReview.Turns memo
	_ = s.DiffReview.Turns.Get()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Alternate between streaming chunks updating the active tail row (95%)
		// and occasional new row appends/settles (5%)
		row := protocol.TimelineRow{
			SessionID: sessionID,
			Epoch:     1,
			Sequence:  lastSeq,
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				TurnID:    "turn-99",
				Text:      fmt.Sprintf("Streaming response token chunk %d...", i),
				Streaming: i%20 != 19,
			},
		}
		s.applyStreamEvent(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: sessionID,
			Row:       &row,
		})
	}
}

func BenchmarkStreamDeltaIngest_5000DeltasBatch(b *testing.B) {
	for n := 0; n < b.N; n++ {
		b.StopTimer()
		s, cx := newBenchAppState(b)
		sessionID := "se-0"
		base := makeBenchTimeline(sessionID, 100, 20) // 2,000 rows
		lastSeq := base[len(base)-1].Sequence
		s.SelectedSessionID.Set(sessionID)
		s.TimelineSignal(sessionID).Set(base)
		s.tsync.mu.Lock()
		s.tsync.windows[sessionID] = &timelineWindow{
			epoch:         1,
			endSeq:        lastSeq,
			unsettledFrom: lastSeq,
		}
		s.tsync.mu.Unlock()
		_ = s.DiffReview.Turns.Get()

		b.StartTimer()
		for i := 0; i < 5000; i++ {
			seq := lastSeq
			streaming := true
			if i > 0 && i%250 == 0 {
				// Settle previous row and append next row
				settled := protocol.TimelineRow{
					SessionID: sessionID,
					Epoch:     1,
					Sequence:  lastSeq,
					Item: protocol.TimelineItem{
						Type:      protocol.TimelineAssistantMessage,
						TurnID:    "turn-99",
						Text:      "Settled chunk",
						Streaming: false,
					},
				}
				s.applyStreamEvent(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: sessionID, Row: &settled})
				lastSeq++
				seq = lastSeq
			}
			row := protocol.TimelineRow{
				SessionID: sessionID,
				Epoch:     1,
				Sequence:  seq,
				Item: protocol.TimelineItem{
					Type:      protocol.TimelineAssistantMessage,
					TurnID:    "turn-99",
					Text:      "Streaming token chunk...",
					Streaming: streaming,
				},
			}
			s.applyStreamEvent(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: sessionID, Row: &row})
		}
		b.StopTimer()
		cx.Dispose()
	}
}

func BenchmarkSubagentStreamDeltaIngest_1000Rows(b *testing.B) {
	s, _ := newBenchAppState(b)
	base := makeBenchTimeline("se-0", 50, 20) // 1,000 rows
	lastSeq := base[len(base)-1].Sequence
	s.SubagentTimelineSignal("se-0", "sub-1").Set(base)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		row := protocol.TimelineRow{
			SessionID: "se-0",
			Epoch:     1,
			Sequence:  lastSeq,
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				Text:      "Subagent token...",
				Streaming: true,
			},
		}
		s.applyStreamEvent(protocol.SessionStreamEvent{
			Type:       protocol.StreamTimeline,
			SessionID:  "se-0",
			SubagentID: "sub-1",
			Row:        &row,
		})
	}
}

func BenchmarkUpsertSession_200WS_500Sessions(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, sessions := makeBenchFleet(10, 200, 500)
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	s.SelectedWorkspaceID.Set("ws-0")
	s.SelectedSessionID.Set("se-0")
	// Mark 50 workspaces completed
	marks := make(map[string]string, 50)
	host := s.ActiveHostID.GetUntracked()
	for i := 100; i < 150; i++ {
		wsID := fmt.Sprintf("ws-%d", i)
		if stamp, ok := completionStamp(wsID, sessions); ok {
			marks[hostDraftKey(host, wsID)] = stamp
		}
	}
	_ = s.Shell.completions.Set(marks)
	// Prime Home memos
	_ = s.Home.Sections.Get()
	_ = s.Slot.Cards.Get()

	target := sessions[250]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		target.Sequence++
		target.LastSequence++
		target.UpdatedAt = target.UpdatedAt.Add(time.Millisecond)
		s.upsertSession(target)
	}
}

func BenchmarkSidebarSections_ProjectGrouped_200WS_500Sessions(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, sessions := makeBenchFleet(10, 200, 500)
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	_ = s.Shell.SidebarGrouping.Set(SidebarGroupProject)
	_ = s.Shell.SidebarNested.Set(true)
	s.SidebarActiveFirst.Set(true)
	_ = s.Shell.HiddenProvenance.Set([]string{SidebarHideAutomation})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		secs := s.Shell.SidebarSections()
		if len(secs) == 0 {
			b.Fatal("expected sections")
		}
	}
}

func BenchmarkInboxSections_200WS_500Sessions(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, sessions := makeBenchFleet(10, 200, 500)
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	_ = s.Shell.SidebarGrouping.Set(SidebarGroupStatus)
	_ = s.Shell.HiddenProvenance.Set([]string{SidebarHideAutomation})
	// Mark idle workspaces completed
	marks := make(map[string]string)
	host := s.ActiveHostID.GetUntracked()
	for i := 0; i < 200; i++ {
		wsID := fmt.Sprintf("ws-%d", i)
		if stamp, ok := completionStamp(wsID, sessions); ok {
			marks[hostDraftKey(host, wsID)] = stamp
		}
	}
	_ = s.Shell.completions.Set(marks)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		secs := s.Shell.InboxSections()
		if len(secs) == 0 {
			b.Fatal("expected inbox sections")
		}
	}
}

func BenchmarkBuildInbox_WithQuery_200WS_500Sessions(b *testing.B) {
	_, workspaces, sessions := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	in := InboxInput{
		Workspaces: workspaces,
		Sessions:   sessions,
		Query:      "summary output",
		Now:        now,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		secs := BuildInbox(in)
		if len(secs) == 0 {
			b.Fatal("expected sections")
		}
	}
}

func BenchmarkHomeView_200WS_500Sessions(b *testing.B) {
	_, workspaces, sessions := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ranking := RankWorkspaces(workspaces, sessions, now)
	sections := HomeSections(ranking)
	expanded := []string{HomeMoreKey(HomeNeedsYou), HomeMoreKey(HomeReady)}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		view := HomeView(sections, ranking, sessions, nil, expanded)
		if len(view) == 0 {
			b.Fatal("expected home view")
		}
	}
}

func BenchmarkRankWorkspaces_200WS_500Sessions(b *testing.B) {
	_, workspaces, sessions := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ranked := RankWorkspaces(workspaces, sessions, now)
		if len(ranked) != len(workspaces) {
			b.Fatal("unexpected length")
		}
	}
}

func BenchmarkBadgeCount_200WS_500Sessions(b *testing.B) {
	_, workspaces, sessions := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if BadgeCount(workspaces, sessions, now) == 0 {
			b.Fatal("expected non-zero badge count")
		}
	}
}

func BenchmarkBuildControlList_200WS_500Sessions(b *testing.B) {
	_, workspaces, sessions := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clock := NewTurnClock()
	in := ControlInput{
		Origin:     "local",
		Workspaces: workspaces,
		Sessions:   sessions,
		Clock:      clock,
		Now:        now,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows := BuildControlList(in)
		counts := CountControl(rows)
		deck := ControlDeck(rows)
		_ = ControlThreads(rows, ControlAll, deck)
		if counts[ControlAll] == 0 {
			b.Fatal("expected rows")
		}
	}
}

func BenchmarkSwitchWorkspace_200WS_500Sessions(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, sessions := makeBenchFleet(10, 200, 500)
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	s.SelectWorkspace("ws-0")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.SelectWorkspace(workspaces[i%50].ID)
	}
}

func TestPass3StateParity(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// 1. TurnClock single-ask inline fast-path vs multi-ask transitions.
	clock := NewTurnClock()
	a := protocol.SessionSnapshot{
		ID:        "se-1",
		UpdatedAt: t0,
		PendingPermissions: []protocol.SessionPermissionRequest{
			{ID: "p1", CreatedAt: t0.Add(time.Minute)},
		},
	}
	if got := clock.sessionPtr("", &a); !got.Equal(t0.Add(time.Minute)) {
		t.Fatalf("single ask = %v, want %v", got, t0.Add(time.Minute))
	}
	// Repeating identical single ask keeps timestamp stable.
	a.UpdatedAt = t0.Add(2 * time.Minute)
	if got := clock.sessionPtr("", &a); !got.Equal(t0.Add(time.Minute)) {
		t.Fatalf("repeat single ask = %v, want %v", got, t0.Add(time.Minute))
	}
	// Growing to 2 asks records the new ask's CreatedAt.
	a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q1", CreatedAt: t0.Add(3 * time.Minute)}}
	if got := clock.sessionPtr("", &a); !got.Equal(t0.Add(3 * time.Minute)) {
		t.Fatalf("multi ask = %v, want %v", got, t0.Add(3*time.Minute))
	}
	// Shrinking back to 1 existing ask keeps timestamp stable.
	a.PendingPermissions = nil
	if got := clock.sessionPtr("", &a); !got.Equal(t0.Add(3 * time.Minute)) {
		t.Fatalf("shrink to existing ask = %v, want %v", got, t0.Add(3*time.Minute))
	}
	// Replacing single ask with a new one advances timestamp.
	a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q2", CreatedAt: t0.Add(5 * time.Minute)}}
	if got := clock.sessionPtr("", &a); !got.Equal(t0.Add(5 * time.Minute)) {
		t.Fatalf("replaced single ask = %v, want %v", got, t0.Add(5*time.Minute))
	}

	// 2. containsLower parity across ASCII and non-ASCII fold cases.
	for _, s := range []string{"", "Hello World", "feat/Task-123", "Café Menu", "Kelvin \u212a", "Long \u017f", "日本語テスト"} {
		for _, q := range []string{"", "hello", "task-123", "café", "k", "s", "テスト", "missing"} {
			got := containsLower(s, q)
			want := strings.Contains(strings.ToLower(s), q)
			if got != want {
				t.Errorf("containsLower(%q, %q) = %v, want %v", s, q, got, want)
			}
		}
	}

	// 3. desktopHistory.visit wraparound past 64 entries keeps exact last-64 order.
	var h desktopHistory
	for i := 0; i < 80; i++ {
		h.visit("h1", desktopLocation{nav: NavWorkspace, workspace: fmt.Sprintf("ws-%02d", i)})
	}
	if len(h.entries) != 64 || h.index != 63 {
		t.Fatalf("history len=%d idx=%d, want 64, 63", len(h.entries), h.index)
	}
	if h.entries[0].workspace != "ws-16" || h.entries[63].workspace != "ws-79" {
		t.Fatalf("history bounds = (%q, %q), want (ws-16, ws-79)", h.entries[0].workspace, h.entries[63].workspace)
	}

	// 4. BuildControlList + HomeView with local + remote hosts, completed special row, and expanded sub-rows.
	_, workspaces, sessions := makeBenchFleet(4, 24, 60)
	remoteWS := []protocol.Workspace{{ID: "rws-1", Title: "Remote 1", UpdatedAt: t0}}
	remoteSess := []protocol.SessionSnapshot{
		{
			ID: "rse-1", WorkspaceID: "rws-1", Status: protocol.SessionStatusRunning,
			AttentionRequired: true, AttentionReason: protocol.AttentionPermission,
			PendingPermissions: []protocol.SessionPermissionRequest{{ID: "rp1", CreatedAt: t0.Add(time.Minute)}},
			UpdatedAt:          t0.Add(time.Minute),
		},
		{
			ID: "rse-2", WorkspaceID: "rws-1", Status: protocol.SessionStatusRunning,
			AttentionRequired: true, AttentionReason: "question:ask",
			PendingQuestions: []protocol.SessionQuestionRequest{{ID: "rq1", CreatedAt: t0.Add(2 * time.Minute)}},
			UpdatedAt:        t0.Add(2 * time.Minute),
		},
	}
	rh := RemoteHost{ID: "host-b", ServerID: "srv-b", Workspaces: remoteWS, Sessions: remoteSess}
	ctrlRows := BuildControlList(ControlInput{
		Origin:     "local",
		Workspaces: workspaces,
		Sessions:   sessions,
		Remote:     []RemoteHost{rh},
		Clock:      NewTurnClock(),
		Now:        t0.Add(time.Hour),
	})
	foundRemote := false
	for i := range ctrlRows {
		if i > 0 && ctrlRows[i-1].At.Before(ctrlRows[i].At) {
			t.Fatalf("control list unsorted at %d: %v < %v", i, ctrlRows[i-1].At, ctrlRows[i].At)
		}
		if ctrlRows[i].HostID == "host-b" {
			foundRemote = true
			if ctrlRows[i].Key != "workspace:host-b:rws-1" {
				t.Fatalf("remote row key = %q", ctrlRows[i].Key)
			}
			if len(ctrlRows[i].Requests) != 2 || ctrlRows[i].Requests[0].Key != "host-b:permission:rp1" || ctrlRows[i].Requests[1].Key != "host-b:question:rq1" {
				t.Fatalf("remote requests = %+v", ctrlRows[i].Requests)
			}
		}
	}
	if !foundRemote {
		t.Fatal("expected remote host row in BuildControlList")
	}

	ranked := RankAllWorkspaces(true, workspaces, sessions, []RemoteHost{rh}, t0.Add(time.Hour))
	secs := HomeSections(ranked)
	remoteKey := RemoteHostKey("host-b", "rws-1")
	hv := HomeView(secs, ranked, sessions, map[string]RemoteHost{"host-b": rh}, []string{remoteKey, HomeMoreKey(HomeNeedsYou)})
	foundSub := false
	for _, sec := range hv {
		for _, r := range sec.Rows {
			if r.Sub && r.Key == homeSubKey(remoteKey, "rse-2") && r.Card.Key == "host-b:question:rq1" {
				foundSub = true
			}
		}
	}
	if !foundSub {
		t.Fatal("expected expanded remote sub-row in HomeView")
	}
}

func TestPass4StateParity(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// 1. sessionNeedsInputPtr and sessionWorkingPtr parity vs protocol helpers.
	samples := []protocol.SessionSnapshot{
		{ID: "s0", Status: protocol.SessionStatusIdle},
		{ID: "s1", Status: protocol.SessionStatusRunning},
		{ID: "s2", Status: protocol.SessionStatusInitializing},
		{ID: "s3", Status: protocol.SessionStatusIdle, WaitingOn: &protocol.SessionWaitingOn{Lock: "build"}},
		{ID: "s4", Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "sub1", Status: protocol.ProviderSubagentRunning}}},
		{ID: "s5", Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "sub2", Status: protocol.ProviderSubagentRunning, Dismissed: true}}},
		{ID: "s6", Status: protocol.SessionStatusIdle, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1"}}},
		{ID: "s7", Status: protocol.SessionStatusIdle, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q1"}}},
		{ID: "s8", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionPermission},
		{ID: "s9", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError},
		{ID: "s10", Status: protocol.SessionStatusRunning, Archived: true},
	}
	for i := range samples {
		a := &samples[i]
		if got, want := sessionNeedsInputPtr(a), protocol.SessionNeedsInput(*a); got != want {
			t.Errorf("sessionNeedsInputPtr(%s) = %v, want %v", a.ID, got, want)
		}
		if got, want := sessionWorkingPtr(a), protocol.SessionWorking(*a); got != want {
			t.Errorf("sessionWorkingPtr(%s) = %v, want %v", a.ID, got, want)
		}
		if got, want := sessionAttentionPtr(a), SessionAttention(*a); got != want {
			t.Errorf("sessionAttentionPtr(%s) = %v, want %v", a.ID, got, want)
		}
		if got, want := sessionBucketPtr(a), protocol.SessionStateBucket(*a); got != want {
			t.Errorf("sessionBucketPtr(%s) = %v, want %v", a.ID, got, want)
		}
	}

	// 2. BadgeCount parity across >64 workspaces (multi-word bitset) + pooled scratch reuse.
	_, workspaces, sessions := makeBenchFleet(10, 150, 400)
	wantBadge := 0
	for _, r := range RankWorkspaces(workspaces, sessions, t0) {
		if !r.Workspace.Archived && r.Kind <= AttentionUsageLimited {
			wantBadge++
		}
	}
	for range 3 {
		if got := BadgeCount(workspaces, sessions, t0); got != wantBadge {
			t.Fatalf("BadgeCount = %d, want %d", got, wantBadge)
		}
	}

	// 3. upsertSession O(1) incremental fast path for badgeWSIndex & initNotificationRetirement.
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	initialCount := s.Home.WaitingCount()
	// Update non-attention field in place -> O(1) fast path keeps badge count exact.
	s0 := sessions[3]
	s0.Sequence++
	s0.LastSequence++
	s.upsertSession(s0)
	if got := s.Home.WaitingCount(); got != initialCount {
		t.Fatalf("WaitingCount after non-attention upsert = %d, want %d", got, initialCount)
	}
	// Flip an idle workspace's session to permission-waiting -> badge count increases by 1.
	var idleIdx int = -1
	for i := range workspaces {
		if workspaces[i].Archived || workspaces[i].IsSnoozed(time.Now()) {
			continue
		}
		wsHasWaiting := false
		sessIdx := -1
		for j := range sessions {
			if sessions[j].WorkspaceID == workspaces[i].ID && !sessions[j].Archived {
				if sessIdx < 0 {
					sessIdx = j
				}
				if SessionAttention(sessions[j]) <= AttentionUsageLimited {
					wsHasWaiting = true
				}
			}
		}
		if !wsHasWaiting && sessIdx >= 0 {
			idleIdx = sessIdx
			break
		}
	}
	if idleIdx < 0 {
		t.Fatal("expected an idle non-archived workspace")
	}
	flipped := s.Sessions.GetUntracked()[idleIdx]
	flipped.AttentionRequired = true
	flipped.AttentionReason = protocol.AttentionPermission
	flipped.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "perm-new", CreatedAt: time.Now()}}
	s.upsertSession(flipped)
	if got := s.Home.WaitingCount(); got != initialCount+1 {
		t.Fatalf("WaitingCount after permission upsert = %d, want %d", got, initialCount+1)
	}
	// Clear attention -> badge count returns to initialCount.
	flipped.AttentionRequired = false
	flipped.AttentionReason = ""
	flipped.PendingPermissions = nil
	s.upsertSession(flipped)
	if got := s.Home.WaitingCount(); got != initialCount {
		t.Fatalf("WaitingCount after clearing permission = %d, want %d", got, initialCount)
	}

	// 4. lowerQueryMatcher & hasNonASCIIByte SWAR parity.
	longASCII := strings.Repeat("abcdef0123456789", 4)
	longUnicode := longASCII + "日本語" + longASCII
	if hasNonASCIIByte(longASCII) {
		t.Fatal("hasNonASCIIByte(longASCII) = true, want false")
	}
	if !hasNonASCIIByte(longUnicode) {
		t.Fatal("hasNonASCIIByte(longUnicode) = false, want true")
	}
	for _, hay := range []string{"", "Summary Output", longASCII + "Kelvin \u212a end", longASCII + "Long \u017f end", longUnicode} {
		for _, q := range []string{"", "summary", "k", "s", "end", "f012345", "日本語", "missing"} {
			got := newLowerQueryMatcher(q).matches(hay)
			want := strings.Contains(strings.ToLower(hay), q)
			if got != want {
				t.Errorf("lowerQueryMatcher(%q).matches(%q) = %v, want %v", q, hay, got, want)
			}
		}
	}

	// 5. sameTurnDiffs pointer fast path and content diff.
	turns := []TurnDiff{{TurnID: "t1", Number: 1, Prompt: "hi", FromRef: "a", ToRef: "b"}}
	if !sameTurnDiffs(turns, turns) {
		t.Fatal("sameTurnDiffs identical slice = false")
	}
	cloned := append([]TurnDiff(nil), turns...)
	if !sameTurnDiffs(turns, cloned) {
		t.Fatal("sameTurnDiffs cloned slice = false")
	}
	cloned[0].ToRef = "c"
	if sameTurnDiffs(turns, cloned) {
		t.Fatal("sameTurnDiffs mutated slice = true")
	}

	// 6. SubagentTimelineSignal struct key prevents delimiter collision.
	sigA := s.SubagentTimelineSignal("a\x00b", "c")
	sigB := s.SubagentTimelineSignal("a", "b\x00c")
	if sigA == sigB {
		t.Fatal("SubagentTimelineSignal collided on NUL-containing IDs")
	}
}

func BenchmarkSearchMatches_ASCII(b *testing.B) {
	_, workspaces, _ := makeBenchFleet(10, 200, 0)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		matched := 0
		for i := range workspaces {
			w := &workspaces[i]
			if SearchMatches("feat/task-15 workspace", w.Title, w.Branch, w.Cwd, w.Comment) {
				matched++
			}
		}
		if matched == 0 {
			b.Fatal("expected matches")
		}
	}
}

func BenchmarkSearchMatches_Unicode(b *testing.B) {
	fields := [][3]string{
		{"Café API review", "feat/cafe-1", "修复搜索和缓存"},
		{"Task cleanup", "feat/task-2", "Regular English summary"},
		{"Résumé builder", "feat/resume", "日本語テキスト"},
		{"Dashboard perf", "perf/ui", "Zero alloc search"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		matched := 0
		for i := range fields {
			if SearchMatches("CAFE 搜索", fields[i][0], fields[i][1], fields[i][2]) {
				matched++
			}
		}
		if matched != 1 {
			b.Fatalf("matched = %d, want 1", matched)
		}
	}
}

func BenchmarkWorkspaceSearchMatches_200WS_500Sessions(b *testing.B) {
	projects, workspaces, sessions := makeBenchFleet(10, 200, 500)
	projName := make(map[string]string, len(projects))
	for _, p := range projects {
		projName[p.ID] = p.Name
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		matched := 0
		for i := range workspaces {
			w := workspaces[i]
			if WorkspaceSearchMatches("claude-sonnet ws-15", w, projName[w.ProjectID], sessions) {
				matched++
			}
		}
		if matched == 0 {
			b.Fatal("expected matches")
		}
	}
}

func BenchmarkSidebarSections_ProjectWithQuery_200WS_500Sessions(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, sessions := makeBenchFleet(10, 200, 500)
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	_ = s.Shell.SidebarGrouping.Set(SidebarGroupProject)
	s.SidebarFilter.Set("claude-sonnet ws-1")

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		secs := s.Shell.sidebarSectionsProject()
		if len(secs) == 0 {
			b.Fatal("expected sections")
		}
	}
}

func BenchmarkBuildWorkspaceTimelineSections_200WS(b *testing.B) {
	_, workspaces, _ := makeBenchFleet(10, 200, 0)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for i := range workspaces {
		workspaces[i].UpdatedAt = now.Add(-time.Duration(i*3) * time.Hour)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		secs := BuildWorkspaceTimelineSections(workspaces, now)
		if len(secs) == 0 {
			b.Fatal("expected timeline sections")
		}
	}
}

func BenchmarkBrowserConsoleNoteAndBound(b *testing.B) {
	s, _ := newBenchAppState(b)
	tab := s.Browser.OpenTab("ws-1", "http://localhost:3000/app", true, false)
	msgs := []string{
		`{"type":"kaji-console","page":"p1","errors":3,"dark":true}`,
		`{"type":"kaji-console","page":"p1","errors":3,"dark":true}`,
		`{"type":"kaji-design-pick","selector":"main > h1"}`,
		`{"type":"kaji-console","page":"p1","errors":4,"dark":true}`,
	}
	rawEntries := make([]BrowserConsoleEntry, 600)
	for i := range rawEntries {
		lvl := "log"
		switch i % 5 {
		case 1:
			lvl = "info"
		case 2:
			lvl = "warn"
		case 3:
			lvl = "error"
		case 4:
			lvl = "debug"
		}
		rawEntries[i] = BrowserConsoleEntry{
			ID: i + 1,
			BrowserConsoleLogEntry: protocol.BrowserConsoleLogEntry{
				Level:   lvl,
				Message: fmt.Sprintf("Console message number %d from render pipeline", i),
				Source:  "http://localhost:3000/static/bundle.js",
				Line:    100 + i,
			},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		s.Browser.NoteConsole(tab.ID, msgs[i%len(msgs)])
		kept := boundConsole(rawEntries, 0)
		if len(kept) != consoleEntries {
			b.Fatalf("got %d entries", len(kept))
		}
		if i%16 == 0 {
			_ = consoleQuote(kept[len(kept)-20:])
		}
	}
}

func BenchmarkReadMarksHotSet(b *testing.B) {
	s, _ := newBenchAppState(b)
	s.Chat.Read.Set("se-1", 42)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s.Chat.Read.Set("se-1", 42)
		if got := s.Chat.Read.At("se-1"); got != 42 {
			b.Fatalf("got %d", got)
		}
	}
}

func BenchmarkChatUXUploadsAndSessionFolder(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, sessions := makeBenchFleet(10, 200, 500)
	sessions[0].WorkFolder = "/repo/proj-9/wt-199"
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	s.SelectedWorkspaceID.Set("ws-0")
	s.SelectedSessionID.Set("se-0")
	src := strings.Repeat("func exampleLine() { return }\n", 1000) + "uniqueNeedleTargetLine()\n" + strings.Repeat("func afterLine() {}\n", 1000)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if len(s.Chat.Uploads()) != 0 {
			b.Fatal("expected no uploads")
		}
		f := s.SelectedSessionFolder()
		if f.Dir == "" {
			b.Fatal("expected folder")
		}
		if ln := quotedLine(src, "uniqueNeedleTargetLine()"); ln != 1001 {
			b.Fatalf("line = %d, want 1001", ln)
		}
	}
}

func BenchmarkFreezeLayout_200WS_500Sessions(b *testing.B) {
	_, workspaces, sessions := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	frozen := BuildInbox(InboxInput{Workspaces: workspaces, Sessions: sessions, Now: now})
	freshWS := append([]protocol.Workspace(nil), workspaces...)
	freshWS[10].UpdatedAt = now.Add(time.Minute)
	freshWS[20].Archived = true
	fresh := BuildInbox(InboxInput{Workspaces: freshWS, Sessions: sessions, Now: now})

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		shown := FreezeLayout(fresh, frozen)
		_ = PendingWhileFrozen(fresh, shown)
		if len(shown) == 0 {
			b.Fatal("expected shown sections")
		}
	}
}

func TestPass5StateParity(t *testing.T) {
	now := time.Date(2026, 12, 10, 15, 30, 0, 0, time.Local)

	// 1. BuildWorkspaceTimelineSections bucket & order parity.
	wss := []protocol.Workspace{
		{ID: "w-earlier", UpdatedAt: now.AddDate(0, 0, -10)},
		{ID: "w-today-1", UpdatedAt: now.Add(-2 * time.Hour)},
		{ID: "w-today-2", UpdatedAt: now.Add(-10 * time.Minute)},
		{ID: "w-yest", UpdatedAt: now.AddDate(0, 0, -1)},
		{ID: "w-week", UpdatedAt: now.AddDate(0, 0, -4)},
		{ID: "w-zero"},
	}
	secs := BuildWorkspaceTimelineSections(wss, now)
	if len(secs) != 4 {
		t.Fatalf("got %d timeline sections, want 4", len(secs))
	}
	if secs[0].Name != TimelineToday || len(secs[0].Workspaces) != 2 || secs[0].Workspaces[0].ID != "w-today-2" || secs[0].Workspaces[1].ID != "w-today-1" {
		t.Fatalf("unexpected Today section: %+v", secs[0])
	}
	if secs[1].Name != TimelineYesterday || len(secs[1].Workspaces) != 1 || secs[1].Workspaces[0].ID != "w-yest" {
		t.Fatalf("unexpected Yesterday section: %+v", secs[1])
	}
	if secs[2].Name != TimelineWeek || len(secs[2].Workspaces) != 1 || secs[2].Workspaces[0].ID != "w-week" {
		t.Fatalf("unexpected Week section: %+v", secs[2])
	}
	if secs[3].Name != TimelineEarlier || len(secs[3].Workspaces) != 2 || secs[3].Workspaces[0].ID != "w-earlier" || secs[3].Workspaces[1].ID != "w-zero" {
		t.Fatalf("unexpected Earlier section: %+v", secs[3])
	}

	// 2. AttentionSlotState.Cards O(1) upsert fast path & topology change invalidation.
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	_, workspaces, sessions := makeBenchFleet(4, 20, 40)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	s.SelectedWorkspaceID.Set("ws-0")
	s.SelectedSessionID.Set("se-0")
	cards0 := s.Slot.Cards.Get()
	// Upsert an unrelated session -> fast path keeps cards unchanged.
	other := sessions[15]
	other.Sequence++
	s.upsertSession(other)
	cards1 := s.Slot.Cards.Get()
	if len(cards1) != len(cards0) {
		t.Fatalf("cards changed on unrelated upsert: %d vs %d", len(cards1), len(cards0))
	}
	// Move that session into ws-0 with a new permission -> must invalidate fast path and appear in cards.
	other.WorkspaceID = "ws-0"
	other.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "perm-moved", CreatedAt: now}}
	s.upsertSession(other)
	cards2 := s.Slot.Cards.Get()
	if len(cards2) != len(cards0)+1 {
		t.Fatalf("cards after move into selected ws = %d, want %d", len(cards2), len(cards0)+1)
	}

	// 3. CanComplete parity vs completionStamp.
	for i := range workspaces {
		id := workspaces[i].ID
		got := s.Shell.CanComplete(id)
		_, ok := completionStamp(id, s.Sessions.GetUntracked())
		want := ok && !s.Shell.IsCompleted(id)
		if got != want {
			t.Errorf("CanComplete(%s) = %v, want %v", id, got, want)
		}
	}

	// 4. ReviewNotes.Anchored cache hit on unrelated file update and invalidation on noted file update.
	files := []protocol.CheckoutDiffFile{
		{Path: "a.go", Status: "modified", NewContent: "line1\nanchor\nline3\n"},
		{Path: "b.go", Status: "modified", NewContent: "other1\nother2\n"},
	}
	s.DiffFiles.Set(files)
	s.ReviewNotes.apply(protocol.ReviewNotesUpdate{
		WorkspaceID: "ws-0",
		Notes:       []protocol.ReviewNote{{ID: "n1", WorkspaceID: "ws-0", File: "a.go", Side: protocol.ReviewNoteSideNew, StartLine: 1, EndLine: 1, AnchorText: "anchor", Body: "check"}},
	})
	a1 := s.ReviewNotes.Anchored()
	if len(a1) != 1 || a1[0].StartLine != 1 {
		t.Fatalf("initial anchored = %+v", a1)
	}
	// Mutate unrelated b.go -> anchored slice must stay identical.
	files2 := append([]protocol.CheckoutDiffFile(nil), files...)
	files2[1].NewContent = "other1\nchanged\n"
	s.DiffFiles.Set(files2)
	a2 := s.ReviewNotes.Anchored()
	if len(a2) != 1 || a2[0].StartLine != 1 {
		t.Fatalf("anchored after unrelated edit = %+v", a2)
	}
	// Mutate noted a.go so anchor shifts down by 1 line -> must re-anchor.
	files3 := append([]protocol.CheckoutDiffFile(nil), files2...)
	files3[0].NewContent = "inserted\nline1\nanchor\nline3\n"
	s.DiffFiles.Set(files3)
	a3 := s.ReviewNotes.Anchored()
	if len(a3) != 1 || a3[0].StartLine != 2 {
		t.Fatalf("anchored after noted file edit = %+v, want StartLine=2", a3)
	}
}

func TestPass6StateParity(t *testing.T) {
	// 1. clipRunes parity vs rune-slice reference.
	refClip := func(s string, n int) string {
		r := []rune(s)
		if len(r) <= n {
			return s
		}
		return string(r[:n-1]) + "…"
	}
	for _, s := range []string{"", "abc", "abcdef", "日本語テスト文字列", "aé😀bcdef"} {
		for _, n := range []int{1, 2, 3, 5, 8, 20} {
			if got, want := clipRunes(s, n), refClip(s, n); got != want {
				t.Errorf("clipRunes(%q, %d) = %q, want %q", s, n, got, want)
			}
		}
	}

	// 2. quotedLine parity across LF, CRLF, missing, duplicate.
	srcLF := "line1\nmatch\nline3\ndup\ndup\n"
	srcCRLF := strings.ReplaceAll(srcLF, "\n", "\r\n")
	for _, src := range []string{srcLF, srcCRLF} {
		if got := quotedLine(src, "match"); got != 2 {
			t.Errorf("quotedLine(match) = %d, want 2", got)
		}
		if got := quotedLine(src, "dup"); got != 0 {
			t.Errorf("quotedLine(dup) = %d, want 0", got)
		}
		if got := quotedLine(src, "missing"); got != 0 {
			t.Errorf("quotedLine(missing) = %d, want 0", got)
		}
		if got := quotedLine(src, ""); got != 0 {
			t.Errorf("quotedLine(empty) = %d, want 0", got)
		}
	}

	// 3. FreezeLayout preserves frozen order, applies Done/Snoozed immediately, and counts pending.
	_, workspaces, sessions := makeBenchFleet(4, 30, 60)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	// First 10 workspaces are non-archived; freeze on workspaces[2:] and add workspaces[0:2] as fresh active rows.
	frozen := BuildInbox(InboxInput{Workspaces: workspaces[2:], Sessions: sessions, Now: now})
	freshWS := append([]protocol.Workspace(nil), workspaces...)
	freshWS[2].Archived = true
	fresh := BuildInbox(InboxInput{Workspaces: freshWS, Sessions: sessions, Now: now})
	shown := FreezeLayout(fresh, frozen)
	if pending := PendingWhileFrozen(fresh, shown); pending != 2 {
		t.Fatalf("PendingWhileFrozen = %d, want 2", pending)
	}
}

func BenchmarkRemoteHosts_20Hosts(b *testing.B) {
	s, _ := newBenchAppState(b)
	remotes := make(map[string]RemoteHost, 20)
	for i := range 20 {
		id := fmt.Sprintf("host-%02d", i)
		remotes[id] = RemoteHost{
			ID:       id,
			Name:     fmt.Sprintf("BuildHost-%02d", 20-i),
			ServerID: fmt.Sprintf("srv-%02d", i%15),
			Hub:      i%3 == 0,
			Status:   RemoteOnline,
		}
	}
	s.RemoteSessions.Set(remotes)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		list := s.RemoteHosts()
		if len(list) == 0 {
			b.Fatal("expected remote hosts")
		}
	}
}

func BenchmarkControlStateHotReads_200WS_500Sessions(b *testing.B) {
	s, _ := newBenchAppState(b)
	_, workspaces, sessions := makeBenchFleet(10, 200, 500)
	s.CompactLayout.Set(true)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	s.SelectedWorkspaceID.Set("ws-150")
	// Warm the Rows memo once.
	rows := s.Control.Rows.Get()
	if len(rows) == 0 {
		b.Fatal("expected control rows")
	}
	targetKey := rows[len(rows)/2].Key
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, ok := s.Control.Current(); !ok {
			b.Fatal("expected current")
		}
		_ = s.Control.Requests()
		_ = s.Control.Waiting()
		_ = s.Control.WaitingElsewhere()
		if _, ok := s.Control.Row(targetKey); !ok {
			b.Fatal("expected row")
		}
	}
}

func BenchmarkTranslationsText_NoTranslations(b *testing.B) {
	s, _ := newBenchAppState(b)
	msg := "Here is the streaming assistant reply with markdown and details."
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if s.Translations.Text("se-0", "item-123", msg) != msg {
			b.Fatal("unexpected text")
		}
		if s.Translations.Running("se-0", "item-123", msg) || s.Translations.Shown("se-0", "item-123", msg) {
			b.Fatal("unexpected translation state")
		}
	}
}

func BenchmarkDiffFileFingerprint_64KB(b *testing.B) {
	s, _ := newBenchAppState(b)
	body := strings.Repeat("func processRequest(ctx context.Context, id string) error { return nil }\n", 900)
	f := protocol.CheckoutDiffFile{
		Path:       "pkg/handler/server.go",
		Status:     "modified",
		NewContent: body,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		fp := DiffFileFingerprint(f)
		if len(fp) != 40 {
			b.Fatalf("fp len = %d", len(fp))
		}
		if s.DiffReview.Viewed("ws-0", f) || s.DiffReview.Collapsed("ws-0", f) {
			b.Fatal("unexpected viewed/collapsed")
		}
	}
}

func BenchmarkNodesListAndAppendReading_30Nodes(b *testing.B) {
	s, _ := newBenchAppState(b)
	hosts := make([]HostEntry, 30)
	remotes := make(map[string]RemoteHost, 30)
	for i := range 30 {
		id := fmt.Sprintf("h-%02d", i)
		hosts[i] = HostEntry{ID: id, Name: fmt.Sprintf("Node-%02d", i), URL: fmt.Sprintf("ws://192.168.1.%d:6767/ws", 10+i)}
		remotes[id] = RemoteHost{ID: id, Name: hosts[i].Name, ServerID: fmt.Sprintf("srv-%02d", i), Status: RemoteOnline}
	}
	s.Hosts.Set(hosts)
	s.RemoteSessions.Set(remotes)
	readings := make([]float64, NodeHistory)
	for i := range readings {
		readings[i] = float64(i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		nodes := s.Nodes.List()
		if len(nodes) != 30 {
			b.Fatalf("nodes = %d", len(nodes))
		}
		readings = appendReading(readings, float64(i%100))
	}
}

func BenchmarkSideChatsOf_500Sessions(b *testing.B) {
	s, _ := newBenchAppState(b)
	_, workspaces, sessions := makeBenchFleet(10, 200, 500)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	s.SideChatID.Set("se-250")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = s.SideChatsOf("se-0")
		if s.SideChat() == nil {
			b.Fatal("expected side chat")
		}
	}
}

func BenchmarkHomeSections_200WS(b *testing.B) {
	_, workspaces, sessions := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ranked := RankWorkspaces(workspaces, sessions, now)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		secs := HomeSections(ranked)
		if len(secs) == 0 {
			b.Fatal("expected sections")
		}
	}
}

func BenchmarkReadableHostNameAndOnLAN(b *testing.B) {
	hosts := []HostEntry{
		{ID: "h1", Name: "Studio", URL: "ws://192.168.1.20:6767/ws"},
		{ID: "h2", Name: "a1b2c3d4e5f6", URL: "ws://mac-mini.local:6767/ws"},
		{ID: "h3", Name: "", URL: "wss://box.example.com:8443/ws"},
		{ID: "h4", Name: "Workstation", URL: "ws://10.0.0.5:6767/ws"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		lan := 0
		for i := range hosts {
			if ReadableHostName(hosts[i].Name, hosts[i].URL) == "" {
				b.Fatal("empty name")
			}
			if hosts[i].OnLAN() {
				lan++
			}
		}
		if lan != 3 {
			b.Fatalf("lan = %d", lan)
		}
	}
}

func BenchmarkGroupResourceUsage_200WS(b *testing.B) {
	projects, workspaces, _ := makeBenchFleet(20, 200, 0)
	usage := make([]protocol.ResourceUsage, 100)
	for i := range usage {
		usage[i] = protocol.ResourceUsage{
			ID:          fmt.Sprintf("proc-%03d", i),
			WorkspaceID: workspaces[i%len(workspaces)].ID,
			Name:        fmt.Sprintf("worker-%03d", i),
			MemoryBytes: uint64(100+i) << 20,
			CPUPercent:  float64(i % 80),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		groups := GroupResourceUsage(usage, workspaces, projects, ResourceSortMemory)
		if len(groups) == 0 {
			b.Fatal("expected groups")
		}
	}
}

func TestPass7StateParity(t *testing.T) {
	// 1. URLHost parity vs url.Parse across valid, IPv6, userinfo, percent-escaped, empty-port, and invalid URLs.
	rawURLs := []string{
		"",
		"ws://192.168.1.20:6767/ws",
		"ws://[::1]:6767/ws",
		"ws://[::1]/ws",
		"wss://box.example.com:8443/ws?a=1#frag",
		"anytls://edge.example.com:443?daemon=10.0.0.1:6767",
		"http://host:/path",
		"http://user:pass@host.example.com:8080/a",
		"http://[fe80::1%25en0]:8080/path",
		"http://host.example.com/with%20space",
		"http://host:notaport/x",
		"http://host:80:90/x",
		"http://[bad",
		"://missing-scheme",
		"plain-host-without-scheme",
		"http://bad\x00host",
	}
	for _, raw := range rawURLs {
		gotHost, gotHostname, gotOK := URLHost(raw)
		u, err := url.Parse(raw)
		wantOK := err == nil
		if gotOK != wantOK {
			t.Errorf("URLHost(%q) ok=%v, want %v (err=%v)", raw, gotOK, wantOK, err)
			continue
		}
		if wantOK && (gotHost != u.Host || gotHostname != u.Hostname()) {
			t.Errorf("URLHost(%q) = (%q, %q), want (%q, %q)", raw, gotHost, gotHostname, u.Host, u.Hostname())
		}
	}

	// 2. isContainerID parity vs regexp.
	re := regexp.MustCompile(`^[0-9a-f]{12}$`)
	for _, name := range []string{"", "a1b2c3d4e5f6", "0123456789ab", "A1b2c3d4e5f6", "a1b2c3d4e5f", "a1b2c3d4e5f67", "g1b2c3d4e5f6", "studio-mac"} {
		if got, want := isContainerID(name), re.MatchString(name); got != want {
			t.Errorf("isContainerID(%q) = %v, want %v", name, got, want)
		}
	}

	// 3. DiffFileFingerprint parity vs reference sha1.Sum.
	refSHA1 := func(s string) string {
		sum := sha1.Sum([]byte(s))
		return hex.EncodeToString(sum[:])
	}
	for _, f := range []protocol.CheckoutDiffFile{
		{Path: "a.go", Status: "modified", NewContent: "package main\nfunc main() {}\n"},
		{Path: "empty.go", Status: "added", NewContent: ""},
		{Path: "del.go", Status: "deleted", OldContent: "old body\n"},
		{Path: "bin.png", Status: "untracked", Binary: true, Additions: 3, Deletions: 1, Patch: "@@ -1 +1 @@"},
		{Path: "blob.go", Status: "modified", NewBlob: "abc123"},
		{Path: "delblob.go", Status: "deleted", OldBlob: "def456"},
	} {
		var want string
		switch {
		case f.NewBlob != "":
			want = f.NewBlob
		case f.NewContent != "" || (f.Patch == "" && f.Status != "deleted" && !f.Binary && !f.TooLarge && !f.Deferred):
			want = refSHA1("blob " + strconv.Itoa(len(f.NewContent)) + "\x00" + f.NewContent)
		case f.Status == "deleted" && f.OldBlob != "":
			want = "deleted " + f.OldBlob
		case f.Status == "deleted" && f.OldContent != "":
			want = "deleted " + refSHA1("blob "+strconv.Itoa(len(f.OldContent))+"\x00"+f.OldContent)
		default:
			st := f.Status
			if st == "untracked" {
				st = "added"
			}
			want = refSHA1(st + "\x00" + strconv.Itoa(f.Additions) + "\x00" + strconv.Itoa(f.Deletions) + "\x00" + f.Patch)
		}
		if got := DiffFileFingerprint(f); got != want {
			t.Errorf("DiffFileFingerprint(%s) = %q, want %q", f.Path, got, want)
		}
	}

	// 4. appendReading keeps capacity <= NodeHistory and preserves oldest-first order.
	var readings []float64
	for i := 1; i <= NodeHistory+10; i++ {
		readings = appendReading(readings, float64(i))
	}
	if len(readings) != NodeHistory || readings[0] != 11 || readings[NodeHistory-1] != float64(NodeHistory+10) {
		t.Fatalf("appendReading = len %d [%v..%v]", len(readings), readings[0], readings[len(readings)-1])
	}

	// 5. HoldControl preserves prev order and appends new rows stably.
	prev := []ControlRow{{Key: "b"}, {Key: "a"}}
	next := []ControlRow{{Key: "c"}, {Key: "a"}, {Key: "d"}, {Key: "b"}}
	held := HoldControl(prev, next)
	if len(held) != 4 || held[0].Key != "b" || held[1].Key != "a" || held[2].Key != "c" || held[3].Key != "d" {
		t.Fatalf("HoldControl order = %v,%v,%v,%v", held[0].Key, held[1].Key, held[2].Key, held[3].Key)
	}

	// 6. ControlState indexed lookups, SideChatsOf, ChildSessionsOf, ProjectName, RemoteHosts memo.
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	s.CompactLayout.Set(true)
	s.Projects.Set([]protocol.Project{{ID: "p1", Name: "Alpha"}, {ID: "p2", Name: "Beta"}})
	s.Workspaces.Set([]protocol.Workspace{{ID: "w1", ProjectID: "p1", Title: "One"}, {ID: "w2", ProjectID: "p2", Title: "Two"}})
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "s1", WorkspaceID: "w1", Title: "Main"},
		{ID: "s2", WorkspaceID: "w1", ParentSessionID: "s1", Title: "Child"},
		{ID: "s3", WorkspaceID: "w1", SideChatOf: "s1", Title: "Side"},
		{ID: "s4", WorkspaceID: "w2", Title: "Main 2"},
	})
	s.SelectedWorkspaceID.Set("w1")
	if got := s.ProjectName("p2"); got != "Beta" {
		t.Fatalf("ProjectName(p2) = %q", got)
	}
	if kids := s.ChildSessionsOf("s1"); len(kids) != 1 || kids[0].ID != "s2" {
		t.Fatalf("ChildSessionsOf(s1) = %+v", kids)
	}
	if sides := s.SideChatsOf("s1"); len(sides) != 1 || sides[0].ID != "s3" {
		t.Fatalf("SideChatsOf(s1) = %+v", sides)
	}
	if cur, ok := s.Control.Current(); !ok || cur.Workspace.ID != "w1" {
		t.Fatalf("Control.Current() = (%+v, %v)", cur, ok)
	}
	if row, ok := s.Control.MainWorkspaceRow("w2"); !ok || row.Workspace.ID != "w2" {
		t.Fatalf("Control.MainWorkspaceRow(w2) = (%+v, %v)", row, ok)
	}
}
