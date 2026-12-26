//go:build !js

package acceptance

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AcceptPanes walks the workspace's non-chat surfaces end to end against a real daemon: the header and its menus, the Explorer, the editor with its viewers, the terminal, the browser, the scripts pane, the split layout and the status bar.
func AcceptPanes(t *testing.T) {
	// A zsh of its own: no user config, history or machine name in the terminal.
	zdotdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(zdotdir, ".zshrc"), []byte("PROMPT='%1~ %# '\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZDOTDIR", zdotdir)
	t.Setenv("SHELL", "/bin/zsh")

	app, d := fixture.StartTestApp(t, 1280, 820)
	headless := nsgotest.Target() == ""
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:ws-header", 3*time.Second)
	cwd := fixture.DemoWorkspaceCwd(t, d)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	wsID := list[0].ID
	workspace := func() protocol.Workspace {
		t.Helper()
		all, err := cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range all {
			if w.ID == wsID {
				return w
			}
		}
		t.Fatalf("workspace %s is gone", wsID)
		return protocol.Workspace{}
	}

	// ---- Header ----
	app.WaitFor("id:ws-breadcrumbs", 3*time.Second)
	app.WaitFor("id:btn-branch-switcher", 5*time.Second)
	app.WaitFor("id:ws-header-status", 3*time.Second)
	app.WaitFor("id:workspace-documents", 3*time.Second)
	app.WaitFor("id:explorer-file-main.go", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-01-header-explorer")

	// The branch menu lists the checkout's branches with the current one checked.
	app.Press("id:btn-branch-switcher")
	app.WaitFor("label:New branch", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-02-branch-menu")
	app.Key("Escape")
	app.WaitForGone("label:New branch", 3*time.Second)

	// ⋯ moves the workspace across its board, and the daemon keeps the column.
	app.Press("id:ws-header-more")
	app.WaitFor("id:ws-more-rename", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-03-more-menu")
	app.Press("id:btn-ws-board-status")
	app.Press("id:ws-board-" + string(protocol.BoardInProgress))
	app.WaitUntil(5*time.Second, func() bool { return workspace().BoardStatus == protocol.BoardInProgress })
	app.WaitForGone("id:ws-more-rename", 3*time.Second)

	// ⋯ Rename opens the rename dialog.
	app.Press("id:ws-header-more")
	app.Press("id:ws-more-rename")
	app.WaitFor("id:workspace-rename-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-03b-rename-dialog")
	app.Key("Escape")

	// ---- Explorer ----
	// A tracked file changed on disk shows its git badge once the tree refreshes.
	if err := os.WriteFile(filepath.Join(cwd, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Press("label:Refresh")
	app.WaitFor("id:explorer-file-main.go >> text:M", 5*time.Second)

	// The filter searches the workspace.
	app.Type("id:explorer-filter-input", "notes")
	app.WaitFor("id:explorer-result-notes.md", 5*time.Second)
	app.Clear("id:explorer-filter-input")
	app.WaitForGone("id:explorer-result-notes.md", 3*time.Second)
	app.Type("id:explorer-filter-input", "zzzz-nothing")
	app.WaitFor("id:explorer-no-matches", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-04-explorer-no-matches")
	app.Clear("id:explorer-filter-input")
	app.WaitFor("id:explorer-file-main.go", 3*time.Second)

	// New folder, then a new file in it from the folder's menu: both land on disk and the file opens in the editor.
	app.Press("id:btn-explorer-new-folder")
	app.WaitFor("id:explorer-create-bar", 3*time.Second)
	app.Type("id:explorer-new-file-input", "docs")
	app.Press("id:explorer-create-submit")
	app.WaitFor("id:explorer-file-docs", 5*time.Second)
	app.Press("id:explorer-menu-docs")
	app.Press("id:explorer-new-file-in-docs")
	app.WaitFor("id:explorer-create-bar", 3*time.Second)
	app.Type("id:explorer-new-file-input", "guide.md")
	app.Settle()
	app.Screenshot("accept-panes-05-explorer-create")
	app.Press("id:explorer-create-submit")
	app.WaitFor("id:explorer-file-guide.md", 5*time.Second)
	app.WaitFor("id:editor-tab-guide.md", 5*time.Second)
	if _, err := os.Stat(filepath.Join(cwd, "docs", "guide.md")); err != nil {
		t.Fatalf("new file not created on disk: %v", err)
	}

	// Duplicate and delete from a file's menu.
	app.Press("id:explorer-menu-notes.md")
	app.Press("id:explorer-duplicate-notes.md")
	app.WaitUntil(5*time.Second, func() bool {
		m, _ := filepath.Glob(filepath.Join(cwd, "notes*copy*.md"))
		return len(m) == 1
	})
	dups, _ := filepath.Glob(filepath.Join(cwd, "notes*copy*.md"))
	dupName := filepath.Base(dups[0])
	app.WaitFor("id:explorer-file-"+dupName, 5*time.Second)
	// Delete removes the entry for good, a folder with all it holds, so it asks first: Cancel keeps it.
	app.Press("id:explorer-menu-" + dupName)
	app.Press("label:Delete")
	app.WaitFor("id:explorer-delete-confirm", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-06-explorer-delete-confirm")
	app.Press("label:Cancel")
	app.WaitForGone("id:explorer-delete-confirm", 3*time.Second)
	if _, err := os.Stat(dups[0]); err != nil {
		t.Fatalf("cancelled delete removed the file: %v", err)
	}
	app.Press("id:explorer-menu-" + dupName)
	app.Press("label:Delete")
	app.WaitFor("id:explorer-delete-confirm", 3*time.Second)
	app.Press("id:explorer-delete-confirm-run")
	app.WaitForGone("id:explorer-file-"+dupName, 5*time.Second)
	if _, err := os.Stat(dups[0]); !os.IsNotExist(err) {
		t.Fatalf("deleted file still on disk: %v", err)
	}

	// Ports tab and its empty state.
	app.Press("id:explorer-tab-ports")
	app.WaitFor("id:explorer-ports-panel", 3*time.Second)
	app.Press("id:explorer-tab-files")
	app.WaitFor("id:explorer-file-main.go", 3*time.Second)

	// ---- Editor ----
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:pane-editor", 3*time.Second)
	app.WaitFor("id:editor-tab-README.md", 3*time.Second)
	app.WaitFor("id:editor-markdown-preview", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-07-editor-markdown-preview")
	app.Press("id:editor-view-source")
	app.WaitFor("id:code-editor", 3*time.Second)

	// Find counts the matches ignoring case, and Replace All replaces exactly those.
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-bar", 3*time.Second)
	app.Type("id:editor-find-input", "kaji")
	app.Type("id:editor-replace-input", "Kiln")
	app.WaitFor("id:editor-find-bar >> text:1/1", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-08-editor-find-replace")
	app.Press("id:editor-replace-all")
	app.WaitFor("id:editor-tab-README.md >> text:README.md •", 3*time.Second)
	app.WaitFor("id:editor-find-bar >> text:0/0", 3*time.Second)
	app.Press("id:editor-save")
	app.WaitUntil(5*time.Second, func() bool {
		b, _ := os.ReadFile(filepath.Join(cwd, "README.md"))
		return strings.Contains(string(b), "Kiln Demo Workspace")
	})
	app.WaitFor("id:editor-tab-README.md >> text:README.md", 3*time.Second)
	app.Press("label:Close")
	app.WaitForGone("id:editor-find-bar", 3*time.Second)

	// Revert drops an unsaved edit.
	app.Press("id:editor-tab-guide.md")
	app.WaitFor("id:code-editor", 3*time.Second)
	if headless {
		app.Type("id:code-editor", "draft")
		app.WaitFor("id:editor-tab-guide.md >> text:guide.md •", 3*time.Second)
		app.Press("id:editor-revert")
		app.WaitFor("id:editor-tab-guide.md >> text:guide.md", 3*time.Second)
		if app.Exists("id:editor-tab-guide.md >> text:guide.md •") {
			t.Fatal("revert left the tab dirty")
		}
	}

	// Reveal in Files, then the tab's close button.
	app.Press("id:editor-reveal-in-files")
	app.WaitFor("id:explorer-file-guide.md", 3*time.Second)
	app.Press("id:editor-tab-close-guide.md")
	app.WaitForGone("id:editor-tab-guide.md", 3*time.Second)

	// ---- Terminal ----
	fixture.ShowToolPane(app, "terminal")
	app.WaitFor("id:pane-terminal", 3*time.Second)
	app.WaitFor("id:btn-kill-terminal", 8*time.Second)
	app.WaitFor("id:tab-close-terminal", 3*time.Second)
	terms := func() []protocol.TerminalInfo {
		l, err := cl.ListTerminals(ctx, wsID)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	app.WaitUntil(5*time.Second, func() bool { return len(terms()) == 1 })
	tid := terms()[0].ID
	if err := cl.SendTerminalInput(ctx, tid, "echo accept panes\r"); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool {
		res, err := cl.CaptureTerminalLines(ctx, protocol.TerminalCaptureRequest{TerminalID: tid})
		return err == nil && strings.Contains(res.Output, "accept panes")
	})

	// Rename, kept by the daemon.
	app.Press("id:btn-terminal-rename")
	app.WaitFor("id:terminal-rename-dialog", 3*time.Second)
	if headless {
		app.Clear("id:terminal-rename-input")
		app.Type("id:terminal-rename-input", "Dev shell")
		app.Press("id:terminal-rename-submit")
	} else {
		app.Key("Escape")
		if _, err := cl.RenameTerminal(ctx, tid, "Dev shell"); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitForGone("id:terminal-rename-dialog", 3*time.Second)
	app.WaitFor("id:terminal-tab-"+tid+" >> text:Dev shell", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return terms()[0].Title == "Dev shell" })

	// Find in the scrollback.
	app.Press("id:btn-terminal-find")
	app.WaitFor("id:find-input", 3*time.Second)
	app.Type("id:find-input", "accept")
	app.WaitUntil(3*time.Second, func() bool {
		return app.Exists("id:find-count") && strings.Contains(app.Find("id:find-count").Text, "/")
	})
	app.Settle()
	app.Screenshot("accept-panes-09-terminal-find")
	app.Press("id:find-close")
	app.WaitForGone("id:find-bar", 3*time.Second)

	// Split starts a second terminal beside the first, in the same tab.
	app.Press("id:btn-terminal-split-right")
	app.Advance(time.Second)
	app.WaitFor("id:split-divider-", 8*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return len(terms()) == 2 })
	app.Settle()
	app.Screenshot("accept-panes-10-terminal-split")
	// A shell titles its terminal with its long working directory: the tab stays capped, so New terminal stays in view.
	longTitle := "private/var/folders/rk/nnwp390s41b72k1vbxqbfyvw0000gn/T/kaji-demo-255e63"
	var tid2 string
	for _, tt := range terms() {
		if tt.ID != tid {
			tid2 = tt.ID
		}
	}
	if _, err := cl.RenameTerminal(ctx, tid2, longTitle); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:terminal-tab-"+tid+" >> text:"+longTitle, 5*time.Second)
	app.Settle()
	if w := app.Find("id:terminal-tab-" + tid).Frame.Size.Width; w > 260 {
		t.Fatalf("a long terminal title widened its tab to %.0fpt, pushing New terminal out of view", w)
	}

	// Kill the focused terminal: the daemon drops it, and the first has the tab to itself again.
	app.Press("id:btn-kill-terminal")
	app.Advance(time.Second)
	app.WaitForGone("id:split-divider-", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return len(terms()) == 1 && terms()[0].ID == tid })
	app.WaitFor("id:terminal-tab-"+tid+" >> text:Dev shell", 5*time.Second)

	// ---- Browser ----
	fixture.ShowToolPane(app, "browser")
	app.WaitFor("id:pane-browser", 3*time.Second)
	app.WaitFor("id:browser-tab-1", 3*time.Second)
	app.Press("id:browser-new-tab-btn")
	app.WaitFor("id:browser-tab-2", 3*time.Second)
	app.Clear("id:browser-url-input")
	app.Type("id:browser-url-input", "localhost:5173")
	app.Press("id:browser-go-btn")
	// Under -target a real web view loads the address; nothing listens there, so the page it settles on is the engine's to report.
	if headless {
		app.WaitFor("id:browser-tab-2 >> text:localhost:5173", 3*time.Second)
		app.Press("id:browser-tab-1")
		app.WaitUntil(3*time.Second, func() bool {
			return !strings.Contains(app.Find("id:browser-url-input").Text, "5173")
		})
	}

	// DevTools logs every run, the same command twice included.
	app.Press("id:browser-devtools-toggle")
	app.WaitFor("id:browser-devtools-drawer", 3*time.Second)
	for range 2 {
		app.Type("id:browser-devtools-input", "1+1")
		app.Press("id:browser-devtools-run")
	}
	app.WaitUntil(3*time.Second, func() bool { return len(app.Query("id:browser-devtools-drawer >> text:> 1+1")) == 2 })
	app.Press("id:btn-browser-design-mode")
	app.WaitFor("id:browser-design-bar", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-11-browser-devtools-design")
	app.Press("id:btn-browser-design-mode")
	app.WaitForGone("id:browser-design-bar", 3*time.Second)
	app.Press("id:browser-devtools-toggle")
	app.WaitForGone("id:browser-devtools-drawer", 3*time.Second)

	// ---- Scripts ----
	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)
	app.WaitFor("id:ws-env-section", 3*time.Second)
	app.Type("id:ws-env-key-input", "API_URL")
	app.Type("id:ws-env-val-input", "http://127.0.0.1:9000")
	app.Press("id:btn-ws-env-add")
	app.WaitFor("id:ws-env-row-API_URL", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		env, err := cl.GetWorkspaceEnv(ctx, wsID)
		return err == nil && env.Env["API_URL"] == "http://127.0.0.1:9000"
	})
	if app.Exists("id:ws-env-row-API_URL >> text:http://127.0.0.1:9000") {
		t.Fatal("env value shown before reveal")
	}
	app.Press("id:btn-ws-env-reveal")
	app.WaitFor("id:ws-env-row-API_URL >> text:http://127.0.0.1:9000", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-12-scripts-env")
	app.Press("id:ws-env-row-API_URL >> label:Delete")
	app.WaitForGone("id:ws-env-row-API_URL", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		env, err := cl.GetWorkspaceEnv(ctx, wsID)
		_, has := env.Env["API_URL"]
		return err == nil && !has
	})

	// Every tool pane opened has a closable document tab.
	for _, k := range []string{"scripts", "browser", "terminal", "editor"} {
		app.WaitFor("id:tab-close-"+k, 3*time.Second)
		app.Press("id:tab-close-" + k)
		app.WaitForGone("id:tab-close-"+k, 3*time.Second)
	}

	// ---- Split layout ----
	fixture.ToggleReviewSplit(app)
	app.WaitFor("id:split-pane-host", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-13-review-split")
	app.RightClick("id:tab-diff")
	app.Press("id:split-close")
	app.WaitForGone("id:split-pane-host", 3*time.Second)

	// Explorer toggle hides and shows the right panel.
	app.Press("id:btn-toggle-explorer")
	app.WaitForGone("id:right-explorer", 3*time.Second)
	app.Press("id:explorer-tab-ports")
	app.WaitFor("id:explorer-ports-panel", 3*time.Second)
	app.Press("id:explorer-tab-ports")
	app.WaitForGone("id:right-explorer", 3*time.Second)
	app.Press("id:explorer-tab-files")
	app.WaitFor("id:right-explorer", 3*time.Second)

	// ---- Status bar ----
	if _, err := cl.ArchiveWorkspace(ctx, wsID, false, true); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:archived-workspace-banner", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-panes-14-archived-status-bar")
	app.Press("id:btn-unarchive-workspace")
	app.WaitForGone("id:archived-workspace-banner", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !workspace().Archived })
}
