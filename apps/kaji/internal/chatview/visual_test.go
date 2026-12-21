package chatview

import (
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProjectKeepsVisualsAboveTheReplyOfAFoldedTurn(t *testing.T) {
	rows := []protocol.TimelineRow{
		user(1, "chart it"),
		tool(2, "mcp__kaji__render_visual", protocol.ToolDetailPlainText, "", protocol.ToolCallCompleted),
		{Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineVisual, VisualID: "v1", Title: "Chart"}},
		tool(4, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCompleted),
		reply(5, "done"),
	}
	got := Project(rows, DisplayCollapseTurns, false, nil)
	if want := []string{"r:1", "t:1", "r:3", "r:5"}; !reflect.DeepEqual(keys(got), want) {
		t.Fatalf("keys = %v, want %v", keys(got), want)
	}
}
