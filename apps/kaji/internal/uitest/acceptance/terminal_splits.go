//go:build !js

package acceptance

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TerminalSplits splits a workspace's terminal right and down, closes the middle pane, is asked before a pane with a running program closes, leaves for another workspace and comes back to the same panes, and follows terminals that another client starts, renames and ends.
func TerminalSplits(t *testing.T) {
	// The shells of this scenario do not read the start-up files of whoever runs it, which can take longer than a step waits.
	rc := t.TempDir()
	if err := os.WriteFile(filepath.Join(rc, ".zshrc"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZDOTDIR", rc)
	t.Setenv("PS1", "$ ")
	app, d, get := startShellNavApp(t, 1280, 820)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	newWorkspace := func(title string) string {
		t.Helper()
		dir, err := os.MkdirTemp("/tmp", "kaji-demo-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		return res.Workspace.ID
	}
	first, second := newWorkspace("Storefront"), newWorkspace("Docs")
	st := get()
	fixture.WaitState(t, app, 10*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 2 })
	onUI := func(fn func()) {
		app.Post(fn)
		app.Settle()
	}
	terms := func(ws string) []protocol.TerminalInfo {
		t.Helper()
		l, err := cl.ListTerminals(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	run := func(id, cmd string) {
		t.Helper()
		if err := cl.SendTerminalInput(ctx, id, cmd+"\r"); err != nil {
			t.Fatal(err)
		}
	}
	// printed waits until the terminal shows line and its shell waits for the next command. The line as typed does not count: it stands there before the shell reads it.
	printed := func(id, line string) {
		t.Helper()
		app.WaitUntil(20*time.Second, func() bool {
			out, err := cl.CaptureTerminal(ctx, id)
			if err != nil || !slices.Contains(strings.Split(out, "\n"), line) {
				return false
			}
			running, err := cl.RunningTerminals(ctx, []string{id})
			return err == nil && len(running) == 0
		})
	}
	// activePanes are the active tab's panes, first to last.
	activePanes := func() []workspace.PaneLayout {
		var panes []workspace.PaneLayout
		var walk func(n *workspace.Node)
		walk = func(n *workspace.Node) {
			switch {
			case n == nil:
			case n.Pane != nil:
				panes = append(panes, *n.Pane)
			default:
				walk(n.First)
				walk(n.Second)
			}
		}
		if l := st.TerminalLayout.GetUntracked(); l != nil {
			for _, tab := range l.Tabs {
				if tab.ID == l.Active {
					walk(tab.Root)
				}
			}
		}
		return panes
	}
	sessions := func() []string {
		var ids []string
		for _, p := range activePanes() {
			ids = append(ids, p.SessionID)
		}
		return ids
	}
	// waitHeader waits for the header of a terminal's pane in the active tab to read text.
	waitHeader := func(id, text string) {
		t.Helper()
		for _, p := range fixture.ReadState(app, activePanes) {
			if p.SessionID == id {
				app.WaitFor("id:pane-header-"+p.ID+" >> text:"+text, 5*time.Second)
				return
			}
		}
		t.Fatalf("terminal %s has no pane in the active tab", id)
	}
	waitPanes := func(n int) []string {
		t.Helper()
		var ids []string
		fixture.WaitState(t, app, 10*time.Second, func() bool {
			ids = sessions()
			return len(ids) == n && !slices.Contains(ids, "") && st.ActiveTerminalID.GetUntracked() != ""
		})
		return ids
	}
	active := func() string { return fixture.ReadState(app, st.ActiveTerminalID.GetUntracked) }
	showTerminal := func(ws string) {
		t.Helper()
		onUI(func() { st.SelectWorkspace(ws) })
		app.WaitFor("id:workspace-surface", 5*time.Second)
		fixture.ShowDocument(app, "terminal")
	}

	showTerminal(first)
	app.WaitFor("id:terminal-active", 10*time.Second)
	left := waitPanes(1)[0]

	// Right, then down: three panes, the new one always the active terminal.
	// The panes glide into place on the app's clock, which only Advance moves in a real window.
	app.Press("id:btn-terminal-split-right")
	app.Advance(time.Second)
	app.WaitFor("id:split-divider-", 8*time.Second)
	middle := waitPanes(2)[1]
	app.Press("id:btn-terminal-split-down")
	app.Advance(time.Second)
	app.WaitFor("id:split-divider-1", 8*time.Second)
	panes := waitPanes(3)
	bottom := panes[2]
	if panes[0] != left || panes[1] != middle {
		t.Fatalf("splitting moved the panes: %v", panes)
	}
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.ActiveTerminalID.GetUntracked() == bottom })
	run(left, "clear; echo 'dev server: http://localhost:3000'")
	run(middle, "clear; echo 'tests: 42 passed'")
	run(bottom, "clear; echo 'watching src'")
	printed(left, "dev server: http://localhost:3000")
	printed(middle, "tests: 42 passed")
	printed(bottom, "watching src")
	if !fixture.Headless() {
		time.Sleep(500 * time.Millisecond)
	}
	app.Settle()
	app.Screenshot("terminal-splits-01-nested")

	// Dragging a divider keeps its ratio with the layout.
	if fixture.Headless() {
		size := app.Find("id:terminal-workspace").Frame.Size
		app.PressDown("id:split-divider-")
		app.HoverAt("id:terminal-workspace", core.Point{X: size.Width * 0.6, Y: size.Height / 2})
		app.PressUp("id:split-divider-")
		fixture.WaitState(t, app, 3*time.Second, func() bool { return st.TerminalLayout.GetUntracked().Tabs[0].Root.Ratio > 0.55 })
	}

	// Closing the middle pane ends its terminal alone, and the one under it takes the room.
	onUI(func() { st.ActiveTerminalID.Set(middle) })
	app.Settle()
	app.Press("id:btn-kill-terminal")
	app.Advance(time.Second)
	app.WaitForGone("id:split-divider-1", 5*time.Second)
	if got := waitPanes(2); got[0] != left || got[1] != bottom {
		t.Fatalf("closing the middle pane left %v, want %v", got, []string{left, bottom})
	}
	app.WaitUntil(5*time.Second, func() bool { return len(terms(first)) == 2 })
	app.Settle()
	app.Screenshot("terminal-splits-02-middle-closed")

	// Another workspace has terminals of its own, and coming back shows the same two shells, still running and still attached.
	showTerminal(second)
	other := waitPanes(1)[0]
	if other == left || other == bottom {
		t.Fatal("a terminal followed the user to another workspace")
	}
	run(left, "echo 'built while away'")
	onUI(func() { st.SelectWorkspace(first) })
	app.WaitFor("id:split-divider-", 10*time.Second)
	if got := waitPanes(2); got[0] != left || got[1] != bottom {
		t.Fatalf("the layout came back as %v, want %v", got, []string{left, bottom})
	}
	if n := len(terms(first)); n != 2 {
		t.Fatalf("coming back left %d terminals, want 2", n)
	}
	run(left, "echo still-$((40+2))")
	printed(left, "still-42")
	onUI(func() { st.ActiveTerminalID.Set(left) })
	app.Settle()
	app.Press("id:btn-terminal-find")
	app.WaitFor("id:find-input", 3*time.Second)
	for _, find := range []struct{ text, count string }{
		{"42 passed", "No matches"}, // It was in the closed pane.
		{"still-42", "1/1"},
	} {
		app.Clear("id:find-input")
		app.Type("id:find-input", find.text)
		app.WaitUntil(5*time.Second, func() bool { return app.Find("id:find-count").Text == find.count })
	}
	app.Press("id:find-close")
	app.WaitForGone("id:find-bar", 3*time.Second)
	app.Settle()
	app.Screenshot("terminal-splits-03-restored")

	// A terminal started elsewhere gets a tab without taking over, and is gone from the tabs once it is ended there.
	before := active()
	started, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: first, Cwd: "/tmp", Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:terminal-tab-"+started.ID, 5*time.Second)
	if _, err := cl.RenameTerminal(ctx, started.ID, "Release build"); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:terminal-tab-"+started.ID+" >> text:Release build", 5*time.Second)
	if !app.Exists("id:split-divider-") || active() != before {
		t.Fatal("a terminal started elsewhere took over the pane")
	}
	app.Settle()
	app.Screenshot("terminal-splits-04-started-elsewhere")
	app.Press("id:terminal-tab-" + started.ID)
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.ActiveTerminalID.GetUntracked() == started.ID })
	app.WaitForGone("id:split-divider-", 3*time.Second)
	if err := cl.KillTerminal(ctx, started.ID); err != nil {
		t.Fatal(err)
	}
	app.WaitForGone("id:terminal-tab-"+started.ID, 5*time.Second)
	app.WaitFor("id:split-divider-", 5*time.Second)
	shown := fixture.ReadState(app, activePanes)
	if l, r := app.Find("id:tiled-pane-slot-"+shown[0].ID).Bounds(), app.Find("id:tiled-pane-slot-"+shown[1].ID).Bounds(); l.Origin.X+l.Size.Width > r.Origin.X+1 {
		t.Fatalf("the panes overlap when their tab returns: %v and %v", l, r)
	}
	if n := len(terms(first)); n != 2 {
		t.Fatalf("%d terminals are left, want 2", n)
	}

	// A program's title names the tab, while the pane keeps showing its directory: only a given title names the pane too.
	onUI(func() { st.ActiveTerminalID.Set(left) })
	run(left, `printf '\033]0;storefront dev\007'; /bin/cat`) // The shell sets its own title again at the next prompt.
	app.WaitFor("id:terminal-tab-"+left+" >> text:storefront dev", 5*time.Second)
	for _, info := range terms(first) {
		if info.ID == left {
			waitHeader(left, filepath.Base(info.Cwd))
		}
	}
	if _, err := cl.RenameTerminal(ctx, bottom, "File watcher"); err != nil {
		t.Fatal(err)
	}
	waitHeader(bottom, "File watcher")
	app.Settle()
	app.Screenshot("terminal-splits-05-named")

	// The panes' own keys split and close the focused pane.
	if fixture.Headless() {
		app.Press("id:terminal-active")
		fixture.WaitState(t, app, 3*time.Second, func() bool { return st.FocusedTerminalID.GetUntracked() == st.ActiveTerminalID.GetUntracked() })
		app.Key(state.TerminalSplitKey(workspace.SplitRight))
		waitPanes(3)
		app.Key(state.TerminalSplitKey(workspace.ClosePane))
		waitPanes(2)
		app.WaitUntil(5*time.Second, func() bool { return len(terms(first)) == 2 })
	}

	// A terminal that still runs something closes only after the user agrees to end it.
	onUI(func() { st.ActiveTerminalID.Set(left) })
	app.WaitFor("id:terminal-tab-"+left+" >> text:storefront dev", 5*time.Second)
	app.Press("id:btn-kill-terminal")
	app.WaitFor("id:terminal-close-dialog >> text:Still running: cat. Closing the terminal ends it.", 5*time.Second)
	app.Settle()
	app.Screenshot("terminal-splits-06-still-running")
	app.Press("id:terminal-close-cancel")
	app.WaitForGone("id:terminal-close-dialog", 3*time.Second)
	if ids := waitPanes(2); !slices.Contains(ids, left) || len(terms(first)) != 2 {
		t.Fatalf("the terminal closed although the user kept it: %v", ids)
	}
	app.Press("id:btn-kill-terminal")
	app.WaitFor("id:terminal-close-confirm", 5*time.Second)
	app.Press("id:terminal-close-confirm")
	if ids := waitPanes(1); ids[0] != bottom {
		t.Fatalf("terminal %s is left, want %s", ids[0], bottom)
	}
	app.WaitUntil(5*time.Second, func() bool { return len(terms(first)) == 1 })
	app.WaitForGone("id:terminal-close-dialog", 3*time.Second)

	// Closing the last pane leaves the workspace's terminal empty, with a button to start again.
	app.Press("id:btn-kill-terminal")
	app.Advance(time.Second)
	app.WaitFor("id:btn-start-terminal", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return len(terms(first)) == 0 })
	app.Press("id:btn-start-terminal")
	waitPanes(1)
}
