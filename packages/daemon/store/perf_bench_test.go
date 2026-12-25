//go:build !js

package store

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func openBenchStore(b *testing.B) *Store {
	b.Helper()
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	return st
}

// seedRichTimeline seeds an agent with turns*rowsPerTurn timeline rows (realistic mix of
// user messages, assistant messages, and tool calls with payloads) plus touched files.
func seedRichTimeline(b *testing.B, st *Store, agentID, wsID string, turns, toolCallsPerTurn int) (lastSeq int64, midTurnID, midItemID string) {
	b.Helper()
	if _, err := st.SaveWorkspace(protocol.Workspace{
		ID:     wsID,
		Title:  "Feature Worktree",
		Branch: "feat/perf-audit",
		Cwd:    "/repo/worktree",
	}); err != nil {
		b.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{
		ID:          agentID,
		WorkspaceID: wsID,
		Cwd:         "/repo/worktree",
		Title:       "Optimize SQLite store",
		Provider:    "claude",
	}); err != nil {
		b.Fatal(err)
	}

	toolOutput := strings.Repeat("line of realistic tool output from test runner and compiler diagnostics\n", 16)
	midTurn := turns / 2

	for t := 1; t <= turns; t++ {
		turnID := fmt.Sprintf("turn-%04d", t)
		uID := fmt.Sprintf("msg-user-%04d", t)
		if t == midTurn {
			midTurnID = turnID
			midItemID = uID
		}
		r, err := st.AppendTimelineRow(agentID, 1, protocol.TimelineItem{
			Type:   protocol.TimelineUserMessage,
			ID:     uID,
			TurnID: turnID,
			Text:   fmt.Sprintf("Please inspect module %04d and optimize query latency in packages/daemon/store", t),
		})
		if err != nil {
			b.Fatal(err)
		}
		lastSeq = r.Sequence

		for c := 0; c < toolCallsPerTurn; c++ {
			detailType := protocol.ToolDetailRead
			toolName := "Read"
			filePath := fmt.Sprintf("/repo/worktree/src/pkg%02d/file%03d.go", c%10, (t*7+c)%200)
			if c == 0 {
				detailType = protocol.ToolDetailEdit
				toolName = "Edit"
			}
			r, err = st.AppendTimelineRow(agentID, 1, protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ID:         fmt.Sprintf("tool-%04d-%02d", t, c),
				TurnID:     turnID,
				CallID:     fmt.Sprintf("call-%04d-%02d", t, c),
				ToolName:   toolName,
				ToolStatus: protocol.ToolCallCompleted,
				Detail: &protocol.ToolCallDetail{
					Type:        detailType,
					Description: fmt.Sprintf("Inspect and update %s", filePath),
					FilePath:    filePath,
					Output:      toolOutput,
				},
			})
			if err != nil {
				b.Fatal(err)
			}
			lastSeq = r.Sequence
		}

		r, err = st.AppendTimelineRow(agentID, 1, protocol.TimelineItem{
			Type:   protocol.TimelineAssistantMessage,
			ID:     fmt.Sprintf("msg-asst-%04d", t),
			TurnID: turnID,
			Text:   fmt.Sprintf("Completed pass %04d: optimized index coverage and reduced allocations across store queries.", t),
		})
		if err != nil {
			b.Fatal(err)
		}
		lastSeq = r.Sequence
	}
	return lastSeq, midTurnID, midItemID
}

