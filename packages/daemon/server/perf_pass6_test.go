//go:build !js

package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func sampleRichSessionSnapshot(now time.Time) protocol.SessionSnapshot {
	laterAt := now.Add(2 * time.Hour)
	return protocol.SessionSnapshot{
		ID:              "se-pass6",
		WorkspaceID:     "ws-1",
		ProjectID:       "proj-1",
		Cwd:             "/repo/wt",
		Title:           "Pass 6 server fast encoder benchmark",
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
		Recap:           &protocol.SessionRecap{Text: "Implemented single-query usage history and fast codecs.", Ask: "Faster usage pages", Epoch: 2, Sequence: 180, CreatedAt: now},
		RuleProposals:   []protocol.RuleProposal{{ID: "rp-1", Text: "Run go test -race before pushing.", Reason: "Catches cache races.", CreatedAt: now}},
		AutoCompact:     &protocol.AutoCompactSetting{Enabled: true, ThresholdPercent: 80},
		PermissionRules: []protocol.PermissionRule{{ID: "pr-1", Command: "go test"}, {ID: "pr-2", Tool: "Bash", Command: "git status", Exact: true}},
		LaterMessages:   []protocol.LaterMessage{{ID: "lm-1", Text: "Check CI results", SendAt: laterAt, CreatedAt: now}},
		WorkFolder:      "/repo/wt-alt",
	}
}

func BenchmarkSessionSnapshotFastEncode_WithNewFields(b *testing.B) {
	now := time.Date(2026, 12, 26, 10, 30, 0, 123456000, time.UTC)
	snap := sampleRichSessionSnapshot(now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalSessionUpdateBytes(&snap)
		if err != nil || len(out) == 0 {
			b.Fatalf("len=%d err=%v", len(out), err)
		}
	}
}

func BenchmarkFetchTimelineFastEncode_WithRetiredAndTurnUsage(b *testing.B) {
	now := time.Date(2026, 12, 26, 10, 30, 0, 123456000, time.UTC)
	rows := make([]protocol.TimelineRow, 40)
	for i := range rows {
		it := protocol.TimelineItem{
			Type:           protocol.TimelineAssistantMessage,
			ID:             fmt.Sprintf("m-%d", i),
			TurnID:         fmt.Sprintf("t-%d", i/4),
			Text:           "Completed step with verified test coverage.",
			TurnDurationMs: 2500,
			TurnModel:      "claude-opus-4-6",
		}
		if i%4 == 0 {
			it.Type = protocol.TimelineUserMessage
			it.TurnDiff = &protocol.TurnDiffStat{Additions: 42, Deletions: 12, Files: 3}
		} else if i%4 == 3 {
			it.TurnUsage = &protocol.SessionUsage{InputTokens: 2000, CachedInputTokens: 8000, OutputTokens: 600, TotalCostUSD: 0.09}
		} else if i%10 == 5 {
			it.Retry = &protocol.TurnRetry{Attempt: 1, Max: 5, WaitSeconds: 15, Error: "529 Overloaded"}
		}
		rows[i] = protocol.TimelineRow{
			SessionID: "se-1",
			Epoch:     1,
			Sequence:  int64(i + 1),
			Timestamp: now,
			Item:      it,
		}
	}
	resp := protocol.FetchTimelineResponse{
		SessionID:        "se-1",
		Epoch:            1,
		Rows:             rows,
		HasMore:          true,
		LastSequence:     40,
		Direction:        protocol.TimelineDirectionAfter,
		StartCursor:      &protocol.TimelineCursor{Epoch: 1, Seq: 1},
		EndCursor:        &protocol.TimelineCursor{Epoch: 1, Seq: 40},
		HasOlder:         true,
		RetiredSequences: []int64{3, 7, 19},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalSessionReply(protocol.MsgFetchTimelineResp, "req-1", "", "", true, resp)
		if err != nil || len(out) == 0 {
			b.Fatalf("len=%d err=%v", len(out), err)
		}
	}
}

func BenchmarkDirectorySync_HashSessionWithNewFields(b *testing.B) {
	now := time.Date(2026, 12, 26, 10, 30, 0, 123456000, time.UTC)
	snap := sampleRichSessionSnapshot(now)
	sh := newStructHasher()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fp := sh.hashSessionSnapshot(&snap)
		if fp[0] == 0 && fp[1] == 0 {
			b.Fatal("zero fingerprint")
		}
	}
}

