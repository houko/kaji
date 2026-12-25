package workspace

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestEqualChatEntryDetectsChanges(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	exitZero := 0
	exitOne := 1
	base := chatview.Entry{
		Kind: chatview.EntryRow,
		Key:  "r:1",
		Row: protocol.TimelineRow{
			SessionID: "ag-1",
			Sequence:  1,
			Timestamp: now,
			Item: protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ToolName:   "shell",
				ToolStatus: protocol.ToolCallCompleted,
				Detail: &protocol.ToolCallDetail{
					Type:     protocol.ToolDetailShell,
					Command:  "go test ./...",
					ExitCode: &exitZero,
					Output:   "ok",
				},
			},
		},
	}
	same := base
	same.Row.Timestamp = now.In(time.FixedZone("JST", 9*3600))
	sameDetail := *base.Row.Item.Detail
	sameExit := 0
	sameDetail.ExitCode = &sameExit
	same.Row.Item.Detail = &sameDetail
	if !equalChatEntry(base, same) {
		t.Fatal("expected structurally equal chat entries to match")
	}

	diffText := base
	diffText.Row.Item.Text = "changed"
	if equalChatEntry(base, diffText) {
		t.Fatal("expected Text change to be detected")
	}

	diffExit := base
	diffDetail := *base.Row.Item.Detail
	diffDetail.ExitCode = &exitOne
	diffExit.Row.Item.Detail = &diffDetail
	if equalChatEntry(base, diffExit) {
		t.Fatal("expected Detail.ExitCode change to be detected")
	}

	diffReply := base
	diffReply.LastReply = true
	if equalChatEntry(base, diffReply) {
		t.Fatal("expected LastReply change to be detected")
	}
}

func TestEqualOpenFileTabAndPhoneEntry(t *testing.T) {
	t1 := state.OpenFileTab{Path: "a.go", Content: "v1", Original: "v1", Data: []byte{1, 2}}
	t2 := state.OpenFileTab{Path: "a.go", Content: "v1", Original: "v1", Data: []byte{1, 2}}
	if !equalOpenFileTab(t1, t2) {
		t.Fatal("expected equal OpenFileTab")
	}
	t2.Content = "v2"
	if equalOpenFileTab(t1, t2) {
		t.Fatal("expected Content change to be detected")
	}

	pe1 := chatview.PhoneEntry{
		Kind:  chatview.PhoneWork,
		Key:   "w:1",
		Turn:  1,
		Steps: []protocol.TimelineRow{{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "a"}}},
	}
	pe2 := pe1
	pe2.Steps = []protocol.TimelineRow{{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "b"}}}
	if equalPhoneEntry(pe1, pe2) {
		t.Fatal("expected PhoneEntry.Steps change to be detected")
	}
}

func TestQuestionThatTurnsOptionsOnlyIsAnotherQuestion(t *testing.T) {
	q := protocol.SessionQuestionItem{Question: "Which one?", Options: []protocol.SessionQuestionOption{{Label: "A"}, {Label: "B"}}}
	only := q
	only.OptionsOnly = true
	if !equalQuestionItem(q, q) || equalQuestionItem(q, only) {
		t.Fatal("expected OptionsOnly change to be detected")
	}
}

func TestEachFuncChatEntryO1Invalidation(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	entries := make([]chatview.Entry, 40)
	for i := range entries {
		entries[i] = chatview.Entry{
			Kind: chatview.EntryRow,
			Key:  fmt.Sprintf("r:%d", i+1),
			Row: protocol.TimelineRow{
				SessionID: "ag-1",
				Sequence:  int64(i + 1),
				Timestamp: now,
				Item: protocol.TimelineItem{
					Type: protocol.TimelineAssistantMessage,
					Text: fmt.Sprintf("msg-%d", i),
				},
			},
		}
	}
	reads := map[string]int{}
	var sig *core.Signal[[]chatview.Entry]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sig = core.NewSignalFunc(cx, entries, nil)
		return core.View{Children: []core.Node{
			core.EachFunc(sig.Get, func(e chatview.Entry) string { return e.Key }, equalChatEntry,
				func(cx *core.Scope, item func() chatview.Entry, _ func() int) core.Node {
					return core.Text{ContentFunc: func() string {
						e := item()
						reads[e.Key]++
						return e.Row.Item.Text
					}}
				}),
		}}
	})
	app.Settle()

	next := make([]chatview.Entry, len(entries))
	copy(next, entries)
	next[len(next)-1].Row.Item.Text = "streaming-chunk-1"
	app.Post(func() { sig.Set(next) })
	app.Settle()

	woken := 0
	for k, n := range reads {
		if k == "r:40" {
			if n != 2 {
				t.Fatalf("changed row r:40 reads = %d, want 2", n)
			}
		} else if n != 1 {
			woken++
		}
	}
	if woken != 0 {
		t.Fatalf("%d unchanged rows re-evaluated, want 0", woken)
	}
}
