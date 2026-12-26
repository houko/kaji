package explorer

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFileDropNamesTheFolder(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	var got []string
	d := fileDrop{over: core.NewSignal(cx, dropPlace{}), add: func(_ []string, dirs ...string) { got = append([]string{"dropped"}, dirs...) }}
	panelEnter, panelLeave, _ := d.into("")
	merged := protocol.FileEntry{Path: "src/ui/button", Name: "ui/button", IsDir: true}
	rowEnter, rowLeave, rowDrop := d.into(merged.Path, dropDirs(merged)...)
	file := protocol.FileEntry{Path: "docs/a.md", Name: "a.md"}
	fileEnter, _, _ := d.into(file.Path, dropDirs(file)...)

	panelEnter()
	if over := d.over.Get(); !over.on || over.dir != "" {
		t.Fatalf("over %+v", over)
	}
	// Going to the next view may be heard before leaving the last one.
	rowEnter()
	panelLeave()
	if over := d.over.Get(); !over.on || over.dir != "src/ui/button" {
		t.Fatalf("over %+v", over)
	}
	rowLeave()
	if d.over.Get().on {
		t.Fatal("the panel is left and still says where files go")
	}
	fileEnter()
	if over := d.over.Get(); over.dir != "docs" {
		t.Fatalf("a file leaves them to %q", over.dir)
	}
	rowDrop([]string{"file:///a"})
	if d.over.Get().on || !slices.Equal(got, []string{"dropped", "src/ui", "src/ui/button"}) {
		t.Fatalf("dropped into %q", got)
	}
	if dirs := dropDirs(protocol.FileEntry{Path: "a.md", Name: "a.md"}); len(dirs) != 0 {
		t.Fatalf("a file at the top leaves them to %q", dirs)
	}
}