func BenchmarkAppendTimelineRow_Message(b *testing.B) {
	st := openBenchStore(b)
	// Seed 100 turns * 10 rows = 1,000 rows and ~100 agent_files entries.
	seedRichTimeline(b, st, "ag-1", "ws-1", 100, 8)
	item := protocol.TimelineItem{
		Type:   protocol.TimelineAssistantMessage,
		TurnID: "turn-bench",
		Text:   "Added composite index on timeline_rows and verified query plan uses covering B-tree seek.",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		item.ID = fmt.Sprintf("bench-msg-%d", i)
		if _, err := st.AppendTimelineRow("ag-1", 1, item); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppendTimelineRow_Streaming(b *testing.B) {
	st := openBenchStore(b)
	seedRichTimeline(b, st, "ag-1", "ws-1", 100, 8)
	item := protocol.TimelineItem{
		Type:      protocol.TimelineAssistantMessage,
		TurnID:    "turn-stream",
		Text:      "Thinking about ",
		Streaming: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.AppendTimelineRow("ag-1", 1, item); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUpdateTimelineRow_Streaming(b *testing.B) {
	st := openBenchStore(b)
	seedRichTimeline(b, st, "ag-1", "ws-1", 100, 8)
	row, err := st.AppendTimelineRow("ag-1", 1, protocol.TimelineItem{
		Type:      protocol.TimelineAssistantMessage,
		ID:        "stream-1",
		TurnID:    "turn-stream",
		Text:      "Initial chunk",
		Streaming: true,
	})
	if err != nil {
		b.Fatal(err)
	}
	payload := strings.Repeat("token chunk text ", 40)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		row.Item.Text = payload
		if err := st.UpdateTimelineRow(row); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUpdateTimelineRow_Settled(b *testing.B) {
	st := openBenchStore(b)
	seedRichTimeline(b, st, "ag-1", "ws-1", 100, 8)
	row, err := st.AppendTimelineRow("ag-1", 1, protocol.TimelineItem{
		Type:      protocol.TimelineAssistantMessage,
		ID:        "stream-settle",
		TurnID:    "turn-stream",
		Text:      "Final settled message text for search indexing benchmark.",
		Streaming: false,
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		row.Item.Text = fmt.Sprintf("Final settled message revision %d with searchable keywords.", i)
		if err := st.UpdateTimelineRow(row); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUpdateTimelineRow_ToolRead(b *testing.B) {
	st := openBenchStore(b)
	seedRichTimeline(b, st, "ag-1", "ws-1", 100, 8)
	row, err := st.AppendTimelineRow("ag-1", 1, protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ID:         "tool-read-1",
		TurnID:     "turn-stream",
		CallID:     "call-read-1",
		ToolName:   "Read",
		ToolStatus: protocol.ToolCallRunning,
		Detail: &protocol.ToolCallDetail{
			Type:     protocol.ToolDetailRead,
			FilePath: "/repo/worktree/src/main.go",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	row.Item.ToolStatus = protocol.ToolCallCompleted
	row.Item.Detail.Output = strings.Repeat("package main\n", 50)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.UpdateTimelineRow(row); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFetchTimeline(b *testing.B) {
	st := openBenchStore(b)
	seedRichTimeline(b, st, "ag-1", "ws-1", 200, 13) // 3,000 rows
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, _, _, err := st.FetchTimeline("ag-1", 1500, 200, false)
		if err != nil || len(rows) != 200 {
			b.Fatalf("len=%d err=%v", len(rows), err)
		}
	}
}

func BenchmarkFetchTimelineTail_WholeTurns(b *testing.B) {
	st := openBenchStore(b)
	// 200 turns * 15 rows = 3,000 rows; limit=40 splits inside a turn so extendToTurnStart runs.
	seedRichTimeline(b, st, "ag-1", "ws-1", 200, 13)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, hasOlder, err := st.FetchTimelineTail("ag-1", 40, true)
		if err != nil || !hasOlder || len(rows) < 40 {
			b.Fatalf("len=%d hasOlder=%v err=%v", len(rows), hasOlder, err)
		}
	}
}

func BenchmarkListTimelinePrompts(b *testing.B) {
	st := openBenchStore(b)
	seedRichTimeline(b, st, "ag-1", "ws-1", 200, 13) // 3,000 rows, 200 user prompts
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		prompts, err := st.ListTimelinePrompts("ag-1")
		if err != nil || len(prompts) != 200 {
			b.Fatalf("prompts=%d err=%v", len(prompts), err)
		}
	}
}

func BenchmarkTurnRows(b *testing.B) {
	st := openBenchStore(b)
	_, midTurnID, _ := seedRichTimeline(b, st, "ag-1", "ws-1", 200, 13) // 3,000 rows
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := st.TurnRows("ag-1", midTurnID)
		if err != nil || len(rows) != 15 {
			b.Fatalf("rows=%d err=%v", len(rows), err)
		}
	}
}

func BenchmarkFindTimelineRowByItemID(b *testing.B) {
	st := openBenchStore(b)
	_, _, midItemID := seedRichTimeline(b, st, "ag-1", "ws-1", 200, 13) // 3,000 rows
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, ok, err := st.FindTimelineRowByItemID("ag-1", midItemID)
		if err != nil || !ok {
			b.Fatalf("ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkFirstExchange(b *testing.B) {
	st := openBenchStore(b)
	seedRichTimeline(b, st, "ag-1", "ws-1", 200, 13) // 3,000 rows
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, r, err := st.FirstExchange("ag-1")
		if err != nil || p == "" || r == "" {
			b.Fatalf("p=%q r=%q err=%v", p, r, err)
		}
	}
}

func BenchmarkTimelineHeadSeqAndHasAfter(b *testing.B) {
	st := openBenchStore(b)
	lastSeq, _, _ := seedRichTimeline(b, st, "ag-1", "ws-1", 200, 13)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		head, err := st.TimelineHeadSeq("ag-1")
		if err != nil || head != lastSeq {
			b.Fatalf("head=%d err=%v", head, err)
		}
		newer, err := st.HasTimelineRowsAfter("ag-1", lastSeq)
		if err != nil || newer {
			b.Fatalf("newer=%v err=%v", newer, err)
		}
	}
}

func BenchmarkSaveSession_UnchangedTitle(b *testing.B) {
	st := openBenchStore(b)
	ws, err := st.SaveWorkspace(protocol.Workspace{
		ID:     "ws-1",
		Title:  "Main Worktree",
		Branch: "feat/fast-store",
		Cwd:    "/repo/main",
	})
	if err != nil {
		b.Fatal(err)
	}
	ag, err := st.SaveSession(protocol.SessionSnapshot{
		ID:          "ag-1",
		WorkspaceID: ws.ID,
		Cwd:         ws.Cwd,
		Title:       "Refactor store",
		Provider:    "claude",
		Status:      protocol.SessionStatusRunning,
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ag.LastSequence = int64(i)
		if _, err := st.SaveSession(ag); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSaveWorkspace_ManyAgents(b *testing.B) {
	st := openBenchStore(b)
	// Seed 20 workspaces and 400 total agents (20 per workspace).
	var targetWS protocol.Workspace
	for w := 0; w < 20; w++ {
		ws, err := st.SaveWorkspace(protocol.Workspace{
			ID:        fmt.Sprintf("ws-%02d", w),
			ProjectID: "proj-1",
			Title:     fmt.Sprintf("Workspace %02d", w),
			Branch:    fmt.Sprintf("feat/ws-%02d", w),
			Cwd:       fmt.Sprintf("/repo/ws-%02d", w),
		})
		if err != nil {
			b.Fatal(err)
		}
		if w == 0 {
			targetWS = ws
		}
		for a := 0; a < 20; a++ {
			if _, err := st.SaveSession(protocol.SessionSnapshot{
				ID:          fmt.Sprintf("ag-%02d-%02d", w, a),
				WorkspaceID: ws.ID,
				Cwd:         ws.Cwd,
				Title:       fmt.Sprintf("Session %02d-%02d", w, a),
				Provider:    "claude",
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		targetWS.Comment = fmt.Sprintf("status update %d", i)
		if _, err := st.SaveWorkspace(targetWS); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetWorkspace(b *testing.B) {
	st := openBenchStore(b)
	for i := 0; i < 200; i++ {
		if _, err := st.SaveWorkspace(protocol.Workspace{
			ID:        fmt.Sprintf("ws-%03d", i),
			ProjectID: "proj-1",
			Title:     fmt.Sprintf("Workspace %03d", i),
			Branch:    fmt.Sprintf("feat/branch-%03d", i),
			Cwd:       fmt.Sprintf("/repo/ws-%03d", i),
			LabelIDs:  []string{"lbl-1", "lbl-2"},
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ws, ok, err := st.GetWorkspace("ws-100")
		if err != nil || !ok || ws.ID != "ws-100" {
			b.Fatalf("ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkGetSession(b *testing.B) {
	st := openBenchStore(b)
	for i := 0; i < 200; i++ {
		if _, err := st.SaveSession(protocol.SessionSnapshot{
			ID:          fmt.Sprintf("ag-%03d", i),
			WorkspaceID: "ws-1",
			Cwd:         "/repo/ws-1",
			Title:       fmt.Sprintf("Session %03d", i),
			Provider:    "claude",
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ag, ok, err := st.GetSession("ag-100")
		if err != nil || !ok || ag.ID != "ag-100" {
			b.Fatalf("ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkListSessions_ByWorkspace(b *testing.B) {
	st := openBenchStore(b)
	for w := 0; w < 50; w++ {
		for a := 0; a < 10; a++ {
			if _, err := st.SaveSession(protocol.SessionSnapshot{
				ID:          fmt.Sprintf("ag-%02d-%02d", w, a),
				WorkspaceID: fmt.Sprintf("ws-%02d", w),
				Cwd:         "/repo",
				Title:       fmt.Sprintf("Session %d", a),
				Archived:    a >= 5,
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListSessions("ws-25", false)
		if err != nil || len(list) != 5 {
			b.Fatalf("len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkListWorkspaces_Active(b *testing.B) {
	st := openBenchStore(b)
	for i := 0; i < 400; i++ {
		if _, err := st.SaveWorkspace(protocol.Workspace{
			ID:        fmt.Sprintf("ws-%03d", i),
			ProjectID: "proj-1",
			Title:     fmt.Sprintf("Workspace %03d", i),
			Cwd:       fmt.Sprintf("/repo/ws-%03d", i),
			Archived:  i >= 40,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListWorkspaces(false)
		if err != nil || len(list) != 40 {
			b.Fatalf("len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkListBots_WithItems(b *testing.B) {
	st := openBenchStore(b)
	for i := 0; i < 30; i++ {
		botID := fmt.Sprintf("bot-%02d", i)
		if _, err := st.SaveBot(protocol.Bot{
			ID:     botID,
			Handle: fmt.Sprintf("handle-%02d", i),
			Name:   fmt.Sprintf("Bot %02d", i),
		}); err != nil {
			b.Fatal(err)
		}
		for j := 0; j < 60; j++ {
			status := protocol.BotItemClosed
			if j%5 == 0 {
				status = protocol.BotItemNeedsYou
			} else if j%3 == 0 {
				status = protocol.BotItemInProgress
			}
			if _, err := st.SaveBotItem(protocol.BotItem{
				ID:     fmt.Sprintf("item-%02d-%03d", i, j),
				BotID:  botID,
				Title:  "Work item payload " + strings.Repeat("x", 200),
				Status: status,
			}); err != nil {
				b.Fatal(err)
			}
		}
		for j := 0; j < 15; j++ {
			status := protocol.BotSuggestionOpen
			if j%2 == 0 {
				status = protocol.BotSuggestionDismissed
			}
			if _, err := st.SaveBotSuggestion(protocol.BotSuggestion{
				ID:     fmt.Sprintf("sug-%02d-%02d", i, j),
				BotID:  botID,
				Title:  "Suggestion",
				Status: status,
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bots, err := st.ListBots()
		if err != nil || len(bots) != 30 {
			b.Fatalf("len=%d err=%v", len(bots), err)
		}
	}
}

func BenchmarkSaveBotItem(b *testing.B) {
	st := openBenchStore(b)
	if _, err := st.SaveBot(protocol.Bot{ID: "bot-1", Handle: "bot1", Name: "Bot 1"}); err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		if _, err := st.SaveBotItem(protocol.BotItem{
			ID:     fmt.Sprintf("seed-item-%04d", i),
			BotID:  "bot-1",
			Title:  "Seed item",
			Status: protocol.BotItemClosed,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.SaveBotItem(protocol.BotItem{
			ID:     fmt.Sprintf("bench-item-%d", i),
			BotID:  "bot-1",
			Title:  "Bench item",
			Status: protocol.BotItemInProgress,
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSearchText_FTS(b *testing.B) {
	st := openBenchStore(b)
	sessionIDs := make([]string, 0, 40)
	for a := 0; a < 40; a++ {
		agID := fmt.Sprintf("ag-%02d", a)
		sessionIDs = append(sessionIDs, agID)
		if _, err := st.SaveSession(protocol.SessionSnapshot{
			ID:       agID,
			Title:    fmt.Sprintf("Session work %02d", a),
			Provider: "claude",
		}); err != nil {
			b.Fatal(err)
		}
		for m := 0; m < 50; m++ {
			txt := fmt.Sprintf("Standard log message number %d for session %02d processing routine work.", m, a)
			if a == 17 && m == 25 {
				txt = "Found critical deadlock in websocket reconnection handshake handler."
			}
			if _, err := st.AppendTimelineRow(agID, 1, protocol.TimelineItem{
				Type: protocol.TimelineAssistantMessage,
				Text: txt,
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	q := SearchTextQuery{
		SessionIDs: sessionIDs,
		Terms:      []string{protocol.NormalizeSearchText("reconnection")},
		Limit:      20,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, _, err := st.SearchText(q)
		if err != nil || len(hits) != 1 {
			b.Fatalf("hits=%d err=%v", len(hits), err)
		}
	}
}

func BenchmarkSessionFiles_Prefix(b *testing.B) {
	st := openBenchStore(b)
	sessionIDs := make([]string, 0, 30)
	now := time.Now().UTC()
	for a := 0; a < 30; a++ {
		agID := fmt.Sprintf("ag-%02d", a)
		sessionIDs = append(sessionIDs, agID)
		if _, err := st.SaveSession(protocol.SessionSnapshot{
			ID:          agID,
			WorkspaceID: "ws-1",
			Cwd:         "/repo",
			Title:       "Files bench",
		}); err != nil {
			b.Fatal(err)
		}
		row, err := st.AppendTimelineRow(agID, 1, protocol.TimelineItem{
			Type: protocol.TimelineUserMessage,
			Text: "Edit files",
		})
		if err != nil {
			b.Fatal(err)
		}
		paths := make([]string, 0, 100)
		for f := 0; f < 100; f++ {
			dir := "packages/web/src"
			if f < 5 {
				dir = "packages/daemon/store"
			}
			paths = append(paths, fmt.Sprintf("%s/file_%02d_%03d.go", dir, a, f))
		}
		if err := st.RecordSessionFiles(agID, row.Sequence, now, paths, protocol.SessionFileSourceDiff); err != nil {
			b.Fatal(err)
		}
	}
	q := SessionFilesQuery{
		SessionIDs: sessionIDs,
		Patterns:   []string{"packages/daemon/store/**"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := st.SessionFiles(q)
		if err != nil || len(got) != 150 {
			b.Fatalf("got=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkPrincipalForCredential(b *testing.B) {
	st := openBenchStore(b)
	const cred = "kaji-secret-token-benchmark-1234567890"
	if err := st.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-1",
		Name:        "Benchmark Device",
		Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead},
		CreatedAt:   time.Now().UTC(),
	}, cred); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, ok, err := st.PrincipalForCredential(cred)
		if err != nil || !ok || p.ID != "pr-1" {
			b.Fatalf("ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkConcurrentReadsDuringWrites(b *testing.B) {
	st := openBenchStore(b)
	seedRichTimeline(b, st, "ag-1", "ws-1", 100, 8)
	streamRow, err := st.AppendTimelineRow("ag-1", 1, protocol.TimelineItem{
		Type:      protocol.TimelineAssistantMessage,
		ID:        "stream-conc",
		TurnID:    "turn-conc",
		Text:      "Streaming...",
		Streaming: true,
	})
	if err != nil {
		b.Fatal(err)
	}

	var stop atomic.Bool
	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		n := 0
		for !stop.Load() {
			n++
			r := streamRow
			r.Item.Text = fmt.Sprintf("Streaming token chunk %d", n)
			_ = st.UpdateTimelineRow(r)
		}
	}()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, _, err := st.FetchTimelineTail("ag-1", 30, true); err != nil {
				b.Error(err)
				return
			}
			if _, ok, err := st.GetWorkspace("ws-1"); err != nil || !ok {
				b.Errorf("ws ok=%v err=%v", ok, err)
				return
			}
		}
	})
	b.StopTimer()
	stop.Store(true)
	writerWG.Wait()
}

func TestExplainQueryPlans(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	queries := []struct {
		name string
		sql  string
		args []any
	}{
		{"ListTimelinePrompts", `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND item_type = 'user_message' ORDER BY seq ASC`, []any{"ag-1"}},
		{"TurnRows", `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND turn_id = ? ORDER BY seq ASC`, []any{"ag-1", "t1"}},
		{"TurnRows_WithNotEmpty", `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND turn_id != '' AND turn_id = ? AND +retired = 0 ORDER BY seq ASC`, []any{"ag-1", "t1"}},
		{"FindTimelineByItemID", `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND item_id = ? ORDER BY seq DESC LIMIT 1`, []any{"ag-1", "i1"}},
		{"FindTimelineByItemID_WithNotEmpty", `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND item_id != '' AND item_id = ? ORDER BY seq DESC LIMIT 1`, []any{"ag-1", "i1"}},
		{"FirstUserItem", `SELECT item_json FROM timeline_rows WHERE session_id = ? AND item_type = 'user_message' ORDER BY seq ASC LIMIT 1`, []any{"ag-1"}},
		{"FirstExchangeReplies_WithNotEmpty", `SELECT item_json FROM timeline_rows WHERE session_id = ? AND turn_id != '' AND turn_id = ? AND item_type = 'assistant_message' ORDER BY seq ASC`, []any{"ag-1", "t1"}},
		{"ListSessionsByWSActive", `SELECT id, workspace_id, cwd, data FROM sessions WHERE workspace_id = ? AND archived = 0 ORDER BY updated_at DESC`, []any{"ws-1"}},
		{"ListWorkspacesActive", `SELECT id, project_id, cwd, data FROM workspaces WHERE archived = 0 ORDER BY updated_at DESC`, nil},
		{"ListBotItemCounts", `SELECT bot_id, SUM(CASE WHEN status = 'needs_you' THEN 1 ELSE 0 END), COUNT(*) FROM bot_items WHERE status != 'closed' GROUP BY bot_id`, nil},
		{"ListBotSugCounts", `SELECT bot_id, COUNT(*) FROM bot_suggestions WHERE status = 'open' GROUP BY bot_id`, nil},
		{"MaxBotItemNum", `SELECT COALESCE(MAX(number), 0) FROM bot_items WHERE bot_id = ?`, []any{"b1"}},
		{"SearchTextFTS", `WITH hits AS MATERIALIZED (SELECT s.session_id, s.seq, s.kind, s.ts FROM session_search_fts f CROSS JOIN session_search_text s ON s.rowid = f.rowid WHERE session_search_fts MATCH ? AND s.session_id IN (?,?) AND instr(s.text, ?) > 0), page AS (SELECT h.session_id, h.seq, h.kind, h.ts, titled.session_id IS NOT NULL AS titled FROM hits h LEFT JOIN (SELECT DISTINCT session_id FROM hits WHERE kind = 'title') titled ON titled.session_id = h.session_id ORDER BY titled DESC, h.kind = 'title' DESC, h.ts DESC, h.seq DESC LIMIT ? OFFSET ?) SELECT p.session_id, p.seq, p.kind, p.ts, COALESCE(t.item_json, '') FROM page p LEFT JOIN timeline_rows t ON p.kind != 'title' AND t.session_id = p.session_id AND t.seq = p.seq ORDER BY p.titled DESC, p.kind = 'title' DESC, p.ts DESC, p.seq DESC`, []any{`"reconnection"`, "ag-1", "ag-2", "reconnection", 21, 0}},
		{"SessionFilesPrefix", `SELECT session_id, workspace_id, path, turn_seq, ts, source FROM session_files WHERE ((path >= ? AND path < ?)) AND session_id IN (?,?) ORDER BY ts DESC, turn_seq DESC`, []any{"packages/daemon/store/", "packages/daemon/store0", "ag-1", "ag-2"}},
		{"DeleteSessionFileTool", `DELETE FROM session_files WHERE session_id = ? AND turn_seq = ? AND source = ?`, []any{"ag-1", 1, "tool"}},
	}
	for _, q := range queries {
		rows, err := st.roDB().Query("EXPLAIN QUERY PLAN "+q.sql, q.args...)
		if err != nil {
			t.Errorf("%s: %v", q.name, err)
			continue
		}
		t.Logf("=== %s ===", q.name)
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			t.Logf("  %s", detail)
		}
		rows.Close()
	}
}

func TestLegacyTimelineColumnsMigrationAndCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	// Create a legacy database with old timeline_rows schema (no item_type, turn_id, item_id columns).
	rawStore, err := openDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawStore.db.Exec(`
		CREATE TABLE timeline_rows (
			session_id TEXT NOT NULL,
			epoch INTEGER NOT NULL,
			seq INTEGER NOT NULL,
			retired INTEGER NOT NULL DEFAULT 0,
			ts INTEGER NOT NULL,
			item_json TEXT NOT NULL,
			PRIMARY KEY (session_id, seq)
		);
		INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json) VALUES
			('ag-legacy', 1, 1, 0, 1000, '{"type":"user_message","id":"u1","turnId":"t1","text":"hello legacy"}'),
			('ag-legacy', 1, 2, 0, 2000, '{"type":"assistant_message","id":"a1","turnId":"t1","text":"hi back"}'),
			('ag-legacy', 1, 3, 0, 3000, '{"type":"user_message","id":"u2","turnId":"t2","text":"second"}');
	`); err != nil {
		t.Fatal(err)
	}
	if err := rawStore.Close(); err != nil {
		t.Fatal(err)
	}

	// Open normally — migration must add columns and backfill from item_json.
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	prompts, err := st.ListTimelinePrompts("ag-legacy")
	if err != nil || len(prompts) != 2 || prompts[0].Item.Text != "hello legacy" || prompts[1].Item.Text != "second" {
		t.Fatalf("legacy prompts: %+v err=%v", prompts, err)
	}
	turnRows, err := st.TurnRows("ag-legacy", "t1")
	if err != nil || len(turnRows) != 2 {
		t.Fatalf("legacy turnRows: %+v err=%v", turnRows, err)
	}
	found, ok, err := st.FindTimelineRowByItemID("ag-legacy", "u2")
	if err != nil || !ok || found.Sequence != 3 {
		t.Fatalf("legacy findByItemID: %+v ok=%v err=%v", found, ok, err)
	}
	p, r, err := st.FirstExchange("ag-legacy")
	if err != nil || p != "hello legacy" || r != "hi back" {
		t.Fatalf("legacy FirstExchange: p=%q r=%q err=%v", p, r, err)
	}

	// Verify workspace title change still propagates to agent search index, while non-title updates remain isolated.
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", Title: "Alpha", Branch: "main", Cwd: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "ag-1", WorkspaceID: "ws-1", Cwd: "/repo", Title: "Task"}); err != nil {
		t.Fatal(err)
	}
	ws.Title = "Zephyr"
	if _, err := st.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	hits, _, err := st.SearchText(SearchTextQuery{SessionIDs: []string{"ag-1"}, Terms: []string{"zephyr"}})
	if err != nil || len(hits) != 1 || hits[0].SessionID != "ag-1" {
		t.Fatalf("renamed workspace title not propagated to agent search index: %+v err=%v", hits, err)
	}

	// Verify PrincipalForCredential cache invalidation on SavePrincipal and RevokePrincipal.
	const tok = "secret-token-cache-test"
	pr := protocol.AccessPrincipal{ID: "p-1", Name: "Orig", Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead}, CreatedAt: time.Now().UTC()}
	if err := st.CreatePrincipal(pr, tok); err != nil {
		t.Fatal(err)
	}
	gotP, ok, err := st.PrincipalForCredential(tok)
	if err != nil || !ok || gotP.Name != "Orig" {
		t.Fatalf("initial principal: %+v ok=%v err=%v", gotP, ok, err)
	}
	// Mutating returned slice must not corrupt cache.
	gotP.Permissions[0] = protocol.PermDaemonManage
	gotP2, _, _ := st.PrincipalForCredential(tok)
	if gotP2.Permissions[0] != protocol.PermDaemonRead {
		t.Fatalf("cache was mutated via caller slice: %+v", gotP2.Permissions)
	}
	pr.Name = "Renamed"
	if err := st.SavePrincipal(pr); err != nil {
		t.Fatal(err)
	}
	gotP3, ok, err := st.PrincipalForCredential(tok)
	if err != nil || !ok || gotP3.Name != "Renamed" {
		t.Fatalf("updated principal not seen after SavePrincipal: %+v ok=%v err=%v", gotP3, ok, err)
	}
	if _, err := st.RevokePrincipal("p-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.PrincipalForCredential(tok); err != nil || ok {
		t.Fatalf("revoked principal still cached: ok=%v err=%v", ok, err)
	}

	// Verify ListBots counts match GetBot counts exactly.
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("bot-%d", i)
		if _, err := st.SaveBot(protocol.Bot{ID: id, Handle: id, Name: id}); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < i+1; j++ {
			if _, err := st.SaveBotItem(protocol.BotItem{ID: fmt.Sprintf("bi-%d-%d", i, j), BotID: id, Status: protocol.BotItemNeedsYou}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := st.SaveBotItem(protocol.BotItem{ID: fmt.Sprintf("bi-closed-%d", i), BotID: id, Status: protocol.BotItemClosed}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveBotSuggestion(protocol.BotSuggestion{ID: fmt.Sprintf("bs-%d", i), BotID: id, Status: protocol.BotSuggestionOpen}); err != nil {
			t.Fatal(err)
		}
	}
	bots, err := st.ListBots()
	if err != nil || len(bots) != 3 {
		t.Fatalf("ListBots: len=%d err=%v", len(bots), err)
	}
	for _, b := range bots {
		one, ok, err := st.GetBot(b.ID)
		if err != nil || !ok {
			t.Fatalf("GetBot(%s): ok=%v err=%v", b.ID, ok, err)
		}
		if b.NeedsYouCount != one.NeedsYouCount || b.OpenItemsCount != one.OpenItemsCount || b.OpenSuggestions != one.OpenSuggestions {
			t.Fatalf("bot %s counts mismatch: list=(%d,%d,%d) get=(%d,%d,%d)", b.ID, b.NeedsYouCount, b.OpenItemsCount, b.OpenSuggestions, one.NeedsYouCount, one.OpenItemsCount, one.OpenSuggestions)
		}
	}
}
