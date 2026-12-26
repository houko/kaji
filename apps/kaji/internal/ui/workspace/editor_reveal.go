package workspace

import (
	"strings"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/base/editor"
	"github.com/nsgo-dev/nsgo/core"
	uieditor "github.com/nsgo-dev/nsgo/ui/editor"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// sourceEditor is the code editor of file, the active tab's, to be changed and with a Quote button at the selection if edits is set, to be read otherwise, and the matches of find unless it is nil. When a content search match or a reference to a line opened the file (state.EditorReveal), it selects that place and scrolls it to the middle once the editor holds the file's text and has been laid out; otherwise the file is where it was left.
func sourceEditor(cx *core.Scope, app *state.AppState, file state.EditorFile, style core.Style, edits bool, find *editorFind) core.Node {
	ref := &editor.Ref{}
	if find != nil {
		ref = find.ref
	}
	laidOut, placed := false, false
	// The text of the next file can reach this editor before the next editor takes its place.
	shows := func() bool { return core.Untracked(cx, app.EditorFile) == file }
	quote := newEditorQuote(cx, app, ref)
	reveal := func() {
		r := app.EditorReveal.GetUntracked()
		if !laidOut || !shows() {
			return
		}
		if !placed {
			if place, ok := app.Shell.EditorPlaces[file]; ok && r.Path != file.Path {
				ref.SetSelections([]editor.Selection{{Anchor: editor.Position{Line: place.AnchorLine, Column: place.AnchorColumn}, Head: editor.Position{Line: place.CaretLine, Column: place.CaretColumn}}})
				ref.SetScrollOffset(place.Scroll)
				quote.selected.Set(false)
			}
			// Only now, as selecting scrolls to the caret first, which is not where the file was left.
			placed = true
		}
		if r.Path != file.Path || !editorHolds(ref.Value(), app.OpenFileContent.GetUntracked()) {
			return
		}
		app.EditorReveal.Set(state.EditorReveal{})
		sel := revealSelection(r, ref.LineCount(), ref.Line)
		ref.SetSelections([]editor.Selection{sel})
		ref.RevealPosition(sel.Anchor, true)
		// The app selected the place, not the user.
		quote.selected.Set(false)
	}
	// Posted so the editor's own effect has taken the new text first.
	cx.Effect(func() {
		app.EditorReveal.Get()
		app.OpenFileContent.Get()
		cx.Untrack(func() { cx.Post(reveal) })
	})
	keep := func() {
		if sels := ref.Selections(); placed && len(sels) > 0 && shows() {
			last := sels[len(sels)-1]
			app.Shell.EditorPlaces[file] = state.EditorPlace{Scroll: ref.ScrollOffset(), AnchorLine: last.Anchor.Line, AnchorColumn: last.Anchor.Column, CaretLine: last.Head.Line, CaretColumn: last.Head.Column}
		}
	}
	source := uieditor.Editor{
		TestID: "code-editor",
		Ref:    ref,
		Value:  app.OpenFileContent.Get,
		OnChange: func(text string) {
			app.UpdateOpenFileContent(withLineEndings(text, app.OpenFileContent.GetUntracked()))
		},
		ReadOnly:     !edits,
		LanguageFunc: app.OpenFileLang.Get,
		SoftWrapFunc: app.DiffReview.WrapLines.Get,
		Label:        file.Path,
		FontFamily:   app.CodeFamily(),
		FontSize:     app.CodeFontSize(),
		Style:        style,
		OnLayout: func(b core.Bounds) {
			laidOut = b.Size.Height > 0
			quote.height = b.Size.Height
			cx.Post(reveal)
		},
		OnSelectionChange: func(sels []editor.Selection) {
			keep()
			if edits {
				quote.selectionChanged(sels)
			}
		},
		OnScroll: func(e core.ScrollEvent) {
			keep()
			if edits {
				quote.scrolled(e)
			}
		},
	}
	if find != nil {
		source.Search, source.OnSearchChange = find.search, find.found
	}
	if !edits {
		return source
	}
	source.Style = core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}
	return core.View{Style: style.Merge(core.Style{Position: core.Relative, Overflow: core.Hidden}), Children: []core.Node{source, quote.button(cx)}}
}

// utf16Len returns the UTF-16 code unit length of s without allocating.
func utf16Len(s string) int {
	if isASCIIString(s) {
		return len(s)
	}
	n := 0
	for _, r := range s {
		if u := utf16.RuneLen(r); u > 0 {
			n += u
		} else {
			n++
		}
	}
	return n
}

// revealSelection is what r selects in a text of lines lines. A file can have changed since something named a place in it: a line past its end is its last one.
func revealSelection(r state.EditorReveal, lines int, line func(int) string) editor.Selection {
	last := max(lines-1, 0)
	at := editor.Position{Line: min(max(r.Line-1, 0), last), Column: r.Column}
	if r.EndLine == 0 {
		return editor.Selection{Anchor: at, Head: editor.Position{Line: at.Line, Column: at.Column + r.Length}}
	}
	head := editor.Position{Line: min(r.EndLine-1, last), Column: r.EndColumn}
	if width := utf16Len(line(head.Line)); head.Column == 0 || head.Column > width {
		head.Column = width
	}
	if head.Line == at.Line && head.Column <= at.Column {
		// The column is past the line's end or closes it: show the line.
		at.Column = 0
	}
	return editor.Selection{Anchor: at, Head: head}
}

// editorHolds reports whether the editor's text is content, whose line endings the editor turns into "\n".
func editorHolds(text, content string) bool {
	if text == content {
		return true
	}
	return strings.IndexByte(content, '\r') >= 0 && text == strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
}

// withLineEndings is the editor's text with the line endings of content, which the editor turned into "\n", if they were all "\r\n".
func withLineEndings(text, content string) string {
	if n := strings.Count(content, "\r\n"); n > 0 && n == strings.Count(content, "\n") {
		return strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text
}
