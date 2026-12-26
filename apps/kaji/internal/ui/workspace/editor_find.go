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

// EditorFind is find and replace in the source editor: the editor holds the matches and the step from one to the next, the bar drives it.
type EditorFind struct {
	Cx  *core.Scope
	App *state.AppState
	Ref *editor.Ref
	// field is the bar's search field.
	Field *core.Ref
	// current is the match the editor has selected, -1 for none, and total counts them, 0 while the bar is closed.
	Current *core.Signal[int]
	Total   *core.Memo[int]
}

// FindQuery is what the bar looks for (tracked).
func FindQuery(app *state.AppState) string { return strings.TrimSpace(app.PaneFindQuery.Get()) }

// Available reports whether the source of a file shows, the only view with matches to show (tracked).
func (f *EditorFind) Available() bool {
	return f.App.OpenFilePath.Get() != "" && activeView(f.App) == viewSource
}

// Toggled gives the keyboard to the field, with the selected text to look for, or back to the editor.
func (f *EditorFind) Toggled() {
	if !f.Available() {
		return
	}
	if !f.App.PaneFindOpen.Get() {
		f.Ref.Focus()
		return
	}
	selected := strings.TrimSpace(f.Ref.SelectedText())
	seed := selected != "" && !strings.Contains(selected, "\n")
	if seed {
		f.App.PaneFindQuery.Set(selected)
	}
	f.Cx.Post(func() {
		if seed {
			f.first()
		}
		f.Field.Focus()
		f.Field.SelectAll()
	})
}

// look changes the query and goes to its first match from where the editor is.
func (f *EditorFind) look(query string) {
	f.App.PaneFindQuery.Set(query)
	// Posted so the editor has taken the query.
	f.Cx.Post(f.first)
}

func (f *EditorFind) first() {
	sels := f.Ref.Selections()
	if len(sels) == 0 || f.Total.Get() == 0 {
		return
	}
	// The next match counts from the end of the selection, which is the match itself while its text is typed on.
	at := sels[len(sels)-1].Anchor
	if head := sels[len(sels)-1].Head; head.Line < at.Line || head.Line == at.Line && head.Column < at.Column {
		at = head
	}
	f.Ref.SetSelections([]editor.Selection{{Anchor: at, Head: at}})
	f.Ref.Run(editor.FindNext)
}

func (f *EditorFind) next()     { f.Ref.Run(editor.FindNext) }
func (f *EditorFind) previous() { f.Ref.Run(editor.FindPrevious) }

// search is what the editor marks (tracked).
func (f *EditorFind) search() editor.Search {
	if !f.App.PaneFindOpen.Get() {
		return editor.Search{}
	}
	return editor.Search{Query: FindQuery(f.App)}
}

// found follows the editor, which reports from its own effects.
func (f *EditorFind) found(r editor.SearchResult) {
	f.Cx.Post(func() { f.Current.Set(r.Current) })
}

func (f *EditorFind) Bar(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	bar := &core.Ref{}
	replacement := core.NewSignal(cx, "")
	none := func() bool { return f.Total.Get() == 0 }
	hide := func() { f.App.PaneFindOpen.Set(false) }
	cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyAlways, FocusWithin: f.Field}, f.previous)
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: bar}, hide)
	count := theme.Textf(func() string {
		if FindQuery(f.App) == "" {
			return ""
		}
		return MatchAt(min(f.Current.Get()+1, f.Total.Get()), f.Total.Get())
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
				Ref:             f.Field,
				Value:           f.App.PaneFindQuery.Get,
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
				OnPress:  func() { f.Ref.Replace(replacement.GetUntracked()) },
			},
			motion.Action{
				TestID:   "editor-replace-all",
				TextFunc: func() string { return locales.EditorReplaceAll(cx) },
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress:  func() { f.Ref.ReplaceAll(replacement.GetUntracked()) },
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
