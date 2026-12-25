//go:build !js

package workspace

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTaskIconFollowsTheTask(t *testing.T) {
	var todos *core.Signal[[]protocol.TodoItem]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.PhoneTheme(""))
		todos = core.NewSignalFunc(cx, []protocol.TodoItem{{ID: "1", Content: "Run the tests", Status: "pending"}}, nil)
		return taskListPanel(cx, todos.Get)
	})
	icon := func() any {
		t.Helper()
		var ops any
		var walk func(v *nsgotest.View)
		walk = func(v *nsgotest.View) {
			if v.Drawing != nil {
				ops = v.Ops
			}
			for _, c := range v.Children {
				walk(c)
			}
		}
		walk(app.Find("id:track-panel-tasks"))
		if ops == nil {
			t.Fatal("the task has no icon")
		}
		return ops
	}
	// Both are drawn in the same color, so only the glyph can differ.
	before := icon()
	app.Post(func() {
		todos.Set([]protocol.TodoItem{{ID: "1", Content: "Run the tests", Status: "completed"}})
	})
	app.Settle()
	if reflect.DeepEqual(before, icon()) {
		t.Fatal("a completed task still shows the icon of one not started")
	}
}
