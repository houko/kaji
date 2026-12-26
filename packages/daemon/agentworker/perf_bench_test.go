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

func BenchmarkEntryBatchMarshalUnmarshal64(b *testing.B) {
	batch := make([]entry, 64)
	for i := range batch {
		batch[i] = entry{
			Seq:    uint64(i + 1),
			Kind:   kindAssistant,
			TurnID: "turn-01234567",
			Text:   "token_chunk_with\nnewline \"quote\" and plain prose ",
		}
	}
	b.Run("Marshal", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			raw, err := json.Marshal(batch)
			if err != nil || len(raw) == 0 {
				b.Fatal(err)
			}
		}
	})
	raw, err := json.Marshal(batch)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("Unmarshal", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var out []entry
			if err := json.Unmarshal(raw, &out); err != nil || len(out) != len(batch) {
				b.Fatalf("unmarshal: len=%d err=%v", len(out), err)
			}
		}
	})
	wireBatch := entryBatch(batch)
	b.Run("WireBatchMarshal", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			raw, err := json.Marshal(wireBatch)
			if err != nil || len(raw) == 0 {
				b.Fatal(err)
			}
		}
	})
	wireRaw, err := json.Marshal(wireBatch)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("WireBatchUnmarshal", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var out entryBatch
			if err := json.Unmarshal(wireRaw, &out); err != nil || len(out) != len(batch) {
				b.Fatalf("wire unmarshal: len=%d err=%v", len(out), err)
			}
		}
	})
}

func TestEntryBatchFastCodecParity(t *testing.T) {
	batches := [][]entry{
		nil,
		{},
		{
			{Seq: 1, Kind: kindAssistant, TurnID: "turn-1", Text: "hello world"},
			{Seq: 2, Kind: kindAssistant, TurnID: "turn-1", Text: "line1\nline2\r\n\t\"quoted\" \\slash\\"},
			{Seq: 3, Kind: kindReasoning, TurnID: "turn-1", Text: "日本語 café 🚀"},
			{Seq: 4, Kind: kindReplayed},
		},
		{
			{Seq: 10, Kind: kindAssistant, TurnID: "turn-2", Text: "with <html> & \u2028 \u2029 \x00"},
			{Seq: 11, Kind: kindToolStart, TurnID: "turn-2", extra: &entryExtra{CallID: "c-1", Tool: "Bash", Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test"}}},
			{Seq: 12, Kind: kindAssistant, TurnID: "turn-2", Text: "after tool"},
		},
	}
	for bi, entries := range batches {
		wantBytes, err := json.Marshal(entries)
		if err != nil {
			t.Fatalf("batch %d ref marshal: %v", bi, err)
		}
		gotBytes, err := json.Marshal(entryBatch(entries))
		if err != nil {
			t.Fatalf("batch %d wire marshal: %v", bi, err)
		}
		if string(gotBytes) != string(wantBytes) {
			t.Fatalf("batch %d marshal mismatch:\ngot:  %s\nwant: %s", bi, gotBytes, wantBytes)
		}
		var round entryBatch
		if err := json.Unmarshal(gotBytes, &round); err != nil {
			t.Fatalf("batch %d wire unmarshal: %v", bi, err)
		}
		var ref []entry
		if err := json.Unmarshal(gotBytes, &ref); err != nil {
			t.Fatalf("batch %d ref unmarshal: %v", bi, err)
		}
		if (round == nil) != (ref == nil) || len(round) != len(ref) {
			t.Fatalf("batch %d len/nil mismatch: got=%v want=%v", bi, round, ref)
		}
		for i := range round {
			if round[i].Seq != ref[i].Seq || round[i].Kind != ref[i].Kind || round[i].TurnID != ref[i].TurnID || round[i].Text != ref[i].Text || (round[i].extra != nil) != (ref[i].extra != nil) {
				t.Fatalf("batch %d item %d mismatch: got=%+v want=%+v", bi, i, round[i], ref[i])
			}
		}
	}
}

func TestEntryFastCodecParity(t *testing.T) {
	cases := []entry{
		{Seq: 1, Kind: kindAssistant, TurnID: "turn-1", Text: "hello world"},
		{Seq: 2, Kind: kindReasoning, TurnID: "turn-2", Text: "line1\nline2\r\n\t\"quoted\" \\slash\\ <html> & \u2028 \u2029 \x00 \x1f"},
		{Seq: 3, Kind: kindReplayed},
		{Seq: 4, Kind: kindBegin, TurnID: "turn-auto"},
		{Seq: 5, Kind: kindAssistant, TurnID: "turn-utf8", Text: "日本語テスト café 🚀 " + string([]byte{0xff, 0xfe})},
		{Seq: 6, Kind: kindToolStart, TurnID: "turn-1", extra: &entryExtra{CallID: "c-1", Tool: "Bash", Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test"}}},
	}
	for i, tc := range cases {
		gotBytes, err := json.Marshal(tc)
		if err != nil {
			t.Fatalf("case %d marshal: %v", i, err)
		}
		if tc.extra == nil {
			wantBytes, err := json.Marshal(entryHotWire{
				Seq:    tc.Seq,
				Kind:   tc.Kind.wireString(),
				TurnID: tc.TurnID,
				Text:   tc.Text,
			})
			if err != nil {
				t.Fatalf("case %d ref marshal: %v", i, err)
			}
			if string(gotBytes) != string(wantBytes) {
				t.Fatalf("case %d marshal mismatch:\ngot:  %s\nwant: %s", i, gotBytes, wantBytes)
			}
		}
		var round entry
		if err := json.Unmarshal(gotBytes, &round); err != nil {
			t.Fatalf("case %d unmarshal: %v", i, err)
		}
		var refWire entryFullWire
		if err := json.Unmarshal(gotBytes, &refWire); err != nil {
			t.Fatalf("case %d ref unmarshal: %v", i, err)
		}
		if round.Seq != refWire.Seq || round.Kind != parseEntryKind(refWire.Kind) || round.TurnID != refWire.TurnID || round.Text != refWire.Text {
			t.Fatalf("case %d unmarshal mismatch: got=%+v ref=%+v", i, round, refWire)
		}
		if (tc.extra != nil) != (round.extra != nil) {
			t.Fatalf("case %d extra presence mismatch", i)
		}
	}
}
