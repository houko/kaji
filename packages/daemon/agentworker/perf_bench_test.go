//go:build !js

package agentworker

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkWorkerCompactLog measures compactLocked over 10,000 text delta entries.
func BenchmarkWorkerCompactLog(b *testing.B) {
	const n = 10000
	base := make([]entry, 0, n+2)
	for i := range n {
		base = append(base, entry{
			Seq:    uint64(i + 1),
			Kind:   kindAssistant,
			TurnID: "turn-1",
			Text:   fmt.Sprintf("tok_%05d_abcdef ", i),
		})
	}
	base = append(base, entry{Seq: n + 1, Kind: kindToolStart, TurnID: "turn-1", extra: &entryExtra{CallID: "c-1", Tool: "Bash"}})

	w := &worker{
		turns:     make(map[string]*workerTurn),
		asks:      make(map[string]chan answerParams),
		subagents: make(map[string]bool),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		w.log = append(w.log[:0], base...)
		w.compactLocked()
		if len(w.log) != 2 {
			b.Fatalf("expected 2 compacted entries, got %d", len(w.log))
		}
	}
}

// BenchmarkWorkerAckWithLargeLog measures methodAck handling against a 10,000-entry turn log.
func BenchmarkWorkerAckWithLargeLog(b *testing.B) {
	const n = 10000
	w := &worker{
		turns:     map[string]*workerTurn{"turn-1": {id: "turn-1"}},
		asks:      make(map[string]chan answerParams),
		subagents: make(map[string]bool),
	}
	w.cond = sync.NewCond(&w.mu)
	for range n {
		w.appendLocked(entry{Kind: kindAssistant, TurnID: "turn-1", Text: "abc "})
	}
	rawParams, _ := json.Marshal(ackParams{Seq: n})
	req := &stdiorpc.Request{Method: methodAck, Params: rawParams}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		w.handle(nil, nil, req)
	}
}

type noopSink struct {
	count int
	done  chan struct{}
	want  int
}

func (s *noopSink) OnReasoningDelta(string) {}
func (s *noopSink) OnAssistantDelta(string) {
	s.count++
	if s.count == s.want && s.done != nil {
		close(s.done)
	}
}
func (s *noopSink) OnToolCallStart(string, string, *protocol.ToolCallDetail) {}
func (s *noopSink) OnToolCallUpdate(string, protocol.ToolCallStatus, *protocol.ToolCallDetail) {
}
func (s *noopSink) OnTodos([]protocol.TodoItem)   {}
func (s *noopSink) OnNotice(string, string)       {}
func (s *noopSink) OnUsage(protocol.SessionUsage) {}

// BenchmarkClientQueueThroughput measures client.run() draining 10,000 events delivered in 64-event batches.
func BenchmarkClientQueueThroughput(b *testing.B) {
	const total = 10000
	const batchSize = 64
	batches := make([][]entry, 0, (total+batchSize-1)/batchSize)
	for start := 0; start < total; start += batchSize {
		end := min(start+batchSize, total)
		batch := make([]entry, end-start)
		for i := range batch {
			batch[i] = entry{
				Seq:    uint64(start + i + 1),
				Kind:   kindAssistant,
				TurnID: "turn-1",
				Text:   "token_text_1234 ",
			}
		}
		batches = append(batches, batch)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		done := make(chan struct{})
		sink := &noopSink{done: done, want: total}
		c := &client{
			sessionID: "se-1",
			turns:     map[string]*clientTurn{"turn-1": {id: "turn-1", sink: sink}},
			discarded: make(map[string]bool),
			asks:      make(map[string]context.CancelFunc),
			subagents: make(map[string]bool),
			session:   &providers.TurnRequest{},
		}
		c.cond = sync.NewCond(&c.mu)
		go c.run()
		for _, batch := range batches {
			c.mu.Lock()
			c.queue = append(c.queue, batch...)
			c.cond.Broadcast()
			c.mu.Unlock()
		}
		<-done
		c.mu.Lock()
		c.over = true
		c.cond.Broadcast()
		c.mu.Unlock()
	}
}
