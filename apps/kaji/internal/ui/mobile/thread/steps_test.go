//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneStepShowsItsEdit opens the page of an edit on a phone.
func TestPhoneStepShowsItsEdit(t *testing.T) {
	items := []protocol.TimelineItem{{Type: protocol.TimelineToolCall, ToolName: "Edit", CallID: "e", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "a.go", OldString: "one\ntwo\n", NewString: "one\n2\n", Output: "Updated a.go"}}}
	s := startPhone(t, core.Environment{Locale: "en", FontScale: 1}, core.Size{Width: 390, Height: 700}, items, func(cx *core.Scope, app *state.AppState) core.Node {
		return outputPage(cx, app, "a:1")
	})
	s.WaitFor("id:thread-output-text >> id:thread-output-diff", 3*time.Second)
	s.WaitFor("id:thread-output-text >> text:Updated a.go", 3*time.Second)
	if v := s.Find("id:thread-output-diff"); v.Frame.Size.Height < 40 || v.Frame.Size.Width < 300 {
		t.Errorf("the diff takes %v", v.Frame.Size)
	}
}
