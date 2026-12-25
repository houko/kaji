package protocol

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func BenchmarkBoundTimelineItem_SmallFitting(b *testing.B) {
	item := TimelineItem{
		Type:      TimelineAssistantMessage,
		ID:        "asst-12345",
		TurnID:    "turn-98765",
		Text:      "I checked the handler and found that the timeout was caused by the retry loop waiting on a closed channel.",
		TurnModel: "claude-sonnet-4-6",
		TurnUsage: &SessionUsage{InputTokens: 1200, OutputTokens: 340, CachedInputTokens: 800, TotalCostUSD: 0.012},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BoundTimelineItem(item)
	}
}

func BenchmarkBoundTimelineItem_MediumToolCallFitting(b *testing.B) {
	// 24 KiB output: fits inside 64 KiB TimelineToolCallBudget, but len(raw)*8 > budget!
	item := TimelineItem{
		Type:       TimelineToolCall,
		ID:         "call-42",
		TurnID:     "turn-7",
		CallID:     "toolu_01ABCDEF",
		ToolName:   "Bash",
		ToolStatus: ToolCallCompleted,
		Detail: &ToolCallDetail{
			Type:     ToolDetailShell,
			Command:  "go test ./...",
			Cwd:      "/Users/dev/project",
			FilePath: "/Users/dev/project/packages/protocol/timeline_bound.go",
			Output:   strings.Repeat("PASS ok github.com/yldm-ai/kaji/packages/protocol 0.123s\n", 420),
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BoundTimelineItem(item)
	}
}

func BenchmarkBoundTimelineItem_OversizedToolOutput(b *testing.B) {
	item := TimelineItem{
		Type:       TimelineToolCall,
		ID:         "call-big",
		CallID:     "call-big",
		ToolName:   "Bash",
		ToolStatus: ToolCallCompleted,
		Detail: &ToolCallDetail{
			Type:    ToolDetailShell,
			Command: "cat build.log",
			Output:  strings.Repeat("2026-12-25T10:00:00Z INFO compiling module package/foo/bar.go\n", 16000),
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BoundTimelineItem(item)
	}
}

func BenchmarkBoundTimelineItem_OversizedTodos5000(b *testing.B) {
	todos := make([]TodoItem, 5000)
	for i := range todos {
		todos[i] = TodoItem{
			ID:      fmt.Sprintf("todo-%d", i),
			Content: "Verify timeline sync cursor freshness and pagination boundary conditions",
			Status:  "pending",
		}
	}
	item := TimelineItem{
		Type:  TimelineTodo,
		ID:    "todo-list-1",
		Todos: todos,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BoundTimelineItem(item)
	}
}

func BenchmarkBoundTimelineItem_Batch5000Items(b *testing.B) {
	items := make([]TimelineItem, 5000)
	medOut := strings.Repeat("line of build output for benchmark testing\n", 450) // ~19 KiB
	bigOut := strings.Repeat("verbose debug log line\n", 5000)                    // ~115 KiB
	for i := range items {
		switch i % 10 {
		case 0:
			items[i] = TimelineItem{Type: TimelineUserMessage, ID: fmt.Sprintf("u-%d", i), Text: "Please investigate the performance regression in the relay transport layer."}
		case 1, 2, 3, 4:
			items[i] = TimelineItem{Type: TimelineAssistantMessage, ID: fmt.Sprintf("a-%d", i), Text: strings.Repeat("Analyzing the hot path in transport.go and channel.go. ", 12)}
		case 5, 6, 7, 8:
			items[i] = TimelineItem{
				Type:       TimelineToolCall,
				ID:         fmt.Sprintf("tc-%d", i),
				CallID:     fmt.Sprintf("call-%d", i),
				ToolName:   "Bash",
				ToolStatus: ToolCallCompleted,
				Detail:     &ToolCallDetail{Type: ToolDetailShell, Command: "go test", Output: medOut},
			}
		case 9:
			items[i] = TimelineItem{
				Type:       TimelineToolCall,
				ID:         fmt.Sprintf("tcbig-%d", i),
				CallID:     fmt.Sprintf("callbig-%d", i),
				ToolName:   "Bash",
				ToolStatus: ToolCallCompleted,
				Detail:     &ToolCallDetail{Type: ToolDetailShell, Command: "go test -v", Output: bigOut},
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := range items {
			_ = BoundTimelineItem(items[j])
		}
	}
}

func BenchmarkNormalizeSearchText_ASCII(b *testing.B) {
	text := strings.Repeat("Fix WebSocket   Envelope  marshaling and   Noise NK framing in packages/relay/transport.go\n", 10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = NormalizeSearchText(text)
	}
}

func BenchmarkNormalizeSearchText_Unicode(b *testing.B) {
	text := strings.Repeat("Café résumé naïve 日本語テスト がぎぐげご ＡＢＣ１２３  whitespace\t\n", 10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = NormalizeSearchText(text)
	}
}

func BenchmarkSearchSnippet(b *testing.B) {
	text := strings.Repeat("Long preamble paragraph about system architecture and protocol framing details. ", 40) +
		"Then the Café opened at noon with fresh espresso and pastries. " +
		strings.Repeat("Trailing discussion about benchmark results and memory allocations. ", 20)
	terms := []string{"cafe"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = SearchSnippet(text, terms, 140)
	}
}

func BenchmarkParseSearchQuery(b *testing.B) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	q := `in:messages in:tools provider:claude status:running workspace:"Payments API" file:packages/**/*.go after:3d "rate limit" -retry`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = ParseSearchQuery(q, now)
	}
}

func BenchmarkPlainMarkdown_Plain(b *testing.B) {
	text := strings.Repeat("The build completed successfully and all unit tests passed without errors in 120ms. ", 40)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = PlainMarkdown(text)
	}
}

func BenchmarkPlainMarkdown_Rich(b *testing.B) {
	text := strings.Repeat("# Summary\n\n- Updated **transport** in `packages/relay/transport.go` with [details](https://example.com)\n> Note: ~~old~~ *new* path\n```\ncode block\n```\n", 15)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = PlainMarkdown(text)
	}
}

func BenchmarkEnvelopeEncodeDecode(b *testing.B) {
	ev := SessionStreamEvent{
		Type:      StreamTimeline,
		SessionID: "ag-12345",
		TurnID:    "turn-67890",
		Timestamp: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
		Row: &TimelineRow{
			SessionID: "ag-12345",
			Epoch:     1,
			Sequence:  420,
			Timestamp: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
			Item: TimelineItem{
				Type: TimelineAssistantMessage,
				ID:   "msg-420",
				Text: "Here is the streaming delta update for the assistant message.",
			},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		data, err := MarshalSessionPayload(ev)
		if err != nil {
			b.Fatal(err)
		}
		smBytes, err := json.Marshal(SessionMessage{Type: MsgSessionStreamEvent, Data: data})
		if err != nil {
			b.Fatal(err)
		}
		wire, err := json.Marshal(Envelope{Type: EnvelopeSession, Payload: smBytes})
		if err != nil {
			b.Fatal(err)
		}
		var env Envelope
		if err := json.Unmarshal(wire, &env); err != nil {
			b.Fatal(err)
		}
		var sm SessionMessage
		if err := json.Unmarshal(env.Payload, &sm); err != nil {
			b.Fatal(err)
		}
		var out SessionStreamEvent
		if err := json.Unmarshal(sm.Data, &out); err != nil {
			b.Fatal(err)
		}
	}
}
