//go:build !js

package workspace

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A change of thousands of files builds only the diffs near the viewport, and choosing a file, the Review keys and hiding the tests still reach all of them.
func TestLargeChangeBuildsOnlyTheFilesOnScreen(t *testing.T) {
	const n, far = 3000, 2500
	files := make([]protocol.CheckoutDiffFile, n)
	for i := range files {
		end := ".go"
		if i%10 == 1 {
			end = "_test.go"
		}
		files[i] = protocol.CheckoutDiffFile{Path: fmt.Sprintf("pkg/area_%02d/file_%04d%s", i/100, i, end), Status: "modified", Additions: 1, Deferred: true, OldBlob: "a", NewBlob: "b"}
	}
	// Only the first file and one far below have changes the Review keys can go to.
	for _, i := range []int{0, far} {
		files[i].Deferred, files[i].OldContent, files[i].NewContent = false, "package a\n", "package a\n// changed\n"
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
		st.SelectedWorkspaceID.Set("ws-1")
		return diffPane(cx, st)
	}, nsgotest.Size(1200, 800), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Post(func() { st.DiffFiles.Set(files) })
	app.Settle()
	mounted := func(i int) bool { return len(app.QueryMounted("id:diff-file-"+files[i].Path)) > 0 }
	built := func() (count int) {
		for i := range files {
			if mounted(i) {
				count++
			}
		}
		return count
	}
	if got := built(); !mounted(0) || got > 100 {
		t.Fatalf("%d of %d diffs are built, the first one: %v", got, n, mounted(0))
	}

	app.Post(func() { st.DiffReview.RunKey("review.hunk.next") })
	app.Settle()
	if got := st.SelectedDiffPath.GetUntracked(); got != files[0].Path {
		t.Fatalf("the first change by key is in %q", got)
	}
	// The next one is not built yet: the stack goes to its file, where the key then finds it.
	for range 2 {
		app.Post(func() { st.DiffReview.RunKey("review.hunk.next") })
		app.Settle()
	}
	if got := st.SelectedDiffPath.GetUntracked(); got != files[far].Path || !app.Exists("id:diff-file-"+files[far].Path) {
		t.Fatalf("the next change by key is in %q, its file is on screen: %v", got, app.Exists("id:diff-file-"+files[far].Path))
	}
	if got := built(); got > 100 {
		t.Fatalf("%d diffs are built after going to a file far below", got)
	}

	app.Post(func() { st.DiffReview.RunKey("review.file.next") })
	app.Settle()
	if !app.Exists("id:diff-file-" + files[far+1].Path) {
		t.Fatal("the next file by key is not on screen")
	}
	app.Press("id:diff-hide-tests")
	app.Settle()
	if mounted(far + 1) {
		t.Fatal("a hidden test file is still in the stack")
	}
}
