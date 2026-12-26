//go:build !js

package workspace

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fitsItsRow checks that a line of code is as tall as want and has a row of that height: a platform draws none of a line that its row is too low for.
func fitsItsRow(t *testing.T, line *nsgotest.View, want core.Points) {
	t.Helper()
	if got, row := line.TextStyle.LineHeight, line.Frame.Size.Height; math.Abs(float64(got-want)) > .05 || math.Abs(float64(row-want)) > 1 {
		t.Errorf("%q is %v points tall in a row of %v, want %v", line.Text, got, row, want)
	}
}

// TestDiffsKeepTheCodeSize lays a diff on show out at the code size whatever the interface size is, and again as either changes.
func TestDiffsKeepTheCodeSize(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() { cx.SetFontScale(cx.Env().SystemFontScale() * st.InterfaceScale()) })
		file := &protocol.CheckoutDiffFile{Path: "a.txt", Patch: "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-before\n+after\n"}
		height := func() core.Style { return core.Style{Height: core.Pt(300)} }
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
			core.Text{TestID: "label", Content: "a.txt", Style: core.Style{FontSize: 14}},
			workspace.PatchDiffView(cx, st, func() *protocol.CheckoutDiffFile { return file }, nil, height, &basediff.Ref{}, nil),
		}}
	}, nsgotest.Size(700, 400), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	check := func(label, code core.Points) {
		t.Helper()
		app.Settle()
		for selector, want := range map[string]core.Points{"id:label": label, "id:diff-viewer-patch >> text:after": code} {
			if got := app.Find(selector).TextStyle.Font.Size; math.Abs(float64(got-want)) > .01 {
				t.Errorf("%s is laid out at %v points, want %v", selector, got, want)
			}
		}
		fitsItsRow(t, app.Find("id:diff-viewer-patch >> text:after"), code*1.5)
	}
	check(14, 13)
	app.Post(func() { _ = st.InterfaceSize.Set(16) })
	check(16, 13)
	app.Post(func() { _ = st.CodeSize.Set(15) })
	check(16, 15)
	app.Post(func() { _ = st.InterfaceSize.Set(13) })
	check(13, 15)
}

// TestTheFileEditorKeepsTheCodeSize opens a file at the code size whatever the interface size is, and a press puts the caret at the character under the pointer.
func TestTheFileEditorKeepsTheCodeSize(t *testing.T) {
	line := strings.Repeat("0123456789", 10)
	for _, size := range []int{13, 14, 15, 16} {
		t.Run(fmt.Sprintf("interface size %d", size), func(t *testing.T) {
			app, st := startEditor(t, state.OpenFileTab{Path: "notes.txt", Content: "notes\n"}, state.OpenFileTab{Path: "wide.txt", Content: "first\n" + line + "\n"})
			app.Post(func() {
				_ = st.InterfaceSize.Set(size)
				st.Scope.SetFontScale(st.InterfaceScale())
			})
			showsFile(app, st, "wide.txt")
			text := app.WaitFor("id:code-editor >> text:"+line, 3*time.Second)
			if got := text.TextStyle.Font.Size; math.Abs(float64(got-13)) > .01 {
				t.Errorf("the code is laid out at %v points, want 13", got)
			}
			fitsItsRow(t, text, 19.5)
			read := func(fn func()) {
				done := make(chan struct{})
				app.Post(func() { fn(); close(done) })
				app.Settle()
				<-done
			}
			var column core.Points
			read(func() {
				column = core.Points(st.Scope.MeasureText(line, core.Font{Family: st.CodeFamily(), Size: 13}).Width / 100)
			})
			app.PressAt("id:code-editor >> text:"+line, core.Point{X: 80*column + 1, Y: 8})
			var place state.EditorPlace
			read(func() { place = st.Shell.EditorPlaces[st.EditorFile()] })
			if place.CaretLine != 1 || place.CaretColumn != 80 {
				t.Errorf("a press on column 80 of line 1 puts the caret at column %d of line %d", place.CaretColumn, place.CaretLine)
			}
		})
	}
}
