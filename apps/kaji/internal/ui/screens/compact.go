package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// compactMemo reports whether the window is a compact, phone-width layout.
func compactMemo(cx *core.Scope) *core.Memo[bool] {
	return core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return w > 0 && w < theme.CompactBreakpoint
	})
}

// phoneLayout reports whether the screen shows as a page of the phone shell, which a phone on its side has too, or in a window as narrow as one.
func phoneLayout(cx *core.Scope, app *state.AppState) *core.Memo[bool] {
	narrow := compactMemo(cx)
	return core.NewMemo(cx, func() bool { return app.CompactLayout.Get() || narrow.Get() })
}

// compactPadding is a screen's content inset on a compact layout, where the desktop's 24 points waste a phone's width.
func compactPadding(compact *core.Memo[bool], wide core.Edges) func() core.Style {
	return func() core.Style {
		if compact.Get() {
			return core.Style{Padding: core.Edges{Top: 12, Right: 16, Bottom: wide.Bottom, Left: 16}, PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}}
		}
		return core.Style{Padding: wide}
	}
}

// phoneLine is a row of a phone's list inside a page's side padding, whose hairline runs to the page's edge.
func phoneLine(cx *core.Scope, pad core.Points) core.Style {
	return core.Style{Margin: core.Edges{Right: -16}, Padding: core.Edges{Top: pad, Right: 16, Bottom: pad}, Borders: core.Edges{Bottom: 1}, BorderColors: core.EdgeColors{Bottom: ui.ColorsOf(cx).Line()}}
}

// fieldWidth sizes a form row's input: its desktop width, or on a phone at most a little under half the window, so the row's title keeps room for one line.
func fieldWidth(cx *core.Scope, width core.Points) func() core.Style {
	return func() core.Style {
		if w := cx.Env().Window().Width; w > 0 && w < theme.CompactBreakpoint {
			return core.Style{Width: core.Pt(min(width, w*0.45))}
		}
		return core.Style{Width: core.Pt(width)}
	}
}
