package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base/editor"
	"github.com/nsgo-dev/nsgo/core"
	uieditor "github.com/nsgo-dev/nsgo/ui/editor"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// sourceEditor is the code editor of the active tab. When a content search match opened the file (state.EditorReveal), it selects the match and scrolls it to the middle once the editor holds the file's text and has been laid out.
func sourceEditor(cx *core.Scope, app *state.AppState, style core.Style) core.Node {
	ref := &editor.Ref{}
	laidOut := false
	reveal := func() {
		r := app.EditorReveal.GetUntracked()
		if r.Path == "" || r.Path != app.OpenFilePath.GetUntracked() || !laidOut || !editorHolds(ref.Value(), app.OpenFileContent.GetUntracked()) {
			return
		}
		app.EditorReveal.Set(state.EditorReveal{})
		at := editor.Position{Line: max(r.Line-1, 0), Column: r.Column}
		ref.SetSelections([]editor.Selection{{Anchor: at, Head: editor.Position{Line: at.Line, Column: at.Column + r.Length}}})
		ref.RevealPosition(at, true)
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

// editorHolds reports whether the editor's text is content, whose line endings the editor turns into "\n".
func editorHolds(text, content string) bool {
	if text == content {
		return true
	}
	return strings.IndexByte(content, '\r') >= 0 && text == strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
}
