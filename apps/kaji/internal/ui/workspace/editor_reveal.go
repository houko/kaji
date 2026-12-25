package workspace

import (
	"strings"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/base/editor"
	"github.com/nsgo-dev/nsgo/core"
	uieditor "github.com/nsgo-dev/nsgo/ui/editor"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// sourceEditor is the code editor of the active tab. When a content search match or a reference to a line opened the file (state.EditorReveal), it selects that place and scrolls it to the middle once the editor holds the file's text and has been laid out.
func sourceEditor(cx *core.Scope, app *state.AppState, style core.Style) core.Node {
	ref := &editor.Ref{}
	laidOut := false
	reveal := func() {
		r := app.EditorReveal.GetUntracked()
		if r.Path == "" || r.Path != app.OpenFilePath.GetUntracked() || !laidOut || !editorHolds(ref.Value(), app.OpenFileContent.GetUntracked()) {
			return
		}
		app.EditorReveal.Set(state.EditorReveal{})
		sel := revealSelection(r, ref.LineCount(), ref.Line)
		ref.SetSelections([]editor.Selection{sel})
		ref.RevealPosition(sel.Anchor, true)
	}
	// Posted so the editor's own effect has taken the new text first.
	cx.Effect(func() {
		app.EditorReveal.Get()
		app.OpenFileContent.Get()
		cx.Untrack(func() { cx.Post(reveal) })
	})
	return uieditor.Editor{
		TestID:       "code-editor",
		Ref:          ref,
		Value:        app.OpenFileContent.Get,
		OnChange:     app.UpdateOpenFileContent,
		LanguageFunc: app.OpenFileLang.Get,
		Label:        app.OpenFilePath.GetUntracked(),
		Style:        style,
		OnLayout: func(b core.Bounds) {
			laidOut = b.Size.Height > 0
			cx.Post(reveal)
		},
	}
}

// revealSelection is what r selects in a text of lines lines. A file can have changed since something named a place in it: a line past its end is its last one.
func revealSelection(r state.EditorReveal, lines int, line func(int) string) editor.Selection {
	last := max(lines-1, 0)
	at := editor.Position{Line: min(max(r.Line-1, 0), last), Column: r.Column}
	if r.EndLine == 0 {
		return editor.Selection{Anchor: at, Head: editor.Position{Line: at.Line, Column: at.Column + r.Length}}
	}
	head := editor.Position{Line: min(r.EndLine-1, last), Column: r.EndColumn}
	if width := len(utf16.Encode([]rune(line(head.Line)))); head.Column == 0 || head.Column > width {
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
