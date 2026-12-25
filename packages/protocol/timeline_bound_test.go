package protocol

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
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
	if !strings.HasSuffix(got.Detail.Output, " MB]") || !strings.Contains(got.Detail.Output, "…[truncated ") {
		t.Fatalf("missing truncation marker: %q", got.Detail.Output[len(got.Detail.Output)-40:])
	}
	if again := BoundTimelineItem(got); !reflect.DeepEqual(again, got) {
		t.Fatal("bounding is not idempotent")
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
