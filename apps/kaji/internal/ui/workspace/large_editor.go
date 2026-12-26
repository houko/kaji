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
}

// NewLargeEditor opens the box draft is written in. about names what the draft is for; another one starts with the small box.
func NewLargeEditor(cx *core.Scope, draft, about func() string) *LargeEditor {
	l := &LargeEditor{open: core.NewSignal(cx, false)}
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

// Height is the box's EditorHeight: most of the window, with room for what stands above and below it in a small one.
func (l *LargeEditor) Height(cx *core.Scope) func() core.Points {
	return func() core.Points {
		if !l.open.Get() {
			return 0
		}
		window := cx.Env().Window().Height
		return max(120, min(window*.6, window-320))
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
