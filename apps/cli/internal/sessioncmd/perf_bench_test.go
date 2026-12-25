//go:build !js

package sessioncmd

import (
	"bytes"
	"encoding/json"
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

func TestAppendTimelineItemJSONParity(t *testing.T) {
	codeZero := 0
	codeNonZero := 2
	items := []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, Text: "Hello <world> & \"friends\"\nline2\t\\end\u2028\u2029", CheckpointRef: "cp1", EndCheckpointRef: "cp2"},
		{Type: protocol.TimelineAssistantMessage, ID: "m1", TurnID: "t1", ProviderMessageID: "pm1", Text: "Reply with emoji 🚀 and control \x01", Streaming: true, TurnDurationMs: 1234, TurnModel: "claude-4"},
		{Type: protocol.TimelineToolCall, CallID: "c1", ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "echo 'a&b' > /tmp/x", Cwd: "/repo", ExitCode: &codeZero, Output: "ok\n"}},
		{Type: protocol.TimelineToolCall, CallID: "c2", ToolName: "Edit", ToolStatus: protocol.ToolCallFailed, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "a.go", OldString: "old", NewString: "new", ExitCode: &codeNonZero, Description: "edit"}},
		{Type: protocol.TimelineNotification, Severity: "warning", ErrorCode: "E_WARN", Text: "heads up", FromProvider: "a", ToProvider: "b", PluginID: "p1", Title: "T", VisualID: "v1", VisualHeight: 320},
	}
	for _, strip := range []bool{false, true} {
		for i, it := range items {
			got, ok := appendTimelineItemJSON(nil, &it, strip)
			if !ok {
				t.Fatalf("item %d (strip=%v): expected fast JSON path", i, strip)
			}
			cmp := it
			if strip {
				cmp.CheckpointRef, cmp.EndCheckpointRef, cmp.TurnDiff = "", "", nil
			}
			want, err := json.Marshal(cmp)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("item %d (strip=%v) JSON mismatch:\ngot:  %s\nwant: %s", i, strip, got, want)
			}
		}
	}
}
