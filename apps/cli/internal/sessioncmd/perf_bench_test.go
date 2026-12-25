//go:build !js

package sessioncmd

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchmarkTimelineRows(n int) []protocol.TimelineRow {
	rows := make([]protocol.TimelineRow, n)
	body := strings.Repeat("Investigated the root cause across handlers and updated the cache layer. ", 8)
	for i := range rows {
		seq := int64(i + 1)
		switch i % 4 {
		case 0:
			rows[i] = protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type: protocol.TimelineUserMessage,
					Text: fmt.Sprintf("Task %d: optimize module %d", i, i%10),
				},
			}
		case 1:
			rows[i] = protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ToolName:   "Bash",
					ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{
						Command: fmt.Sprintf("go test -run TestModule%d ./packages/...", i),
					},
				},
			}
		case 2:
			rows[i] = protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type: protocol.TimelineReasoning,
					Text: body,
				},
			}
		default:
			rows[i] = protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type: protocol.TimelineAssistantMessage,
					Text: body,
				},
			}
		}
	}
	return rows
}

func BenchmarkTimelineWriterHistoryText(b *testing.B) {
	rows := makeBenchmarkTimelineRows(400)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tw := newTimelineWriter(io.Discard, "", false, false)
		tw.writeHistory(rows)
	}
}

func BenchmarkTimelineWriterHistoryJSON(b *testing.B) {
	rows := makeBenchmarkTimelineRows(400)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tw := newTimelineWriter(io.Discard, "", true, false)
		tw.writeHistory(rows)
	}
}

func BenchmarkMatchesTimelineFilter(b *testing.B) {
	item := protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolStatus: protocol.ToolCallCompleted}
	filters := []string{"", "tools", "text", "errors", "permissions"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = matchesTimelineFilter(item, filters[i%len(filters)])
	}
}
