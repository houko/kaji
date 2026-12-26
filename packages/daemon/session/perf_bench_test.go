//go:build !js

package session

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBenchManager(b *testing.B) (*Manager, *store.Store) {
	b.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(newScriptedProvider())
	mgr, err := NewManager(st, reg)
	if err != nil {
		b.Fatal(err)
	}
	return mgr, st
}

// BenchmarkStreamAssistantDeltas measures streaming 10,000 token deltas into one assistant message.
func BenchmarkStreamAssistantDeltas(b *testing.B) {
	mgr, _ := newBenchManager(b)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    b.TempDir(),
		Config: protocol.SessionConfig{Provider: "scripted"},
	})
	if err != nil {
		b.Fatal(err)
	}
	var events atomic.Int64
	for i := range 5 {
		unsub := mgr.Subscribe(fmt.Sprintf("sub-%d", i), Listener{
			OnStreamEvent: func(protocol.SessionStreamEvent) { events.Add(1) },
		})
		b.Cleanup(unsub)
	}
	la, _ := mgr.lookup(ag.ID)
	const deltas = 10000
	pieces := make([]string, deltas)
	for i := range pieces {
		pieces[i] = fmt.Sprintf("token_%05d_abc ", i)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		turnID := fmt.Sprintf("turn-%d", i)
		sink := mgr.newSink(la, ag, turnID)
		mgr.watchTurn(la, ag.ID, turnID, nil)
		for _, piece := range pieces {
			sink.OnAssistantDelta(piece)
		}
		sink.finalize(10, "m", nil)
		mgr.settleTurnWatch(ag.ID, turnID)
	}
}

// BenchmarkStreamAssistantDeltasParallel measures concurrent streaming across multiple agents.
func BenchmarkStreamAssistantDeltasParallel(b *testing.B) {
	mgr, _ := newBenchManager(b)
	var events atomic.Int64
	for i := range 5 {
		unsub := mgr.Subscribe(fmt.Sprintf("sub-%d", i), Listener{
			OnStreamEvent: func(protocol.SessionStreamEvent) { events.Add(1) },
		})
		b.Cleanup(unsub)
	}
	const numSessions = 8
	sessions := make([]protocol.SessionSnapshot, numSessions)
	liveSessions := make([]*liveSession, numSessions)
	dir := b.TempDir()
	for i := range numSessions {
		ag, err := mgr.Create(protocol.CreateSessionRequest{
			Cwd:    dir,
			Config: protocol.SessionConfig{Provider: "scripted"},
		})
		if err != nil {
			b.Fatal(err)
		}
		sessions[i] = ag
		liveSessions[i], _ = mgr.lookup(ag.ID)
		mgr.watchTurn(liveSessions[i], ag.ID, "turn-par", nil)
		b.Cleanup(func() { mgr.settleTurnWatch(ag.ID, "turn-par") })
	}
	var sessionSeq atomic.Int64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := int(sessionSeq.Add(1)-1) % numSessions
		la := liveSessions[idx]
		ag := sessions[idx]
		for pb.Next() {
			sink := mgr.newSink(la, ag, "turn-par")
			for range 1000 {
				sink.OnAssistantDelta("chunk_123456789 ")
			}
			sink.finalize(1, "m", nil)
		}
	})
}

// BenchmarkBroadcastStream measures stream event fan-out and stall progress tracking.
func BenchmarkBroadcastStream(b *testing.B) {
	mgr, _ := newBenchManager(b)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    b.TempDir(),
		Config: protocol.SessionConfig{Provider: "scripted"},
	})
	if err != nil {
		b.Fatal(err)
	}
	la, _ := mgr.lookup(ag.ID)
	mgr.watchTurn(la, ag.ID, "turn-1", nil)
	b.Cleanup(func() { mgr.settleTurnWatch(ag.ID, "turn-1") })
	var count atomic.Int64
	for i := range 10 {
		unsub := mgr.Subscribe(fmt.Sprintf("sub-%d", i), Listener{
			OnStreamEvent: func(protocol.SessionStreamEvent) { count.Add(1) },
		})
		b.Cleanup(unsub)
	}
	row := protocol.TimelineRow{
		SessionID: ag.ID,
		Sequence:  1,
		Item: protocol.TimelineItem{
			Type:   protocol.TimelineAssistantMessage,
			ID:     "asst-1",
			TurnID: "turn-1",
			Text:   "hello world streaming text",
		},
	}
	ev := protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: ag.ID,
		TurnID:    "turn-1",
		Row:       &row,
		Delta:     "text",
		Timestamp: time.Now().UTC(),
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			mgr.broadcastStream(ev)
		}
	})
}

