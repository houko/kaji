package protocol

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func encodedSize(t *testing.T, item TimelineItem) int {
	t.Helper()
	b, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	return len(b)
}

func TestBoundTimelineItemKeepsSmallItems(t *testing.T) {
	item := TimelineItem{Type: TimelineAssistantMessage, ID: "asst-1", Text: "hello", TurnID: "turn-1"}
	if got := BoundTimelineItem(item); !reflect.DeepEqual(got, item) {
		t.Fatalf("small item changed: %+v", got)
	}
}

func TestBoundTimelineItemCutsLargeToolOutput(t *testing.T) {
	path := "/work/" + strings.Repeat("p", 900)
	item := TimelineItem{
		Type:       TimelineToolCall,
		ID:         "call-1",
		CallID:     "call-1",
		ToolName:   "Bash",
		ToolStatus: ToolCallCompleted,
		Detail: &ToolCallDetail{
			Type:     ToolDetailShell,
			Command:  "cat big.log",
			FilePath: path,
			Output:   strings.Repeat("x", 5*1024*1024),
		},
	}
	got := BoundTimelineItem(item)
	if size := encodedSize(t, got); size > TimelineToolCallBudget+1024 {
		t.Fatalf("bounded tool call is %d bytes, budget %d", size, TimelineToolCallBudget)
	}
	if got.CallID != "call-1" || got.Detail.Command != "cat big.log" || got.Detail.FilePath != path {
		t.Fatalf("identity fields were cut: %+v", got.Detail)
	}
	if strings.Count(got.Detail.Output, "…[truncated ") != 1 || !strings.Contains(got.Detail.Output, " MB]") {
		t.Fatalf("missing truncation marker: %.40q", got.Detail.Output)
	}
	if again := BoundTimelineItem(got); !reflect.DeepEqual(again, got) {
		t.Fatal("bounding is not idempotent")
	}
}

func TestBoundTimelineItemKeepsTheEndOfToolOutput(t *testing.T) {
	var lines, chinese, mixed strings.Builder
	for i := range 4000 {
		fmt.Fprintf(&lines, "line %d of a command that prints a great deal\n", i)
		fmt.Fprintf(&chinese, "第%d行，这个命令写了很多内容\n", i)
		fmt.Fprintf(&mixed, "ok 第%d项 \"passed\" 🎉\t%s\n", i, strings.Repeat("=", i%60))
	}
	for name, tc := range map[string]struct {
		output string
		// whole says that the text is broken at line ends.
		whole bool
	}{
		"lines":           {lines.String() + "FAIL: 2 of 900 tests\n", true},
		"chinese":         {chinese.String() + "失败：900 项中有 2 项\n", true},
		"mixed":           {mixed.String() + "FAIL 失败 🎉", true},
		"no line ends":    {strings.Repeat("火", 60*1024) + "失败", false},
		"one line at end": {strings.Repeat("x", 200*1024) + "\nFAIL\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			item := TimelineItem{Type: TimelineToolCall, CallID: "call-1", ToolName: "Bash", ToolStatus: ToolCallRunning, Detail: &ToolCallDetail{Type: ToolDetailShell, Command: "make test", Output: tc.output}}
			got := BoundTimelineItem(item)
			out := got.Detail.Output
			start, end, ok := strings.Cut(out, "\n…[truncated ")
			_, end, okEnd := strings.Cut(end, "]\n")
			if !ok || !okEnd {
				t.Fatalf("no marker on a line of its own in %d bytes", len(out))
			}
			if !strings.HasPrefix(tc.output, start) || !strings.HasSuffix(tc.output, end) {
				t.Fatal("what is left is not the start and the end of the output")
			}
			if len(out) > TimelineToolCallBudget || len(out) < TimelineToolCallBudget*3/4 {
				t.Fatalf("%d bytes are left, budget %d", len(out), TimelineToolCallBudget)
			}
			if len(start) < len(out)/8 || len(end) < len(out)/2 {
				t.Fatalf("kept %d bytes of the start and %d of the end", len(start), len(end))
			}
			if !utf8.ValidString(out) || strings.ContainsRune(out, utf8.RuneError) {
				t.Fatal("a character was cut in two")
			}
			if tc.whole && (tc.output[len(start)] != '\n' || tc.output[len(tc.output)-len(end)-1] != '\n') {
				t.Fatal("a line was cut in two")
			}
			if again := BoundTimelineItem(got); again.Detail.Output != out {
				t.Fatal("bounding is not idempotent")
			}
		})
	}
}

