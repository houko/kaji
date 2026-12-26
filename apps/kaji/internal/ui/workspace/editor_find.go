package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// editorFind is find and replace in the source editor: the editor holds the matches and the step from one to the next, the bar drives it.
type editorFind struct {
	cx  *core.Scope
	app *state.AppState
	ref *editor.Ref
	// field is the bar's search field.
	field *core.Ref
	// current is the match the editor has selected, -1 for none, and total counts them, 0 while the bar is closed.
	current *core.Signal[int]
	total   *core.Memo[int]
}

func newEditorFind(cx *core.Scope, app *state.AppState) *editorFind {
	f := &editorFind{cx: cx, app: app, ref: &editor.Ref{}, field: &core.Ref{}, current: core.NewSignal(cx, -1)}
	f.total = core.NewMemo(cx, func() int {
		if !app.PaneFindOpen.Get() {
			return 0
		}
		// The editor reports its count late in a long file and stops at 10,000.
		return countCaseInsensitiveMatches(app.OpenFileContent.Get(), findQuery(app))
	})
	open := app.PaneFindOpen.GetUntracked()
	cx.Effect(func() {
		if now := app.PaneFindOpen.Get(); now != open {
			open = now
			// Posted so the bar is there, or gone.
			cx.Post(f.toggled)
		}
	})
	return f
}

// findQuery is what the bar looks for (tracked).
func findQuery(app *state.AppState) string { return strings.TrimSpace(app.PaneFindQuery.Get()) }

// available reports whether the source of a file shows, the only view with matches to show (tracked).
func (f *editorFind) available() bool {
	return f.app.OpenFilePath.Get() != "" && activeView(f.app) == viewSource
}

// toggled gives the keyboard to the field, with the selected text to look for, or back to the editor.
func (f *editorFind) toggled() {
	if !f.available() {
		return
	}
	if !f.app.PaneFindOpen.Get() {
		f.ref.Focus()
		return
	}
	selected := strings.TrimSpace(f.ref.SelectedText())
	seed := selected != "" && !strings.Contains(selected, "\n")
	if seed {
		f.app.PaneFindQuery.Set(selected)
	}
	f.cx.Post(func() {
		if seed {
			f.first()
		}
		f.field.Focus()
		f.field.SelectAll()
	})
}

// look changes the query and goes to its first match from where the editor is.
func (f *editorFind) look(query string) {
	f.app.PaneFindQuery.Set(query)
	// Posted so the editor has taken the query.
	f.cx.Post(f.first)
}

func (f *editorFind) first() {
	sels := f.ref.Selections()
	if len(sels) == 0 || f.total.Get() == 0 {
		return
	}
	// The next match counts from the end of the selection, which is the match itself while its text is typed on.
	at := sels[len(sels)-1].Anchor
	if head := sels[len(sels)-1].Head; head.Line < at.Line || head.Line == at.Line && head.Column < at.Column {
		at = head
	}
	f.ref.SetSelections([]editor.Selection{{Anchor: at, Head: at}})
	f.ref.Run(editor.FindNext)
}

func (f *editorFind) next()     { f.ref.Run(editor.FindNext) }
func (f *editorFind) previous() { f.ref.Run(editor.FindPrevious) }

// search is what the editor marks (tracked).
func (f *editorFind) search() editor.Search {
	if !f.app.PaneFindOpen.Get() {
		return editor.Search{}
	}
	return editor.Search{Query: findQuery(f.app)}
}

// found follows the editor, which reports from its own effects.
func (f *editorFind) found(r editor.SearchResult) {
	f.cx.Post(func() { f.current.Set(r.Current) })
}

func (f *editorFind) bar(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	bar := &core.Ref{}
	replacement := core.NewSignal(cx, "")
	none := func() bool { return f.total.Get() == 0 }
	hide := func() { f.app.PaneFindOpen.Set(false) }
	cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyAlways, FocusWithin: f.field}, f.previous)
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: bar}, hide)
	count := theme.Textf(func() string {
		if findQuery(f.app) == "" {
			return ""
		}
		return MatchAt(min(f.current.Get()+1, f.total.Get()), f.total.Get())
	}, 11.5, ui.Medium, colors.Muted)
	count.TestID = "editor-find-count"
	return core.View{
		TestID: "editor-find-bar",
		Ref:    bar,
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Wrap:       core.Wrap,
			Gap:        6,
			Padding:    core.Symmetric(5, 10),
			Borders:    core.Edges{Bottom: 1},
			FlexShrink: core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			theme.Icon(lucide.Search, 13, colors.Muted),
			motion.Input{
				TestID:          "editor-find-input",
				Ref:             f.field,
				Value:           f.app.PaneFindQuery.Get,
				OnChange:        f.look,
				OnSubmit:        func(string) { f.next() },
				SubmitBehavior:  core.SubmitBehaviorSubmit,
				PlaceholderFunc: func() string { return locales.EditorFindPlaceholder(cx) },
				LabelFunc:       func() string { return locales.EditorFindPlaceholder(cx) },
				Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(120), Height: core.Pt(26)},
			},
			count,
			motion.IconButton{
				TestID:    "editor-find-prev",
				Icon:      lucide.ChevronUp,
				Size:      22,
				Disabled:  none,
				LabelFunc: func() string { return locales.TerminalFindPrevious(cx) },
				OnPress:   f.previous,
			},
			motion.IconButton{
				TestID:    "editor-find-next",
				Icon:      lucide.ChevronDown,
				Size:      22,
				Disabled:  none,
				LabelFunc: func() string { return locales.TerminalFindNext(cx) },
				OnPress:   f.next,
			},
			motion.Input{
				TestID:          "editor-replace-input",
				Value:           replacement.Get,
				OnChange:        replacement.Set,
				PlaceholderFunc: func() string { return locales.EditorReplacePlaceholder(cx) },
				LabelFunc:       func() string { return locales.EditorReplacePlaceholder(cx) },
				Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(120), Height: core.Pt(26)},
			},
			motion.Action{
				TestID:   "editor-replace-one",
				TextFunc: func() string { return locales.EditorReplace(cx) },
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress:  func() { f.ref.Replace(replacement.GetUntracked()) },
			},
			motion.Action{
				TestID:   "editor-replace-all",
				TextFunc: func() string { return locales.EditorReplaceAll(cx) },
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress:  func() { f.ref.ReplaceAll(replacement.GetUntracked()) },
			},
			motion.IconButton{
				Icon:      lucide.X,
				Size:      22,
				LabelFunc: func() string { return locales.ActionClose(cx) },
				OnPress:   hide,
			},
		},
	}
}