// BenchmarkReattachReplay measures replaying 2,000 existing tool call rows on daemon reattach.
func BenchmarkReattachReplay(b *testing.B) {
	mgr, _ := newBenchManager(b)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    b.TempDir(),
		Config: protocol.SessionConfig{Provider: "scripted"},
	})
	if err != nil {
		b.Fatal(err)
	}
	la, _ := mgr.lookup(ag.ID)
	const n = 2000
	rows := make([]protocol.TimelineRow, n)
	for i := range n {
		item := protocol.TimelineItem{
			Type:       protocol.TimelineToolCall,
			ID:         fmt.Sprintf("call-%d", i),
			TurnID:     "turn-replay",
			CallID:     fmt.Sprintf("call-%d", i),
			ToolName:   "Read",
			ToolStatus: protocol.ToolCallCompleted,
			Detail:     &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: fmt.Sprintf("pkg/file_%d.go", i)},
		}
		rows[i] = protocol.TimelineRow{
			SessionID: ag.ID,
			Epoch:     ag.Epoch,
			Sequence:  int64(i + 1),
			Item:      item,
			Timestamp: time.Now().UTC(),
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sink := mgr.newSink(la, ag, "turn-replay")
		sink.resume(rows)
		for i := range n {
			if _, err := sink.addRowLocked(rows[i].Item); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// BenchmarkReadAgentScanAndLines measures scanning a 5,000-row conversation and loading 48 hit windows.
func BenchmarkReadSessionScanAndLines(b *testing.B) {
	mgr, st := newBenchManager(b)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    b.TempDir(),
		Config: protocol.SessionConfig{Provider: "scripted", Title: "Long session"},
	})
	if err != nil {
		b.Fatal(err)
	}
	const totalRows = 5000
	filler := strings.Repeat("ordinary conversation prose about refactoring and tests ", 8)
	for i := range totalRows {
		text := filler + strconv.Itoa(i)
		if i%100 == 17 {
			text = "We decided to migrate postgres connection pool to sqlite wal mode in store.go #" + strconv.Itoa(i)
		}
		if _, err := st.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{
			Type:   protocol.TimelineAssistantMessage,
			ID:     "m-" + strconv.Itoa(i),
			TurnID: "turn-" + strconv.Itoa(i/10),
			Text:   text,
		}); err != nil {
			b.Fatal(err)
		}
	}
	terms := searchTerms("Why did we migrate postgres connection pool to sqlite wal mode in store.go?")

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		entries, err := mgr.scanEntries(ag.ID, terms)
		if err != nil {
			b.Fatal(err)
		}
		hits := bestMatches(entries, len(terms), readSessionHits)
		set := make(map[int]bool, len(hits)*7+readSessionNewest)
		for _, idx := range hits {
			window(set, idx-readSessionHitContext, idx+readSessionHitContext, len(entries))
		}
		window(set, len(entries)-readSessionNewest, len(entries)-1, len(entries))
		want := make([]int, 0, len(set))
		for idx := range set {
			want = append(want, idx)
		}
		lines, err := mgr.entryLines(ag.ID, entries, want)
		if err != nil {
			b.Fatal(err)
		}
		if len(lines) == 0 {
			b.Fatal("expected lines")
		}
	}
}

// BenchmarkActivityPaging measures paging backwards deep into a 5,000-row conversation.
func BenchmarkActivityPaging(b *testing.B) {
	mgr, st := newBenchManager(b)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    b.TempDir(),
		Config: protocol.SessionConfig{Provider: "scripted"},
	})
	if err != nil {
		b.Fatal(err)
	}
	filler := strings.Repeat("assistant message body with details ", 10)
	for i := range 5000 {
		if _, err := st.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{
			Type:   protocol.TimelineAssistantMessage,
			ID:     "a-" + strconv.Itoa(i),
			TurnID: "t-1",
			Text:   filler + strconv.Itoa(i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		act, err := mgr.Activity(ag.ID, 20, 4000)
		if err != nil || act.UpdateCount != 20 {
			b.Fatalf("Activity: count=%d err=%v", act.UpdateCount, err)
		}
	}
}

// BenchmarkBuildContextHandoff measures full and delta context handoff over 5,000 rows.
func BenchmarkBuildContextHandoff(b *testing.B) {
	const n = 5000
	rows := make([]protocol.TimelineRow, n)
	rows[0] = protocol.TimelineRow{
		Sequence: 1,
		Item: protocol.TimelineItem{
			Type: protocol.TimelineUserMessage,
			Text: "Implement the full feature end to end",
		},
	}
	for i := 1; i < n; i++ {
		if i%2 == 0 {
			rows[i] = protocol.TimelineRow{
				Sequence: int64(i + 1),
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ToolName:   "Edit",
					ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{
						Type:     protocol.ToolDetailEdit,
						FilePath: fmt.Sprintf("packages/daemon/agent/file_%d.go", i%50),
						Command:  fmt.Sprintf("go test ./pkg_%d", i%30),
					},
				},
			}
		} else {
			rows[i] = protocol.TimelineRow{
				Sequence: int64(i + 1),
				Item: protocol.TimelineItem{
					Type: protocol.TimelineAssistantMessage,
					Text: fmt.Sprintf("Completed step %d and verified output cleanly.", i),
				},
			}
		}
	}

	b.Run("Full", func(b *testing.B) {
		opts := ContextHandoffOptions{SessionID: "ag-1", BudgetTokens: 8000, Mode: HandoffFull, Header: "History"}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if out := BuildContextHandoff(rows, opts); out == "" {
				b.Fatal("empty")
			}
		}
	})
	b.Run("Delta", func(b *testing.B) {
		opts := ContextHandoffOptions{SessionID: "ag-1", BudgetTokens: 8000, Mode: HandoffDelta, SinceSeq: 4950, Header: "Delta"}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if out := BuildContextHandoff(rows, opts); out == "" {
				b.Fatal("empty")
			}
		}
	})
}