func TestBoundTimelineItemKeepsTheStartOfOtherToolFields(t *testing.T) {
	long := "first line\n" + strings.Repeat("more\n", 60*1024) + "last line"
	item := TimelineItem{Type: TimelineToolCall, CallID: "call-1", ToolName: "Write", Detail: &ToolCallDetail{Type: ToolDetailWrite, Content: long, Output: "data:text/plain," + long, RawInput: map[string]any{"output": long}}}
	got := BoundTimelineItem(item)
	raw, _ := got.Detail.RawInput["output"].(string)
	for name, s := range map[string]string{"content": got.Detail.Content, "raw input": raw} {
		if !strings.HasPrefix(s, "first line\n") || !strings.HasSuffix(s, "]") {
			t.Errorf("%s does not keep its start alone: %.40q", name, s)
		}
	}
	if !strings.HasPrefix(got.Detail.Output, "…[truncated ") {
		t.Errorf("data URL not replaced by marker: %.40q", got.Detail.Output)
	}
}

func TestBoundTimelineItemReplacesDataURL(t *testing.T) {
	item := TimelineItem{
		Type: TimelineUserMessage,
		Text: "see attachment",
		Attachments: []SessionAttachment{{
			Data: "data:image/png;base64," + strings.Repeat("A", 2*1024*1024),
		}},
	}
	got := BoundTimelineItem(item)
	if len(got.Attachments) != 1 {
		t.Fatalf("attachment dropped: %+v", got.Attachments)
	}
	if !strings.HasPrefix(got.Attachments[0].Data, "…[truncated ") {
		t.Fatalf("data URL not replaced by marker: %.40q", got.Attachments[0].Data)
	}
	if got.Text != "see attachment" {
		t.Fatalf("short text changed: %q", got.Text)
	}
}

func TestBoundTimelineItemReplacesBase64AttachmentWhole(t *testing.T) {
	item := TimelineItem{
		Type:        TimelineUserMessage,
		Text:        "screenshot",
		Attachments: []SessionAttachment{{Type: "image", MimeType: "image/png", Data: strings.Repeat("QUJD", 512*1024)}},
	}
	got := BoundTimelineItem(item)
	if !strings.HasPrefix(got.Attachments[0].Data, "…[truncated ") || got.Attachments[0].MimeType != "image/png" {
		t.Fatalf("base64 payload not replaced whole: %.40q", got.Attachments[0].Data)
	}
}

func TestBoundTimelineItemDropsTrailingArrayElements(t *testing.T) {
	todos := make([]TodoItem, 20000)
	for i := range todos {
		todos[i] = TodoItem{ID: "t", Content: "step", Status: "pending"}
	}
	item := TimelineItem{Type: TimelineTodo, Todos: todos}
	got := BoundTimelineItem(item)
	if len(got.Todos) == 0 || len(got.Todos) >= len(todos) {
		t.Fatalf("expected a shorter non-empty todo list, got %d", len(got.Todos))
	}
	if got.Todos[0] != todos[0] {
		t.Fatalf("kept elements changed: %+v", got.Todos[0])
	}
	if again := BoundTimelineItem(got); !reflect.DeepEqual(again, got) {
		t.Fatal("bounding is not idempotent")
	}
}

