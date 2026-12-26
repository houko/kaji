//go:build !js

package workspace

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func numberedLines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d\n", i+1)
	}
	return b.String()
}

// showsFile waits until the editor holds the file of the tab pressed.
func showsFile(app *nsgotest.App, st *state.AppState, name string) {
	app.Press("id:editor-tab-" + name)
	app.WaitUntil(3*time.Second, func() bool { return st.OpenFilePath.GetUntracked() == name })
	app.Settle()
}

func TestAFileComesBackWhereItWasLeft(t *testing.T) {
	app, st := startEditor(t, state.OpenFileTab{Path: "long.txt", Content: numberedLines(300)}, state.OpenFileTab{Path: "short.txt", Content: "one\ntwo\n"})
	app.Post(func() { st.EditorReveal.Set(state.EditorReveal{Path: "long.txt", Line: 150, Length: 8}) })
	app.WaitFor("id:code-editor >> text:line 150", 3*time.Second)
	showsFile(app, st, "short.txt")
	app.WaitForGone("id:code-editor >> text:line 150", 3*time.Second)
	showsFile(app, st, "long.txt")
	app.WaitFor("id:code-editor >> text:line 150", 3*time.Second)
	app.Focus("id:code-editor")
	app.Key("mod+c")
	if app.Clipboard != "line 150" {
		t.Errorf("%q is selected, want the line that was", app.Clipboard)
	}

	// The preview in between does not lose it either, and a place that is asked for comes first.
	showsFile(app, st, "short.txt")
	app.Post(func() {
		st.SwitchOpenFile("long.txt")
		st.EditorReveal.Set(state.EditorReveal{Path: "long.txt", Line: 40, Length: 7})
	})
	app.WaitFor("id:code-editor >> text:line 40", 3*time.Second)
	if app.Exists("id:code-editor >> text:line 150") {
		t.Error("the place the file was left at wins over the one asked for")
	}
}

// The caret can be far from the lines on show: going away and back twice without touching the file keeps the lines.
func TestAFileKeepsLinesAwayFromTheCaret(t *testing.T) {
	app, st := startEditor(t, state.OpenFileTab{Path: "short.txt", Content: "one\ntwo\n"}, state.OpenFileTab{Path: "long.txt", Content: numberedLines(300)})
	left := state.EditorPlace{AnchorLine: 149, CaretLine: 149, CaretColumn: 8}
	app.Post(func() { st.Shell.EditorPlaces[state.EditorFile{Host: st.ActiveHostID.Get(), Path: "long.txt"}] = left })
	for range 2 {
		showsFile(app, st, "long.txt")
		if app.Exists("id:code-editor >> text:line 150") || !app.Exists("id:code-editor >> text:line 2") {
			t.Fatal("the file shows the lines at the caret, want the ones it was left at")
		}
		showsFile(app, st, "short.txt")
	}
}

func TestAFileReadAgainKeepsItsPlace(t *testing.T) {
	app, st := startEditor(t, state.OpenFileTab{Path: "long.txt", Content: numberedLines(300)})
	app.Post(func() { st.EditorReveal.Set(state.EditorReveal{Path: "long.txt", Line: 150, Length: 8}) })
	app.WaitFor("id:code-editor >> text:line 150", 3*time.Second)
	next := strings.Replace(numberedLines(300), "line 299\n", "line of the session\n", 1)
	app.Post(func() {
		tab := st.OpenFiles.GetUntracked()[0]
		tab.Content, tab.Original = next, next
		st.OpenFiles.Set([]state.OpenFileTab{tab})
		st.SwitchOpenFile("long.txt")
	})
	app.Settle()
	if !app.Exists("id:code-editor >> text:line 150") {
		t.Fatal("the text jumped when the file was read again")
	}
	app.Focus("id:code-editor")
	app.Key("mod+c")
	if app.Clipboard != "line 150" {
		t.Errorf("%q is selected, want the line that was", app.Clipboard)
	}
}

func TestUndoStaysInItsFile(t *testing.T) {
	app, st := startEditor(t, state.OpenFileTab{Path: "a.txt", Content: "titl\none\n"}, state.OpenFileTab{Path: "b.txt", Content: "title\ntwo\n"})
	app.Focus("id:code-editor")
	app.Key("end")
	app.Key("e")
	app.WaitUntil(3*time.Second, func() bool { return st.OpenFileContent.GetUntracked() == "title\none\n" })
	showsFile(app, st, "b.txt")
	app.Focus("id:code-editor")
	app.Key("mod+z")
	app.Settle()
	if got := st.OpenFileContent.GetUntracked(); got != "title\ntwo\n" {
		t.Errorf("undo in b.txt took back what was typed in a.txt: %q", got)
	}
}
