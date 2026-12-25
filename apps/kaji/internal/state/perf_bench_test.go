package state

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchTimeline(agentID string, turns, rowsPerTurn int) []protocol.TimelineRow {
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
			AgentID:   agentID,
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
				AgentID:   agentID,
				Epoch:     1,
				Sequence:  seq,
				Timestamp: t0.Add(time.Duration(seq) * time.Second),
				Item:      item,
			})
			seq++
		}
		rows = append(rows, protocol.TimelineRow{
			AgentID:   agentID,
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

func makeBenchFleet(nProjects, nWorkspaces, nAgents int) ([]protocol.Project, []protocol.Workspace, []protocol.AgentSnapshot) {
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
	agents := make([]protocol.AgentSnapshot, nAgents)
	for i := 0; i < nAgents; i++ {
		wsIdx := i % nWorkspaces
		wsID := workspaces[wsIdx].ID
		var parentID string
		if i >= nWorkspaces {
			parentID = fmt.Sprintf("ag-%d", i-nWorkspaces)
		}
		status := protocol.AgentStatusIdle
		attn := false
		reason := ""
		var perms []protocol.AgentPermissionRequest
		var quests []protocol.AgentQuestionRequest
		switch i % 10 {
		case 0:
			status = protocol.AgentStatusRunning
			attn = true
			reason = protocol.AttentionPermission
			perms = []protocol.AgentPermissionRequest{{ID: fmt.Sprintf("perm-%d", i), ToolName: "Bash", Command: "go test ./...", CreatedAt: t0.Add(time.Duration(i) * time.Second)}}
		case 1:
			status = protocol.AgentStatusRunning
			attn = true
			reason = "question:clarify"
			quests = []protocol.AgentQuestionRequest{{ID: fmt.Sprintf("q-%d", i), Title: "Choose option", CreatedAt: t0.Add(time.Duration(i) * time.Second)}}
		case 2:
			status = protocol.AgentStatusError
			attn = true
			reason = protocol.AttentionError
		case 3, 4:
			status = protocol.AgentStatusRunning
		case 5, 6:
			status = protocol.AgentStatusIdle
			attn = true
			reason = protocol.AttentionFinished
		}
		agents[i] = protocol.AgentSnapshot{
			ID:                 fmt.Sprintf("ag-%d", i),
			WorkspaceID:        wsID,
			ParentAgentID:      parentID,
			Title:              fmt.Sprintf("Agent %d", i),
			Provider:           "claude",
			Model:              "claude-sonnet",
			Status:             status,
			AttentionRequired:  attn,
			AttentionReason:    reason,
			PendingPermissions: perms,
			PendingQuestions:   quests,
			LastAssistantText:  fmt.Sprintf("Summary output for agent %d in workspace %s", i, wsID),
			LastSequence:       int64(20 + i%50),
			Epoch:              1,
			Sequence:           int64(i + 1),
			UpdatedAt:          t0.Add(time.Duration(i) * time.Second),
		}
	}
	return projects, workspaces, agents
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
	agentID := "ag-0"
	base := makeBenchTimeline(agentID, 100, 20) // 2,000 rows
	lastSeq := base[len(base)-1].Sequence
	s.SelectedAgentID.Set(agentID)
	s.TimelineSignal(agentID).Set(base)
	s.tsync.mu.Lock()
	s.tsync.windows[agentID] = &timelineWindow{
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
			AgentID:  agentID,
			Epoch:    1,
			Sequence: lastSeq,
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				TurnID:    "turn-99",
				Text:      fmt.Sprintf("Streaming response token chunk %d...", i),
				Streaming: i%20 != 19,
			},
		}
		s.applyStreamEvent(protocol.AgentStreamEvent{
			Type:    protocol.StreamTimeline,
			AgentID: agentID,
			Row:     &row,
		})
	}
}

func BenchmarkStreamDeltaIngest_5000DeltasBatch(b *testing.B) {
	for n := 0; n < b.N; n++ {
		b.StopTimer()
		s, cx := newBenchAppState(b)
		agentID := "ag-0"
		base := makeBenchTimeline(agentID, 100, 20) // 2,000 rows
		lastSeq := base[len(base)-1].Sequence
		s.SelectedAgentID.Set(agentID)
		s.TimelineSignal(agentID).Set(base)
		s.tsync.mu.Lock()
		s.tsync.windows[agentID] = &timelineWindow{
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
					AgentID:  agentID,
					Epoch:    1,
					Sequence: lastSeq,
					Item: protocol.TimelineItem{
						Type:      protocol.TimelineAssistantMessage,
						TurnID:    "turn-99",
						Text:      "Settled chunk",
						Streaming: false,
					},
				}
				s.applyStreamEvent(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, AgentID: agentID, Row: &settled})
				lastSeq++
				seq = lastSeq
			}
			row := protocol.TimelineRow{
				AgentID:  agentID,
				Epoch:    1,
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type:      protocol.TimelineAssistantMessage,
					TurnID:    "turn-99",
					Text:      "Streaming token chunk...",
					Streaming: streaming,
				},
			}
			s.applyStreamEvent(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, AgentID: agentID, Row: &row})
		}
		b.StopTimer()
		cx.Dispose()
	}
}