func TestBoundTimelineItemKeepsUTF8Valid(t *testing.T) {
	item := TimelineItem{Type: TimelineAssistantMessage, Text: strings.Repeat("火", 200*1024)}
	got := BoundTimelineItem(item)
	if !strings.Contains(got.Text, "…[truncated ") {
		t.Fatal("long text not truncated")
	}
	if !json.Valid([]byte(`"`+got.Text+`"`)) || strings.ContainsRune(got.Text, '�') {
		t.Fatal("truncation split a multi-byte character")
	}
}

func TestBoundTimelineItemFittingMediumToolCallAndComplexFallback(t *testing.T) {
	med := TimelineItem{
		Type:       TimelineToolCall,
		ID:         "call-med",
		CallID:     "call-med",
		ToolName:   "Bash",
		ToolStatus: ToolCallCompleted,
		Detail: &ToolCallDetail{
			Type:    ToolDetailShell,
			Command: "go test ./...",
			Output:  strings.Repeat("a", 24*1024),
		},
	}
	if got := BoundTimelineItem(med); !reflect.DeepEqual(got, med) {
		t.Fatal("medium fitting tool call changed")
	}

	withRaw := TimelineItem{
		Type:       TimelineToolCall,
		ID:         "call-raw",
		CallID:     "call-raw",
		ToolName:   "Edit",
		ToolStatus: ToolCallCompleted,
		Detail: &ToolCallDetail{
			Type:     ToolDetailEdit,
			FilePath: "a.go",
			RawInput: map[string]any{"content": strings.Repeat("z", 128*1024)},
		},
	}
	gotRaw := BoundTimelineItem(withRaw)
	if size := encodedSize(t, gotRaw); size > TimelineToolCallBudget+1024 {
		t.Fatalf("bounded tool call with RawInput is %d bytes, budget %d", size, TimelineToolCallBudget)
	}
	if again := BoundTimelineItem(gotRaw); !reflect.DeepEqual(again, gotRaw) {
		t.Fatal("RawInput bounding is not idempotent")
	}
}

func TestBoundTimelineRowPtrZeroAllocOnFittingAndCopyOnOversized(t *testing.T) {
	fit := TimelineRow{
		SessionID: "ag-1",
		Sequence:  7,
		Item: TimelineItem{
			Type:   TimelineAssistantMessage,
			ID:     "msg-7",
			TurnID: "turn-1",
			Text:   "fits comfortably inside budget",
		},
	}
	if got := BoundTimelineRowPtr(&fit); got != &fit {
		t.Fatal("fitting row should return original pointer without copying")
	}
	allocs := testing.AllocsPerRun(100, func() {
		if got := BoundTimelineRowPtr(&fit); got != &fit {
			t.Fatal("unexpected copy")
		}
	})
	if allocs != 0 {
		t.Fatalf("BoundTimelineRowPtr fitting allocs = %v, want 0", allocs)
	}

	bigOut := strings.Repeat("x", 2*TimelineToolCallBudget)
	over := TimelineRow{
		SessionID: "ag-1",
		Sequence:  8,
		Item: TimelineItem{
			Type:       TimelineToolCall,
			ID:         "tc-8",
			CallID:     "call-8",
			ToolName:   "Bash",
			ToolStatus: ToolCallCompleted,
			Detail:     &ToolCallDetail{Type: ToolDetailShell, Command: "cat big", Output: bigOut},
		},
	}
	got := BoundTimelineRowPtr(&over)
	if got == &over {
		t.Fatal("oversized row must return a bounded copy")
	}
	if over.Item.Detail.Output != bigOut {
		t.Fatal("original row was mutated")
	}
	if !strings.Contains(got.Item.Detail.Output, "…[truncated ") {
		t.Fatal("bounded copy was not truncated")
	}
	if BoundTimelineRowPtr(nil) != nil {
		t.Fatal("nil must stay nil")
	}
}
