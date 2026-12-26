//go:build !js

package navigation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SidebarRowReadsRight covers what a sidebar row says of itself, in light, default dark and zinc: the open row keeps its state, which gives way to Snooze and Done only under the pointer or the list's cursor, the selected rows alone carry a check, and a project's title is its name as written.
func SidebarRowReadsRight(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "rows-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	repo := filepath.Join(dir, "kaji")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	fixture.RunGitT(t, repo, "commit", "--allow-empty", "-m", "initial")
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	create := func(title, prompt string) protocol.CreateWorkspaceResponse {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: prompt})
		if err != nil || res.Session == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return res
	}
	finished := func(title string) string {
		t.Helper()
		res := create(title, "Summarize the open work")
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 15000); err != nil {
			t.Fatal(err)
		}
		return res.Workspace.ID
	}
	docs, notes := finished("Refresh the docs"), finished("Release notes")
	// Between the others, whichever way the list runs.
	open := create("Migrate the storage", "hello, hang forever").Workspace
	asking := create("Publish the release", "Run shell verification with permission").Workspace.ID
	if open.ProjectID == "" {
		t.Fatal("the workspace has no project")
	}

	for _, look := range []struct{ name, appearance, variant string }{{"light", "light", ""}, {"dark", "dark", ""}, {"zinc", "dark", "zinc"}} {
		t.Run(look.name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
			}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.FocusingViews(), fixture.EnglishStorage(map[string]string{
				"kaji.appearance":      `{"version":0,"value":"` + look.appearance + `"}`,
				"kaji.themeVariant":    `{"version":0,"value":"` + look.variant + `"}`,
				"kaji.sidebarGrouping": `{"version":0,"value":"project"}`,
			}))
			row := func(id string) string { return "id:ws-row-" + id }
			app.WaitFor(row(open.ID), 10*time.Second)
			title := "id:sidebar-section-project:" + open.ProjectID + " >> text:kaji"
			app.WaitFor(title, 5*time.Second)
			if got := app.Find(title).Text; got != "kaji" {
				t.Fatalf("the project's title is %q, want its name kaji", got)
			}

			// 1. The open row says how long its turn has run, until the pointer is on it.
			app.Press(row(open.ID))
			app.WaitFor("id:workspace-surface", 5*time.Second)
			app.HoverOut()
			app.WaitFor("id:ws-state-"+open.ID, 5*time.Second)
			app.Hover(row(open.ID))
			app.WaitFor("id:ws-snooze-"+open.ID, 3*time.Second)
			app.WaitForGone("id:ws-state-"+open.ID, 3*time.Second)
			app.Hover(row(docs))
			app.WaitFor("id:ws-done-"+docs, 3*time.Second)
			app.WaitFor("id:ws-state-"+open.ID, 3*time.Second)
			app.Settle()
			app.Screenshot("sidebar-row/" + look.name + "-hover")
			app.HoverOut()
			app.WaitForGone("id:ws-done-"+docs, 3*time.Second)
			app.WaitFor("id:ws-state-"+docs, 3*time.Second)

			// 2. Two selected rows carry a check, the open one between them does not, until it is selected as well.
			for _, id := range []string{docs, asking} {
				app.RightClick(row(id))
				app.WaitFor("id:ws-menu-more-"+id, 3*time.Second)
				app.Press("id:ws-menu-more-" + id)
				app.WaitFor("id:ws-menu-select-"+id, 3*time.Second)
				app.Press("id:ws-menu-select-" + id)
				app.WaitFor("id:ws-picked-"+id, 3*time.Second)
			}
			for id, want := range map[string]bool{docs: true, asking: true, open.ID: false, notes: false} {
				if picked, marked := app.Exists("id:ws-picked-"+id), app.Find(row(id)).Props.Selected; picked != want || marked != want {
					t.Fatalf("row %s shows a check %v and counts as selected %v, want %v", id, picked, marked, want)
				}
			}

			// 3. The list's cursor brings the actions of its row, which the open one is at first.
			app.Focus("id:sidebar-list")
			app.WaitFor("id:ws-snooze-"+open.ID, 3*time.Second)
			at := open.ID
			app.Key("j")
			app.WaitUntil(3*time.Second, func() bool {
				for _, id := range []string{docs, notes, asking} {
					if app.Exists("id:ws-snooze-" + id) {
						at = id
						return true
					}
				}
				return false
			})
			app.WaitFor("id:ws-state-"+open.ID, 3*time.Second)
			app.HoverOut()
			app.Settle()
			app.Screenshot("sidebar-row/" + look.name + "-selected")
			app.Key("k")
			app.WaitForGone("id:ws-snooze-"+at, 3*time.Second)
			app.Key("x")
			app.WaitFor("id:ws-picked-"+open.ID, 3*time.Second)
			app.Press("id:btn-selection-clear")
			app.WaitForGone("id:sidebar-selection-bar", 3*time.Second)
			app.WaitForGone("id:ws-picked-"+open.ID, 3*time.Second)
		})
	}
}