func BenchmarkSubagentStreamDeltaIngest_1000Rows(b *testing.B) {
	s, _ := newBenchAppState(b)
	base := makeBenchTimeline("ag-0", 50, 20) // 1,000 rows
	lastSeq := base[len(base)-1].Sequence
	s.SubagentTimelineSignal("ag-0", "sub-1").Set(base)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		row := protocol.TimelineRow{
			AgentID:  "ag-0",
			Epoch:    1,
			Sequence: lastSeq,
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				Text:      "Subagent token...",
				Streaming: true,
			},
		}
		s.applyStreamEvent(protocol.AgentStreamEvent{
			Type:       protocol.StreamTimeline,
			AgentID:    "ag-0",
			SubagentID: "sub-1",
			Row:        &row,
		})
	}
}

func BenchmarkUpsertAgent_200WS_500Agents(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, agents := makeBenchFleet(10, 200, 500)
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Agents.Set(agents)
	s.SelectedWorkspaceID.Set("ws-0")
	s.SelectedAgentID.Set("ag-0")
	// Mark 50 workspaces completed
	marks := make(map[string]string, 50)
	host := s.ActiveHostID.GetUntracked()
	for i := 100; i < 150; i++ {
		wsID := fmt.Sprintf("ws-%d", i)
		if stamp, ok := completionStamp(wsID, agents); ok {
			marks[hostDraftKey(host, wsID)] = stamp
		}
	}
	_ = s.Shell.completions.Set(marks)
	// Prime Home memos
	_ = s.Home.Sections.Get()
	_ = s.Slot.Cards.Get()

	target := agents[250]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		target.Sequence++
		target.LastSequence++
		target.UpdatedAt = target.UpdatedAt.Add(time.Millisecond)
		s.upsertAgent(target)
	}
}

func BenchmarkSidebarSections_ProjectGrouped_200WS_500Agents(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, agents := makeBenchFleet(10, 200, 500)
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Agents.Set(agents)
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

func BenchmarkInboxSections_200WS_500Agents(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, agents := makeBenchFleet(10, 200, 500)
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Agents.Set(agents)
	_ = s.Shell.SidebarGrouping.Set(SidebarGroupStatus)
	_ = s.Shell.HiddenProvenance.Set([]string{SidebarHideAutomation})
	// Mark idle workspaces completed
	marks := make(map[string]string)
	host := s.ActiveHostID.GetUntracked()
	for i := 0; i < 200; i++ {
		wsID := fmt.Sprintf("ws-%d", i)
		if stamp, ok := completionStamp(wsID, agents); ok {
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

func BenchmarkBuildInbox_WithQuery_200WS_500Agents(b *testing.B) {
	_, workspaces, agents := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	in := InboxInput{
		Workspaces: workspaces,
		Agents:     agents,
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

func BenchmarkHomeView_200WS_500Agents(b *testing.B) {
	_, workspaces, agents := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ranking := RankWorkspaces(workspaces, agents, now)
	sections := HomeSections(ranking)
	expanded := []string{HomeMoreKey(HomeNeedsYou), HomeMoreKey(HomeReady)}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		view := HomeView(sections, ranking, agents, nil, expanded)
		if len(view) == 0 {
			b.Fatal("expected home view")
		}
	}
}

func BenchmarkRankWorkspaces_200WS_500Agents(b *testing.B) {
	_, workspaces, agents := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ranked := RankWorkspaces(workspaces, agents, now)
		if len(ranked) != len(workspaces) {
			b.Fatal("unexpected length")
		}
	}
}

func BenchmarkBadgeCount_200WS_500Agents(b *testing.B) {
	_, workspaces, agents := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if BadgeCount(workspaces, agents, now) == 0 {
			b.Fatal("expected non-zero badge count")
		}
	}
}

func BenchmarkBuildControlList_200WS_500Agents(b *testing.B) {
	_, workspaces, agents := makeBenchFleet(10, 200, 500)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clock := NewTurnClock()
	in := ControlInput{
		Origin:     "local",
		Workspaces: workspaces,
		Agents:     agents,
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

func BenchmarkSwitchWorkspace_200WS_500Agents(b *testing.B) {
	s, _ := newBenchAppState(b)
	projects, workspaces, agents := makeBenchFleet(10, 200, 500)
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Agents.Set(agents)
	s.SelectWorkspace("ws-0")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.SelectWorkspace(workspaces[i%50].ID)
	}
}