func BenchmarkWriteRecaps_HeartbeatSteady(b *testing.B) {
	d := newBenchDaemon(b)
	now := time.Now().UTC()
	prev := &protocol.ClientHeartbeat{AppVisible: true, LastActivityAt: now, FocusedSessionID: "se-1", SplitSessionID: "se-2"}
	next := &protocol.ClientHeartbeat{AppVisible: true, LastActivityAt: now.Add(15 * time.Second), FocusedSessionID: "se-1", SplitSessionID: "se-2"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.writeRecaps(prev, next)
	}
}

func BenchmarkEventHooks_RecordFullLog(b *testing.B) {
	d := newBenchDaemon(b)
	h := &eventHooks{
		d:        d,
		sender:   eventhooks.New("srv-1", "", func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{} }, d.logger()),
		sessions: map[string]protocol.ControlSession{},
		idle:     map[string]*time.Timer{},
		epoch:    "ep-1",
		watchers: map[*wsClient]struct{}{},
	}
	d.control = newControlCenter(d, nil)
	defer d.control.close()
	ev := protocol.HookEvent{
		Type:    protocol.HookSessionState,
		Session: &protocol.HookSession{ID: "se-1", Title: "Work", WorkspaceID: "ws-1", Provider: "claude"},
		State:   protocol.HookStateRunning,
	}
	for i := 0; i < eventLogSize; i++ {
		h.record(ev, false)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.record(ev, false)
	}
}

func BenchmarkControlCenter_TaskLookupAndView(b *testing.B) {
	d := newBenchDaemon(b)
	c := newControlCenter(d, nil)
	defer c.close()
	now := time.Now().UTC()
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("host-%02d", i)
		c.hosts[id] = &controlHost{
			id:       id,
			serverID: fmt.Sprintf("srv-%02d", i),
			name:     fmt.Sprintf("Host %02d", i),
			online:   true,
			sessions: map[string]protocol.ControlSession{},
		}
	}
	for i := 0; i < 60; i++ {
		key := fmt.Sprintf("TASK-%03d", i)
		c.tasks[key] = store.ControlTask{
			Key:          key,
			Title:        fmt.Sprintf("Task %d", i),
			ServerID:     fmt.Sprintf("srv-%02d", i%10),
			SessionID:    fmt.Sprintf("se-%03d", i),
			State:        protocol.HookStateRunning,
			RegisteredAt: now,
		}
	}
	b.Run("TaskOfLocked", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			c.mu.Lock()
			k := c.taskOfLocked("srv-09", "se-059")
			c.mu.Unlock()
			if k == "" {
				b.Fatal("missing task")
			}
		}
	})
	b.Run("TaskListLocked", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			c.mu.Lock()
			list := c.taskListLocked()
			c.mu.Unlock()
			if len(list) != 60 {
				b.Fatalf("len=%d", len(list))
			}
		}
	})
}

func BenchmarkMarshalUsageHistoryReply(b *testing.B) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	rows := make([]protocol.UsageHistoryRow, 90)
	for i := range rows {
		rows[i] = protocol.UsageHistoryRow{
			Start:             now.AddDate(0, 0, -(i / 3)),
			Provider:          "claude",
			Model:             "claude-opus-4-6",
			ProjectID:         fmt.Sprintf("proj-%d", i%3),
			Project:           fmt.Sprintf("Project %d", i%3),
			Turns:             12 + i%5,
			InputTokens:       25000,
			CachedInputTokens: 90000,
			OutputTokens:      4200,
			CostUSD:           0.87,
		}
	}
	since := now.AddDate(0, 0, -60)
	resp := protocol.UsageHistory{Rows: rows, Since: &since}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalSessionReply(protocol.MsgUsageHistoryResp, "req-uh-1", "", "", true, resp)
		if err != nil || len(out) == 0 {
			b.Fatalf("len=%d err=%v", len(out), err)
		}
	}
}

func BenchmarkRemoteDesktopInputDecode(b *testing.B) {
	payload := []byte(`{"streamId":7,"kind":"move","x":0.4512,"y":0.7834}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var in protocol.RemoteDesktopInput
		if !decodeRemoteDesktopInputFast(payload, &in) {
			var err error
			if in, err = unmarshalRemoteDesktopInputFallback(payload); err != nil {
				b.Fatal(err)
			}
		}
		if in.StreamID != 7 {
			b.Fatal("unexpected streamId")
		}
	}
}
