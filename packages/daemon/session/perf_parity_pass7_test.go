//go:build !js

package session

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func refRowsInPage(rows []protocol.TimelineRow, newest bool) int {
	size := 0
	for n := range rows {
		i := n
		if newest {
			i = len(rows) - 1 - n
		}
		b, err := json.Marshal(&rows[i])
		if size += len(b) + 1; n > 0 && (err != nil || size > protocol.TimelinePageBudget) {
			return n
		}
	}
	return len(rows)
}

func TestRowsInPageExactParity(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name string
		rows []protocol.TimelineRow
	}{
		{
			name: "empty",
			rows: nil,
		},
		{
			name: "small_mixed",
			rows: []protocol.TimelineRow{
				{SessionID: "se-1", Epoch: 1, Sequence: 1, Timestamp: now, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Hello <world> & \"quotes\"\n\u2028"}},
				{SessionID: "se-1", Epoch: 1, Sequence: 2, Timestamp: now, Item: protocol.TimelineItem{
					Type: protocol.TimelineToolCall, CallID: "c1", ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "echo hi", Output: "hi\n", RawInput: map[string]any{"command": "echo hi"}},
				}},
				{SessionID: "se-1", Epoch: 1, Sequence: 3, Timestamp: now, Item: protocol.TimelineItem{
					Type: protocol.TimelineTodo, Todos: []protocol.TodoItem{{ID: "1", Content: "Do work", Status: "completed"}},
				}},
			},
		},
		{
			name: "large_escaped_near_budget",
			rows: func() []protocol.TimelineRow {
				out := make([]protocol.TimelineRow, 20)
				// Heavy escaping (<>&\x00) where 6x expansion matters.
				chunk := strings.Repeat("<>&\x00", 5000)
				for i := range out {
					out[i] = protocol.TimelineRow{
						SessionID: "se-1", Epoch: 1, Sequence: int64(i + 1), Timestamp: now,
						Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: chunk},
					}
				}
				return out
			}(),
		},
		{
			name: "over_budget_plain",
			rows: func() []protocol.TimelineRow {
				out := make([]protocol.TimelineRow, 50)
				chunk := strings.Repeat("x", 60*1024)
				for i := range out {
					out[i] = protocol.TimelineRow{
						SessionID: "se-1", Epoch: 1, Sequence: int64(i + 1), Timestamp: now,
						Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: chunk},
					}
				}
				return out
			}(),
		},
		{
			name: "single_huge_row",
			rows: []protocol.TimelineRow{
				{SessionID: "se-1", Epoch: 1, Sequence: 1, Timestamp: now, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: strings.Repeat("z", protocol.TimelinePageBudget+100)}},
			},
		},
	}

	for _, tc := range cases {
		for _, newest := range []bool{false, true} {
			got := rowsInPage(tc.rows, newest)
			want := refRowsInPage(tc.rows, newest)
			if got != want {
				t.Errorf("%s (newest=%v): rowsInPage = %d, want %d", tc.name, newest, got, want)
			}
		}
	}
}

func TestSentenceAndContextExceededParity(t *testing.T) {
	refSentence := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		if r := []rune(s); len(r) > swarmDetailLimit {
			s = string(r[:swarmDetailLimit]) + "…"
		}
		if s == "" || strings.ContainsAny(s[len(s)-1:], ".!?") || strings.HasSuffix(s, "…") {
			return s
		}
		return s + "."
	}
	sentences := []string{
		"", "   ", "hello", "hello.", "hello!", "hello?", "hello…",
		"  multiple\tspaces\nand\r\nlines  ",
		strings.Repeat("日本語テスト ", 60),
		strings.Repeat("a", swarmDetailLimit),
		strings.Repeat("a", swarmDetailLimit+1),
	}
	for _, s := range sentences {
		if got, want := sentence(s), refSentence(s); got != want {
			t.Errorf("sentence(%q) = %q, want %q", s, got, want)
		}
	}

	refCtx := regexp.MustCompile(`(?i)prompt is too long|context[ _-]?window[ _-]?exceeded|context_length_exceeded|maximum context length|context ?overflow|exceeds? the (?:model'?s? )?context (?:window|length|limit)|input is too long for (?:the )?requested model`)
	errCases := []string{
		"normal error",
		"prompt is too long",
		"PROMPT IS TOO LONG: 200k",
		"context_window_exceeded",
		"context-window-exceeded",
		"context window exceeded",
		"contextwindowexceeded",
		"context_length_exceeded",
		"maximum context length is 128000",
		"ContextOverflowError",
		"context overflow",
		"exceed the model's context limit",
		"exceeds the context window",
		"exceeds the models context length",
		"input is too long for requested model",
		"input is too long for the requested model",
		"context canceled by user",
	}
	for _, msg := range errCases {
		got := isContextWindowExceeded(errors.New(msg))
		want := refCtx.MatchString(msg)
		if got != want {
			t.Errorf("isContextWindowExceeded(%q) = %v, want %v", msg, got, want)
		}
	}
}
