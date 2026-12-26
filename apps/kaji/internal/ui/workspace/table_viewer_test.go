package workspace

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/datatable"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/delimited"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func TestTableColumns(t *testing.T) {
	cols := tableColumns(delimited.Parse("id,name,,note\n1,Tea,,"+strings.Repeat("long ", 40)+"\n2,4,,\n", false))
	if len(cols) != 4 {
		t.Fatalf("%d columns, want 4", len(cols))
	}
	if cols[0].Align != datatable.AlignEndColumn || cols[1].Align != datatable.AlignStartColumn || cols[2].Align != datatable.AlignStartColumn {
		t.Errorf("alignments %v, %v, %v: only a column of numbers stands at the right", cols[0].Align, cols[1].Align, cols[2].Align)
	}
	if cols[1].Title != "name" || cols[2].Title != "" || cols[2].Key != "C" {
		t.Errorf("titles %q, %q, key %q", cols[1].Title, cols[2].Title, cols[2].Key)
	}
	if cols[3].Width <= cols[1].Width || cols[3].Width > 400 {
		t.Errorf("widths %v and %v", cols[1].Width, cols[3].Width)
	}
}

// A search match is a line and a column of the text; the table selects the cell it is in.
func TestTableSelectsASearchMatch(t *testing.T) {
	const text = "\ufeffname;note\nTea;\"grün 🍵\nund stark\"\nJam;plum\n"
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.OpenFiles.Set([]state.OpenFileTab{{Path: "list.csv", Content: text, Original: text}})
		st.OpenFileContent.Set(text)
		st.OpenFilePath.Set("list.csv")
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{EditorSurface(cx, st, NewDocumentOutline(cx, st), true, nil)}}
	}, nsgotest.Size(700, 400), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitFor("id:editor-table-preview >> text:Tea", 5*time.Second)
	for _, c := range []struct {
		line, column int
		want         string
	}{{2, 0, "Tea"}, {2, 11, "grün 🍵\nund stark"}, {3, 4, "grün 🍵\nund stark"}, {4, 4, "plum"}, {4, 1, "Jam"}} {
		app.Post(func() {
			st.EditorReveal.Set(state.EditorReveal{Path: "list.csv", Line: c.line, Column: c.column, Length: 1})
		})
		app.WaitUntil(5*time.Second, func() bool { return st.EditorReveal.GetUntracked().Path == "" })
		app.Settle()
		app.Focus("id:editor-table-preview")
		app.Key("mod+c")
		if app.Clipboard != c.want {
			t.Errorf("line %d, column %d selects %q, want %q", c.line, c.column, app.Clipboard, c.want)
		}
	}
}
