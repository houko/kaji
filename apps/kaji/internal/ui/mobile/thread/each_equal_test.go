package thread

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestEqualOpenFileTabAndPhoneEntry(t *testing.T) {
	t1 := state.OpenFileTab{Path: "a.go", Content: "v1", Original: "v1", Data: []byte{1, 2}}
	t2 := state.OpenFileTab{Path: "a.go", Content: "v1", Original: "v1", Data: []byte{1, 2}}
	if !workspace.EqualOpenFileTab(t1, t2) {
		t.Fatal("expected equal OpenFileTab")
	}
	t2.Content = "v2"
	if workspace.EqualOpenFileTab(t1, t2) {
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
