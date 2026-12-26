package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// atCodeSize shows the diff or editor build makes at the user's code size. NSGo reads their font size once, so build runs again as the code size or the interface size changes.
func atCodeSize(app *state.AppState, build func(cx *core.Scope, size core.Points) core.Node) core.Node {
	return core.Each(func() []core.Points { return []core.Points{app.CodeFontSize()} }, func(size core.Points) core.Points { return size },
		func(cx *core.Scope, size func() core.Points, _ func() int) core.Node { return build(cx, size()) })
}
