package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// editorQuote floats a Quote button over what is selected in the code editor, as quoteSelectionButton does over rendered text.
type editorQuote struct {
	app *state.AppState
	ref *editor.Ref
	// selected is whether the user selected text that can be quoted, and place where the button goes, in the editor.
	selected *core.Signal[bool]
	place    *core.Signal[core.Point]
	// height is how tall the editor is.
	height core.Points
}

const quoteButtonHeight core.Points = 28

func newEditorQuote(cx *core.Scope, app *state.AppState, ref *editor.Ref) *editorQuote {
	q := &editorQuote{app: app, ref: ref, selected: core.NewSignal(cx, false), place: core.NewSignal(cx, core.Point{})}
	cx.Effect(func() {
		app.OpenFilePath.Get()
		q.selected.Set(false)
	})
	return q
}

func (q *editorQuote) selectionChanged(sels []editor.Selection) {
	// Several selections have no single place to quote from.
	text := q.ref.SelectedText()
	// A match of the find bar is selected by the app, not by the user.
	match := q.app.PaneFindOpen.GetUntracked() && strings.EqualFold(text, FindQuery(q.app))
	q.selected.Set(len(sels) == 1 && sels[0].Anchor != sels[0].Head && strings.TrimSpace(text) != "" && !match)
	q.put()
}

func (q *editorQuote) scrolled(core.ScrollEvent) { q.put() }

// put moves the button to the selection: above its first row, or below its last one when there is no room.
func (q *editorQuote) put() {
	if !q.selected.GetUntracked() {
		return
	}
	sel := q.ref.Selections()[0]
	start, end := sel.Anchor, sel.Head
	if end.Line < start.Line || end.Line == start.Line && end.Column < start.Column {
		start, end = end, start
	}
	// Only the first and the last line are measured, as a selection can be the whole file.
	first, ok := q.lineBounds(start.Line, start.Column, end)
	last, ok2 := q.lineBounds(end.Line, 0, end)
	if !ok {
		return
	}
	if !ok2 {
		last = first
	}
	top := first.Origin.Y - quoteButtonHeight - 4
	if bottom := last.Origin.Y + last.Size.Height; top < 0 && bottom > 0 {
		top = min(bottom+4, q.height-quoteButtonHeight-4)
	}
	q.place.Set(core.Point{X: max(first.Origin.X, 0), Y: top})
}

// lineBounds is the box of line from column on, up to end or the end of the line, false when it shows nothing.
func (q *editorQuote) lineBounds(line, column int, end editor.Position) (core.Bounds, bool) {
	to := editor.Position{Line: line, Column: len(q.ref.Line(line))}
	if end.Line == line {
		to = end
	}
	rows := q.ref.RangeBounds(editor.Range{Start: editor.Position{Line: line, Column: column}, End: to})
	if len(rows) == 0 {
		return core.Bounds{}, false
	}
	out := rows[0].Frame
	bottom := rows[len(rows)-1].Frame
	out.Size.Height = bottom.Origin.Y + bottom.Size.Height - out.Origin.Y
	return out, true
}

func (q *editorQuote) button(cx *core.Scope) core.Node {
	return core.Show{When: q.selected.Get, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{
			// The button's own fill lets the text under it through.
			Style: core.Style{Position: core.Absolute, ZIndex: 10, CornerRadius: ui.RadiusControl},
			StyleFunc: func() core.Style {
				at := q.place.Get()
				return core.Style{Top: core.Pt(at.Y), Left: core.Pt(at.X), Background: colors.Surface()}
			},
			Children: []core.Node{motion.Action{
				TestID:   "quote-selection",
				TextFunc: func() string { return locales.ComposerQuote(cx) },
				Icon:     lucide.TextQuote,
				Variant:  ui.ButtonSecondary,
				Style:    core.Style{CornerRadius: ui.RadiusControl},
				Size:     ui.SizeSmall,
				OnPress: func() {
					sel := q.ref.Selections()[0]
					q.app.QuoteOpenFile(q.ref.SelectedText(), min(sel.Anchor.Line, sel.Head.Line)+1)
					q.selected.Set(false)
				},
			}},
		}
	}}
}
