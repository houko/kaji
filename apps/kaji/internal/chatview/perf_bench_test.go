package chatview

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchChatRows(turns, rowsPerTurn int) []protocol.TimelineRow {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	rows := make([]protocol.TimelineRow, 0, turns*rowsPerTurn)
	var seq int64 = 1
	for turn := 0; turn < turns; turn++ {
		turnID := fmt.Sprintf("turn-%d", turn)
		rows = append(rows, protocol.TimelineRow{
			Sequence:  seq,
			Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{
				Type:   protocol.TimelineUserMessage,
				TurnID: turnID,
				Text:   fmt.Sprintf("Implement feature %d", turn),
			},
		})
		seq++
		for r := 1; r < rowsPerTurn-1; r++ {
			var item protocol.TimelineItem
			switch r % 6 {
			case 0:
				item = protocol.TimelineItem{Type: protocol.TimelineReasoning, TurnID: turnID, Text: "Thinking step"}
			case 1:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Read", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: fmt.Sprintf("internal/pkg%d/file%d.go", turn%8, r%4)}}
			case 2:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Edit", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: fmt.Sprintf("internal/pkg%d/file%d.go", turn%8, r%3)}}
			case 3:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."}}
			case 4:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "mcp__web_search", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Query: "golang slices"}}
			case 5:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Grep", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "TimelineRow"}}
			}
			rows = append(rows, protocol.TimelineRow{
				Sequence:  seq,
				Timestamp: t0.Add(time.Duration(seq) * time.Second),
				Item:      item,
			})
			seq++
		}
		rows = append(rows, protocol.TimelineRow{
			Sequence:  seq,
			Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				TurnID:    turnID,
				Text:      fmt.Sprintf("Done with feature %d.", turn),
				Streaming: turn == turns-1,
			},
		})
		seq++
	}
	return rows
}

func BenchmarkProjectCollapseTurns_2000Rows(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows[len(rows)-1].Item.Text = "Streaming token update"
		entries := Project(rows, DisplayCollapseTurns, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkProjectCollapseTurns_2000Rows_Expanded(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	expanded := func(hostSeq int64) bool { return hostSeq%40 == 1 }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entries := Project(rows, DisplayCollapseTurns, false, expanded)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkProjectCollapseToolCalls_2000Rows(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entries := Project(rows, DisplayCollapseToolCalls, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkPhoneTurns_2000Rows(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entries := PhoneTurns(rows, true, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkSummarize_100Calls(b *testing.B) {
	rows := makeBenchChatRows(1, 102)
	calls := rows[1 : len(rows)-1]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := Summarize(calls)
		if !s.HasWork() {
			b.Fatal("expected work")
		}
	}
}

func BenchmarkClassifyLink(b *testing.B) {
	cases := []string{
		"https://github.com/yldm-ai/kaji/pull/123",
		"apps/kaji/internal/state/state.go:3284",
		"/repo/kaji/apps/kaji/internal/chatview/projection.go#L42-L80",
		"file:///repo/kaji/README.md#L10",
		"#section-anchor",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ClassifyLink(cases[i%len(cases)], "/repo/kaji")
	}
}

func TestClassifyLinkAndDirectSearchFastPathParity(t *testing.T) {
	cases := []struct {
		href string
		root string
		want Link
	}{
		{"file:///repo/kaji/README.md#L10", "/repo/kaji", Link{Kind: LinkFile, Path: "README.md", Place: Place{Line: 10}}},
		{"file:///other/a//b/../c.go#L42-L50", "/repo/kaji", Link{Kind: LinkFile, Path: "/other/a/c.go", Place: Place{Line: 42, EndLine: 50}}},
		{"file:///repo/kaji/with%20space.md#L3", "/repo/kaji", Link{Kind: LinkFile, Path: "with space.md", Place: Place{Line: 3}}},
		{"./apps/kaji/main.go:12:4", "/repo/kaji", Link{Kind: LinkFile, Path: "apps/kaji/main.go", Place: Place{Line: 12, Column: 4}}},
		{"apps/kaji/main.go:12-20", "/repo/kaji", Link{Kind: LinkFile, Path: "apps/kaji/main.go", Place: Place{Line: 12, EndLine: 20}}},
		{"https://example.com/a:10", "/repo/kaji", Link{Kind: LinkExternal, URL: "https://example.com/a:10"}},
	}
	for _, tc := range cases {
		if got := ClassifyLink(tc.href, tc.root); got != tc.want {
			t.Errorf("ClassifyLink(%q, %q) = %+v, want %+v", tc.href, tc.root, got, tc.want)
		}
	}
	searchCases := map[string]bool{
		"web_search":      true,
		"WEB_SEARCH":      true,
		"mcp__web_search": true,
		"  llm_context ":  true,
		"tool.LLM_Context": true,
		"myweb_search":    false,
		"search":          false,
	}
	for name, want := range searchCases {
		if got := isDirectSearchTool(name); got != want {
			t.Errorf("isDirectSearchTool(%q) = %v, want %v", name, got, want)
		}
	}
}
