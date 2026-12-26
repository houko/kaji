//go:build !js

package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedUsageRecordsBench(b *testing.B, st *Store, days, turnsPerDay int) time.Time {
	b.Helper()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	if _, err := st.SaveProject(protocol.Project{ID: "p-1", Name: "alpha", Path: "/repo/alpha"}); err != nil {
		b.Fatal(err)
	}
	if _, err := st.SaveProject(protocol.Project{ID: "p-2", Name: "beta", Path: "/repo/beta"}); err != nil {
		b.Fatal(err)
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", ProjectID: "p-1", Title: "WS 1", Cwd: "/repo/alpha"}); err != nil {
		b.Fatal(err)
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-2", ProjectID: "p-2", Title: "WS 2", Cwd: "/repo/beta"}); err != nil {
		b.Fatal(err)
	}
	providers := []string{"claude", "codex", "opencode"}
	models := []string{"claude-opus-4-6", "claude-sonnet-4-6", "gpt-5.4", "gemini-2.5-pro"}
	workspaces := []string{"ws-1", "ws-2", ""}
	idx := 0
	for d := 0; d < days; d++ {
		dayBase := now.AddDate(0, 0, -(days - 1 - d))
		for t := 0; t < turnsPerDay; t++ {
			idx++
			if err := st.SaveUsageRecord(UsageRecord{
				TurnID:      fmt.Sprintf("turn-%d", idx),
				SessionID:   fmt.Sprintf("se-%d", idx%20),
				WorkspaceID: workspaces[idx%len(workspaces)],
				Provider:    providers[idx%len(providers)],
				Model:       models[idx%len(models)],
				EndedAt:     dayBase.Add(time.Duration(t+1) * time.Minute),
				Usage: protocol.SessionUsage{
					InputTokens:       1000 + idx%500,
					CachedInputTokens: 2000 + idx%1000,
					OutputTokens:      400 + idx%200,
				},
				CostUSD: 0.05 + float64(idx%10)*0.01,
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	return now
}

func BenchmarkUsageHistory_30Days_Cold(b *testing.B) {
	st := openBenchStore(b)
	now := seedUsageRecordsBench(b, st, 30, 20)
	baseStarts := protocol.UsageHistoryDays(now, 30)
	starts := make([]time.Time, len(baseStarts))
	copy(starts, baseStarts)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Shift all day boundaries uniformly within the empty pre-noon window so every iteration measures a true cold query with realistic 24h day spacing.
		delta := time.Duration(i%3600) * time.Second
		for j := range starts {
			starts[j] = baseStarts[j].Add(delta)
		}
		h, err := st.UsageHistory(starts)
		if err != nil || len(h.Rows) == 0 {
			b.Fatalf("rows=%d err=%v", len(h.Rows), err)
		}
	}
}

func BenchmarkUsageHistory_365Days_Cold(b *testing.B) {
	st := openBenchStore(b)
	now := seedUsageRecordsBench(b, st, 365, 4)
	baseStarts := protocol.UsageHistoryDays(now, 365)
	starts := make([]time.Time, len(baseStarts))
	copy(starts, baseStarts)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		delta := time.Duration(i%3600) * time.Second
		for j := range starts {
			starts[j] = baseStarts[j].Add(delta)
		}
		h, err := st.UsageHistory(starts)
		if err != nil || len(h.Rows) == 0 {
			b.Fatalf("rows=%d err=%v", len(h.Rows), err)
		}
	}
}

func BenchmarkUsageHistory_30Days_Warm(b *testing.B) {
	st := openBenchStore(b)
	now := seedUsageRecordsBench(b, st, 30, 20)
	starts := protocol.UsageHistoryDays(now, 30)
	if _, err := st.UsageHistory(starts); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h, err := st.UsageHistory(starts)
		if err != nil || len(h.Rows) == 0 {
			b.Fatalf("rows=%d err=%v", len(h.Rows), err)
		}
	}
}

func BenchmarkUsageTokens(b *testing.B) {
	st := openBenchStore(b)
	seedUsageRecordsBench(b, st, 30, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		u, err := st.UsageTokens()
		if err != nil || len(u) == 0 {
			b.Fatalf("len=%d err=%v", len(u), err)
		}
	}
}

func BenchmarkSaveUsageRecord(b *testing.B) {
	st := openBenchStore(b)
	if _, err := st.SaveProject(protocol.Project{ID: "p-1", Name: "alpha", Path: "/repo/alpha"}); err != nil {
		b.Fatal(err)
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", ProjectID: "p-1", Title: "WS 1", Cwd: "/repo/alpha"}); err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.SaveUsageRecord(UsageRecord{
			TurnID:      fmt.Sprintf("bench-turn-%d", i),
			SessionID:   "se-1",
			WorkspaceID: "ws-1",
			Provider:    "claude",
			Model:       "claude-opus-4-6",
			EndedAt:     now.Add(time.Duration(i) * time.Second),
			Usage:       protocol.SessionUsage{InputTokens: 1200, CachedInputTokens: 5000, OutputTokens: 350},
			CostUSD:     0.08,
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkListMcpServers(b *testing.B) {
	st := openBenchStore(b)
	for i := 0; i < 6; i++ {
		if _, err := st.SaveMcpServer(protocol.SharedMcpServer{
			Scope: protocol.SecretScopeDaemon,
			Name:  fmt.Sprintf("mcp-%02d", i),
			Config: protocol.McpServerConfig{
				Type:    "stdio",
				Command: "npx",
				Args:    []string{"-y", fmt.Sprintf("@org/server-%d", i)},
				Env:     map[string]string{"TOKEN": "${SECRET_TOKEN}", "MODE": "prod"},
			},
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListMcpServers(protocol.SecretScopeDaemon, "")
		if err != nil || len(list) != 6 {
			b.Fatalf("len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkRuleSettled(b *testing.B) {
	st := openBenchStore(b)
	for i := 0; i < 20; i++ {
		if err := st.SettleRule("proj-1", fmt.Sprintf("always run go test before commit %d", i)); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ok, err := st.RuleSettled("proj-1", "always run go test before commit 10")
		if err != nil || !ok {
			b.Fatalf("ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkListCloudNodes(b *testing.B) {
	st := openBenchStore(b)
	now := time.Now().UTC()
	for i := 0; i < 8; i++ {
		if err := st.SaveCloudNode(CloudNodeRecord{
			Node: protocol.CloudNode{
				ID: fmt.Sprintf("node-%02d", i),
				Spec: protocol.CloudNodeSpec{
					Provider:     "hetzner",
					Name:         fmt.Sprintf("worker-%02d", i),
					Region:       "nbg1",
					InstanceType: "cx32",
				},
				Arch:      "amd64",
				Phase:     protocol.CloudNodeReady,
				CreatedAt: now,
			},
			Image:       "ubuntu-24.04",
			RequestedAt: now,
			Seen:        true,
			SetupDone:   true,
			CheckedAt:   now,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListCloudNodes()
		if err != nil || len(list) != 8 {
			b.Fatalf("len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkListControlTasks(b *testing.B) {
	st := openBenchStore(b)
	now := time.Now().UTC()
	for i := 0; i < 20; i++ {
		if err := st.SaveControlTask(ControlTask{
			Key:          fmt.Sprintf("TASK-%03d", i),
			Title:        fmt.Sprintf("Investigate issue %d", i),
			ServerID:     "srv-1",
			HostName:     "mac-studio",
			SessionID:    fmt.Sprintf("se-%03d", i),
			State:        protocol.HookStateRunning,
			RegisteredAt: now,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListControlTasks()
		if err != nil || len(list) != 20 {
			b.Fatalf("len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkRetiredTimelineSeqs(b *testing.B) {
	st := openBenchStore(b)
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-ret", Title: "Retired bench", Provider: "claude", Epoch: 1}); err != nil {
		b.Fatal(err)
	}
	items := make([]protocol.TimelineItem, 100)
	for i := range items {
		items[i] = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, TurnID: "t1", Text: fmt.Sprintf("msg %d", i)}
	}
	rows, err := st.AppendTimelineRows("se-ret", 1, items)
	if err != nil {
		b.Fatal(err)
	}
	for _, seq := range []int64{rows[10].Sequence, rows[30].Sequence, rows[50].Sequence, rows[70].Sequence, rows[90].Sequence} {
		if err := st.RetireTimelineRow("se-ret", seq); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		seqs, err := st.RetiredTimelineSeqs("se-ret", 1)
		if err != nil || len(seqs) != 5 {
			b.Fatalf("len=%d err=%v", len(seqs), err)
		}
	}
}

func BenchmarkCopies_ListAndFind(b *testing.B) {
	home := b.TempDir()
	dir := copyDir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var targetName string
	for i := 0; i < 20; i++ {
		name := "kaji-" + base.Add(time.Duration(i)*24*time.Hour).Format(copyTime) + dailySuffix
		if i == 15 {
			targetName = name
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("sqlite-placeholder"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("Copies", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			list := Copies(home)
			if len(list) != 20 {
				b.Fatalf("len=%d", len(list))
			}
		}
	})
	b.Run("FindCopy", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			c, err := findCopy(home, targetName)
			if err != nil || c.Name != targetName {
				b.Fatalf("c=%+v err=%v", c, err)
			}
		}
	})
}

func BenchmarkRecordJSONCodec_NewFields(b *testing.B) {
	now := time.Date(2026, 12, 26, 10, 30, 0, 123456000, time.UTC)
	laterAt := now.Add(2 * time.Hour)
	snap := protocol.SessionSnapshot{
		ID:              "se-new",
		WorkspaceID:     "ws-1",
		ProjectID:       "proj-1",
		Cwd:             "/repo/wt",
		Title:           "Pass 6 codec benchmark",
		TitleSource:     protocol.TitleSourceAuto,
		Provider:        "claude",
		Model:           "claude-opus-4-6",
		Status:          protocol.SessionStatusIdle,
		Epoch:           2,
		LastSequence:    180,
		Sequence:        44,
		CreatedAt:       now,
		UpdatedAt:       now,
		Persistence:     &protocol.SessionPersistenceHandle{Provider: "claude", ProviderSessionID: "sess-abc123"},
		Usage:           &protocol.SessionUsage{InputTokens: 12000, CachedInputTokens: 48000, OutputTokens: 3200, TotalCostUSD: 0.42, ContextWindowMaxTokens: 200000, ContextWindowUsed: 60000},
		Recap:           &protocol.SessionRecap{Text: "Implemented single-query usage history and fast codecs.", Epoch: 2, Sequence: 180, CreatedAt: now},
		RuleProposals:   []protocol.RuleProposal{{ID: "rp-1", Text: "Run go test -race before pushing.", Reason: "Catches cache races.", CreatedAt: now}},
		AutoCompact:     &protocol.AutoCompactSetting{Enabled: true, ThresholdPercent: 80},
		PermissionRules: []protocol.PermissionRule{{ID: "pr-1", Command: "go test"}, {ID: "pr-2", Tool: "Bash", Command: "git status", Exact: true}},
		LaterMessages:   []protocol.LaterMessage{{ID: "lm-1", Text: "Check CI results", SendAt: laterAt, CreatedAt: now}},
		WorkFolder:      "/repo/wt-alt",
	}
	raw, err := json.Marshal(&snap)
	if err != nil {
		b.Fatal(err)
	}
	rawStr := string(raw)

	b.Run("MarshalSession_NewFields", func(b *testing.B) {
		b.ReportAllocs()
		var buf []byte
		for range b.N {
			buf, err = marshalSessionSnapshotBuf(buf[:0], &snap)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("UnmarshalSession_NewFields", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var dst protocol.SessionSnapshot
			if err := unmarshalSessionSnapshotFast(rawStr, &dst); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkTimelineJSONCodec_NewFields(b *testing.B) {
	item := protocol.TimelineItem{
		Type:             protocol.TimelineAssistantMessage,
		ID:               "msg-42",
		TurnID:           "turn-9",
		Text:             "Finished updating the codec and store layers.",
		CheckpointRef:    "refs/kaji/cp-1",
		EndCheckpointRef: "refs/kaji/cp-2",
		TurnDiff:         &protocol.TurnDiffStat{Additions: 120, Deletions: 35, Files: 4, SharedWorktree: true},
		TurnDurationMs:   8400,
		TurnModel:        "claude-opus-4-6",
		TurnUsage:        &protocol.SessionUsage{InputTokens: 4500, CachedInputTokens: 21000, OutputTokens: 1100, TotalCostUSD: 0.19, ContextWindowMaxTokens: 200000, ContextWindowUsed: 25500},
		Retry:            &protocol.TurnRetry{Attempt: 1, Max: 5, WaitSeconds: 15, Error: "529 Overloaded"},
		Repeat:           &protocol.TurnRepeat{Tool: "Bash", Calls: 10},
		Handover:         &protocol.ModelHandover{FromModel: "claude-opus-4-6", ToModel: "claude-sonnet-4-6", Error: "quota exceeded"},
		Interrupted:      protocol.TurnInterruptedStopped,
	}
	raw, err := json.Marshal(&item)
	if err != nil {
		b.Fatal(err)
	}
	rawStr := string(raw)

	b.Run("MarshalTimeline_NewFields", func(b *testing.B) {
		b.ReportAllocs()
		var buf []byte
		for range b.N {
			buf, err = marshalTimelineItemBuf(buf[:0], &item)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("UnmarshalTimeline_NewFields", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var dst protocol.TimelineItem
			var slab detailSlab
			if err := unmarshalTimelineItemFast(rawStr, &dst, &slab); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGetSession_WithRecapAndRules(b *testing.B) {
	st := openBenchStore(b)
	now := time.Now().UTC()
	if _, err := st.SaveSession(protocol.SessionSnapshot{
		ID:              "se-cached",
		WorkspaceID:     "ws-1",
		Cwd:             "/repo/wt",
		Title:           "Cached session with recap and rules",
		Provider:        "claude",
		Model:           "claude-opus-4-6",
		Status:          protocol.SessionStatusIdle,
		CreatedAt:       now,
		UpdatedAt:       now,
		Recap:           &protocol.SessionRecap{Text: "All tests pass.", Epoch: 1, Sequence: 20, CreatedAt: now},
		RuleProposals:   []protocol.RuleProposal{{ID: "rp-1", Text: "Use prepared stmts.", Reason: "Faster SQLite.", CreatedAt: now}},
		PermissionRules: []protocol.PermissionRule{{ID: "pr-1", Command: "go test"}},
		LaterMessages:   []protocol.LaterMessage{{ID: "lm-1", Text: "Follow up", SendAt: now.Add(time.Hour), CreatedAt: now}},
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, ok, err := st.GetSession("se-cached")
		if err != nil || !ok || s.Recap == nil {
			b.Fatalf("ok=%v err=%v", ok, err)
		}
	}
}
