//go:build !js

package thread

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func largeChange(n int) []protocol.CheckoutDiffFile {
	files := make([]protocol.CheckoutDiffFile, n)
	body := strings.Repeat("func example() { return }\n", 40)
	size := 0
	for i := range files {
		end := ".go"
		if i%10 == 0 {
			end = "_test.go"
		}
		f := protocol.CheckoutDiffFile{Path: fmt.Sprintf("pkg/area_%03d/mod_%02d/file_%05d%s", i/300, i/30%10, i, end), Status: "modified", Additions: 1}
		// The daemon sends contents until the diff holds 2 MB and only counts from then on.
		if size += 2 * len(body); size < 2<<20 {
			f.OldContent, f.NewContent = body, body+"// changed\n"
		} else {
			f.Deferred, f.OldBlob, f.NewBlob = true, "a", "b"
		}
		files[i] = f
	}
	return files
}

func TestMeasureLargeChange(t *testing.T) {
	for _, s := range strings.Fields(os.Getenv("LARGE_CHANGE")) {
		n, _ := strconv.Atoi(s)
		files := largeChange(n)
		var st *state.AppState
		heap := func() string {
			runtime.GC()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			return fmt.Sprintf("%d MB", m.HeapAlloc>>20)
		}
		before := time.Now()
		var c *phoneChanges
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
			st.CompactLayout.Set(true)
			st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
			st.SelectedWorkspaceID.Set("ws-1")
			c = newPhoneChanges(cx, st)
			return core.View{Style: phone.Fill, Children: []core.Node{c.render(cx)}}
		}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
		app.Settle()
		report := func(what string, start time.Time) {
			t.Logf("%6d files: %-34s %10s  heap %s", n, what, time.Since(start).Round(time.Millisecond/10), heap())
		}
		report("empty pane", before)
		step := func(what string, fn func()) {
			t.Helper()
			start := time.Now()
			fn()
			app.Settle()
			report(what, start)
		}
		step("open", func() { app.Post(func() { st.DiffFiles.Set(files) }) })
		step("open the list of files", func() { app.Post(func() { c.list.Set(true) }) })
		step("scroll the list", func() { app.Scroll("id:diff-file-list", 400) })
		step("close the list", func() { app.Post(func() { c.list.Set(false) }) })
		step("one file changed again", func() {
			next := append([]protocol.CheckoutDiffFile(nil), files...)
			next[0].Additions = 7
			next[0].NewContent += "// more\n"
			app.Post(func() { st.DiffFiles.Set(next) })
		})
		step("next file", func() { app.Post(func() { c.step(1) }) })
		step("hide tests", func() { app.Post(func() { _ = st.DiffReview.HideTests.Set(true) }) })
		step("close", func() { app.Post(func() { st.DiffFiles.Set(nil) }) })
	}
}
