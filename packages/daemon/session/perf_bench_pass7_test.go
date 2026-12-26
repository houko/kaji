//go:build !js

package session

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkRowsInPage_40Fitting(b *testing.B) {
	now := time.Now().UTC()
	rows := make([]protocol.TimelineRow, 40)
	for i := range rows {
		if i%2 == 0 {
			rows[i] = protocol.TimelineRow{
				SessionID: "se-1",
				Epoch:     1,
				Sequence:  int64(i + 1),
				Timestamp: now,
				Item: protocol.TimelineItem{
					Type:   protocol.TimelineAssistantMessage,
					ID:     fmt.Sprintf("asst-%d", i),
					TurnID: "turn-1",
					Text:   strings.Repeat("Assistant response detailing the code changes and test verification steps. ", 6),
				},
			}
		} else {
			rows[i] = protocol.TimelineRow{
				SessionID: "se-1",
				Epoch:     1,
				Sequence:  int64(i + 1),
				Timestamp: now,
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ID:         fmt.Sprintf("call-%d", i),
					TurnID:     "turn-1",
					CallID:     fmt.Sprintf("call-%d", i),
					ToolName:   "Bash",
					ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{
						Type:    protocol.ToolDetailShell,
						Command: "go test ./packages/daemon/session/...",
						Output:  strings.Repeat("PASS ok github.com/yldm-ai/kaji/packages/daemon/session 0.42s\n", 10),
					},
				},
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if n := rowsInPage(rows, true); n != len(rows) {
			b.Fatalf("got %d, want %d", n, len(rows))
		}
	}
}

func BenchmarkRowsInPage_OverBudget(b *testing.B) {
	now := time.Now().UTC()
	rows := make([]protocol.TimelineRow, 60)
	big := strings.Repeat("a", 50*1024)
	for i := range rows {
		rows[i] = protocol.TimelineRow{
			SessionID: "se-1",
			Epoch:     1,
			Sequence:  int64(i + 1),
			Timestamp: now,
			Item: protocol.TimelineItem{
				Type:   protocol.TimelineAssistantMessage,
				ID:     fmt.Sprintf("asst-%d", i),
				TurnID: "turn-1",
				Text:   big,
			},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if n := rowsInPage(rows, true); n == 0 || n >= len(rows) {
			b.Fatalf("unexpected n=%d", n)
		}
	}
}

func BenchmarkChangeRequestMentions_200Rows(b *testing.B) {
	noPR := make([]protocol.TimelineRow, 200)
	withPR := make([]protocol.TimelineRow, 200)
	for i := range 200 {
		var r protocol.TimelineRow
		if i%2 == 0 {
			r = protocol.TimelineRow{
				Sequence: int64(i + 1),
				Item: protocol.TimelineItem{
					Type: protocol.TimelineAssistantMessage,
					Text: "Updated the implementation and checked docs at https://pkg.go.dev/encoding/json for details.",
				},
			}
		} else {
			r = protocol.TimelineRow{
				Sequence: int64(i + 1),
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ToolName:   "Bash",
					ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{
						Type:    protocol.ToolDetailShell,
						Command: "go test -count=1 ./packages/daemon/...",
						Output:  "ok github.com/yldm-ai/kaji/packages/daemon/session 1.2s\n",
					},
				},
			}
		}
		noPR[i] = r
		withPR[i] = r
	}
	withPR[199].Item.Detail = &protocol.ToolCallDetail{
		Type:    protocol.ToolDetailShell,
		Command: "gh pr create --title 'perf'",
		Output:  "https://github.com/yldm-ai/kaji/pull/690\n",
	}
	b.Run("NoPR", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if m := ChangeRequestMentions(noPR); len(m) != 0 {
				b.Fatalf("got %v", m)
			}
		}
	})
	b.Run("WithPR", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if m := ChangeRequestMentions(withPR); len(m) != 1 || !m[0].Created {
				b.Fatalf("got %v", m)
			}
		}
	})
}

func BenchmarkActivityLine_ToolAndTodo(b *testing.B) {
	tool := protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ToolName:   "Bash",
		ToolStatus: protocol.ToolCallCompleted,
		Detail: &protocol.ToolCallDetail{
			Type:    protocol.ToolDetailShell,
			Command: "go test ./packages/daemon/session/...",
		},
	}
	todo := protocol.TimelineItem{
		Type: protocol.TimelineTodo,
		Todos: []protocol.TodoItem{
			{ID: "1", Content: "Profile hot paths", Status: "completed"},
			{ID: "2", Content: "Implement optimizations", Status: "in_progress"},
			{ID: "3", Content: "Verify with race detector", Status: "pending"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if activityLine(tool) == "" || activityLine(todo) == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkRenderAndBudgetWindows_100(b *testing.B) {
	entries := make([]readEntry, 200)
	lines := make(map[int64]string, 200)
	pinned := make(map[int]bool, 20)
	rest := make(map[int]bool, 100)
	for i := range entries {
		seq := int64(i + 1)
		entries[i] = readEntry{seq: seq}
		lines[seq] = fmt.Sprintf("[Tool] Read packages/daemon/session/file_%d.go (completed)", i)
		if i < 20 {
			pinned[i] = true
		} else if i < 120 {
			rest[i] = true
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		chosen, _ := budgetWindows(entries, pinned, rest, lines, 12000)
		if out := renderWindows(entries, chosen, lines); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkIsContextWindowExceeded(b *testing.B) {
	missErr := errors.New("connection reset by peer while reading response body from upstream proxy")
	hitErr := errors.New("API Error 400: prompt is too long: 214532 tokens > 200000 maximum")
	b.Run("Miss", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if isContextWindowExceeded(missErr) {
				b.Fatal("unexpected")
			}
		}
	})
	b.Run("Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if !isContextWindowExceeded(hitErr) {
				b.Fatal("expected hit")
			}
		}
	})
}

func BenchmarkSentence_SwarmDetail(b *testing.B) {
	inputs := []string{
		"Its worker failed   with   an unexpected\n\terror   during   build",
		"It finished its task.",
		strings.Repeat("long error detail message with spaces ", 20),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if s := sentence(inputs[i%len(inputs)]); s == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkShareOfReports_20Sessions(b *testing.B) {
	report := strings.Repeat("Session completed task and verified tests across all affected modules. ", 120)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if out := shareOfReports(report, 20); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}
