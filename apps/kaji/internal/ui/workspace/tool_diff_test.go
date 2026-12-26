//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestOpenedStepShowsItsEdit opens an edit, which comes as a diff with what the tool said under it, and a tool that said nothing, which shows what it was given.
func TestOpenedStepShowsItsEdit(t *testing.T) {
	row := func(seq int64, name string, d protocol.ToolCallDetail) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "a", Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: name, CallID: name, ToolStatus: protocol.ToolCallCompleted, Detail: &d}}
	}
	rows := []protocol.TimelineRow{
		row(1, "Edit", protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "a.go", OldString: "one\ntwo\n", NewString: "one\n2\n", Output: "Updated a.go"}),
		row(2, "Write", protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "b.go", Content: "package b\n"}),
		row(3, "WebLookup", protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"query": "a < b"}}),
	}
	open := func(i int) *nsgotest.App {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
			item := rows[i]
			return TimelineRowNode(cx, app, func() string { return "a" }, func() protocol.TimelineRow { return item }, chat.NewConversationState(cx), nil)
		}, nsgotest.Size(700, 500))
		app.Press("role:button >> nth=0")
		return app
	}

	app := open(0)
	app.WaitFor("id:tool-diff", 3*time.Second)
	app.WaitFor("id:tool-log >> text:Updated a.go", 3*time.Second)
	app.Settle()
	if h := app.Find("id:tool-diff").Frame.Size.Height; h < 3*toolDiffLine || h > 5*toolDiffLine {
		t.Errorf("the diff of three lines is %v high", h)
	}

	app = open(1)
	app.WaitFor("id:tool-diff", 3*time.Second)
	if app.Exists("id:tool-log") {
		t.Error("a written file shows its text a second time")
	}

	app = open(2)
	app.WaitFor(`id:tool-log >> text:/"query": "a < b"/`, 3*time.Second)
	if app.Exists("id:tool-diff") {
		t.Error("a tool that edits nothing shows a diff")
	}
}
