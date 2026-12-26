package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// LargeEditor opens a message box into a page to write a long message on. Return starts a line there, whatever it does otherwise. Escape makes the box small again, and so does sending.
type LargeEditor struct {
	open *core.Signal[bool]
	// last is the draft as the user left it, so that a draft taken away to be sent can be told from one the user deletes to write another.
	last string
	// room is the height of the column the box closes at the bottom, nil where the page scrolls. rest is what else stands in the box's dock, and given the height the editor has in it while it is large.
	room  func() core.Points
	rest  *core.Signal[core.Points]
	given core.Points
}

// NewLargeEditor opens the box draft is written in. about names what the draft is for; another one starts with the small box.
func NewLargeEditor(cx *core.Scope, draft, about func() string) *LargeEditor {
	l := &LargeEditor{open: core.NewSignal(cx, false), rest: core.NewSignal(cx, core.Points(0))}
	cx.Effect(func() {
		text := draft()
		cx.Untrack(func() {
			if text == "" && l.last != "" {
				l.open.Set(false)
			}
			l.last = text
		})
	})
	cx.Effect(func() {
		about()
		cx.Untrack(func() { l.open.Set(false) })
	})
	return l
}

// Typed is the box's OnDraftChange, which passes the text on to change.
func (l *LargeEditor) Typed(change func(string)) func(string) {
	return func(text string) {
		l.last = text
		change(text)
	}
}

// In keeps the large box inside a column of the height room says, with what stands beside the editor in the dock Dock measures.
func (l *LargeEditor) In(room func() core.Points) { l.room = room }

// Dock is the OnLayout of the view at the column's bottom that holds the box.
func (l *LargeEditor) Dock(b core.Bounds) { l.rest.Set(max(0, b.Size.Height-l.given)) }

// columnTop is what a column keeps over the large box: its tabs or its header, and some of the conversation.
const columnTop = 80

// Height is the box's EditorHeight: most of the window, with room for what stands above and below it in a small one.
func (l *LargeEditor) Height(cx *core.Scope) func() core.Points {
	return func() core.Points {
		if !l.open.Get() {
			l.given = 0
			return 0
		}
		window := cx.Env().Window().Height
		most := window - 320
		if l.room != nil && l.room() > 0 {
			most = l.room() - columnTop - l.rest.Get()
		}
		l.given = max(120, min(window*.6, most))
		return l.given
	}
}

// ReturnKey is ReturnKey for a box that opens.
func (l *LargeEditor) ReturnKey(cx *core.Scope, app *state.AppState) func() core.SubmitBehavior {
	small := ReturnKey(cx, app)
	return func() core.SubmitBehavior {
		if l.open.Get() {
			return core.SubmitBehaviorNewline
		}
		return small()
	}
}

// Escape makes the box small again while its editor has the keyboard focus, as focused says. It goes after the box's other keys, whose Escape it takes; an open list of suggestions still takes it first.
func (l *LargeEditor) Escape(focused func() bool) core.Node {
	return core.Show{When: func() bool { return focused() && l.open.Get() }, Then: func(cx *core.Scope) core.Node {
		cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() { l.open.Set(false) })
		return nil
	}}
}

// Button opens and closes the box and puts the caret back into its editor.
func (l *LargeEditor) Button(cx *core.Scope, testID string, editor *core.Ref) core.Node {
	return motion.IconButton{
		TestID: testID,
		Icon: func() *core.SVG {
			if l.open.Get() {
				return lucide.Minimize2()
			}
			return lucide.Maximize2()
		},
		Size:     26,
		IconSize: 14,
		LabelFunc: func() string {
			if l.open.Get() {
				return locales.ComposerSmall(cx)
			}
			return locales.ComposerLarge(cx)
		},
		OnPress: func() {
			l.open.Update(func(open bool) bool { return !open })
			editor.Focus()
		},
	}
}