// BenchmarkFinishSubscriptionsLookup measures subsForChild with 500 active subscriptions.
func BenchmarkFinishSubscriptionsLookup(b *testing.B) {
	mgr, _ := newBenchManager(b)
	for i := range 500 {
		mgr.SubscribeFinish(fmt.Sprintf("caller-%d", i%25), fmt.Sprintf("child-%d", i))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		subs := mgr.subsForChild(fmt.Sprintf("child-%d", i%500))
		if len(subs) != 1 {
			b.Fatalf("expected 1 sub, got %d", len(subs))
		}
	}
}

func TestEarlierRowsInOrderAndOutOfOrderParity(t *testing.T) {
	rows := []protocol.TimelineRow{
		{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "hi"}},
		{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "c1"}},
		{Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "c2"}},
		{Sequence: 4, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "c1"}},
		{Sequence: 5, Item: protocol.TimelineItem{Type: protocol.TimelineNotification, Severity: "warn", Text: "heads up"}},
		{Sequence: 6, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "done"}},
	}

	// Exact in-order replay must stay on the zero-map cursor fast path.
	erInOrder := newEarlierRows(rows)
	for i, r := range rows {
		got, ok := erInOrder.take(r.Item)
		if !ok || got.Sequence != r.Sequence {
			t.Fatalf("in-order[%d]: got seq=%d ok=%v, want seq=%d", i, got.Sequence, ok, r.Sequence)
		}
	}
	if erInOrder.indexed {
		t.Fatal("in-order replay should not have built fallback maps")
	}
	if _, ok := erInOrder.take(rows[0].Item); ok {
		t.Fatal("expected exhausted earlierRows to return false")
	}

	// Out-of-order replay triggers lazy indexing mid-stream and preserves FIFO for duplicate keys.
	erOut := newEarlierRows(rows)
	// First row matches cursor fast path.
	if got, ok := erOut.take(rows[0].Item); !ok || got.Sequence != 1 {
		t.Fatalf("first take: got seq=%d ok=%v", got.Sequence, ok)
	}
	// Take c2 before c1 -> triggers lazy index build over remaining rows [1:].
	if got, ok := erOut.take(protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "c2"}); !ok || got.Sequence != 3 {
		t.Fatalf("out-of-order c2: got seq=%d ok=%v, want 3", got.Sequence, ok)
	}
	if !erOut.indexed {
		t.Fatal("expected lazy index to be built on out-of-order take")
	}
	// Duplicate c1 must return seq 2 first, then seq 4 (FIFO).
	if got, ok := erOut.take(protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "c1"}); !ok || got.Sequence != 2 {
		t.Fatalf("first c1: got seq=%d ok=%v, want 2", got.Sequence, ok)
	}
	if got, ok := erOut.take(protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "c1"}); !ok || got.Sequence != 4 {
		t.Fatalf("second c1: got seq=%d ok=%v, want 4", got.Sequence, ok)
	}
	if _, ok := erOut.take(protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "c1"}); ok {
		t.Fatal("third c1 should not match")
	}
	if got, ok := erOut.take(protocol.TimelineItem{Type: protocol.TimelineNotification, Severity: "warn", Text: "heads up"}); !ok || got.Sequence != 5 {
		t.Fatalf("notif: got seq=%d ok=%v, want 5", got.Sequence, ok)
	}
	if got, ok := erOut.take(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "anything"}); !ok || got.Sequence != 6 {
		t.Fatalf("final assistant: got seq=%d ok=%v, want 6", got.Sequence, ok)
	}
}
