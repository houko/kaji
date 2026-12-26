//go:build !js

package workspaces

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewWorkspaceCreationProgress(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1200, 800)

	// A demo git repo plus a worktree setup hook that takes a few seconds, so the in-flight creation is visible.
	repo, err := os.MkdirTemp("/tmp", "kaji-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	_ = os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n"), 0o644)
	for _, args := range [][]string{{"init", "-b", "main"}, {"add", "."}, {"-c", "user.name=Demo", "-c", "user.email=demo@example.com", "commit", "-m", "init"}} {
		fixture.RunGitT(t, repo, args...)
	}
	pluginDir := filepath.Join(t.TempDir(), "slow-setup")
	_ = os.MkdirAll(filepath.Join(pluginDir, "hooks"), 0o755)
	_ = os.WriteFile(filepath.Join(pluginDir, "hooks", "onWorktreeCreate.sh"), []byte("#!/bin/sh\nsleep 3\n"), 0o755)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.InstallPluginDir(ctx, pluginDir); err != nil {
		t.Fatal(err)
	}

	app.WaitFor("id:welcome-open-project", 3*time.Second)
	app.Press("id:welcome-open-project")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Type("id:new-ws-path", repo)
	app.Type("id:new-ws-title", "Demo workspace")
	app.Press("id:new-ws-worktree-switch")
	app.Type("id:new-ws-branch", "feat/demo")
	fixture.ChooseNewWorkspaceProvider(app, "Kaji Demo Agent")
	app.Type("id:new-ws-prompt", "Summarize the demo files")
	app.Press("id:new-ws-submit")
	app.Screenshot("44-desktop-new-workspace-creating")

	// The keyed creation completes, closes the dialog, and selects the new workspace with its session.
	app.WaitForGone("id:new-workspace-dialog", 15*time.Second)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	// The demo agent's turn runs after the 3 s setup hook, and both slow down on a loaded machine.
	app.WaitFor("text:Analysis for", 20*time.Second)
}

// WorktreeCreationFailed creates a worktree in a repository whose post-checkout hook fails: the error says so, and once the hook is gone the same branch and folder can be created right away.
func WorktreeCreationFailed(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1200, 800)

	repo := filepath.Join(t.TempDir(), "demo")
	hooks := filepath.Join(repo, ".git", "demo-hooks")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	fixture.RunGitT(t, repo, "commit", "--allow-empty", "-m", "init")
	fixture.RunGitT(t, repo, "config", "core.hooksPath", hooks)
	if err := os.Mkdir(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\necho 'large files could not be downloaded' >&2\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	app.WaitFor("id:welcome-open-project", 3*time.Second)
	app.Press("id:welcome-open-project")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Type("id:new-ws-path", repo)
	app.Press("id:new-ws-worktree-switch")
	app.WaitFor("id:new-ws-branch", 3*time.Second)
	app.Type("id:new-ws-branch", "feat/demo")
	app.Press("id:new-ws-submit")
	app.WaitFor("text:/post-checkout hook failed: large files could not be downloaded/", 20*time.Second)
	app.Screenshot("worktree-creation-01-hook-failed")
	if entries, err := os.ReadDir(filepath.Dir(repo)); err != nil || len(entries) != 1 {
		t.Fatalf("the failed creation left %v (%v)", entries, err)
	}

	if err := os.Remove(filepath.Join(hooks, "post-checkout")); err != nil {
		t.Fatal(err)
	}
	// The form still holds what was typed, so trying again takes one press.
	if path, branch := app.Find("id:new-ws-path").Text, app.Find("id:new-ws-branch").Text; path != repo || branch != "feat/demo" {
		t.Fatalf("after the failure the form holds %q and %q", path, branch)
	}
	app.Press("id:new-ws-submit")
	app.WaitForGone("id:new-workspace-dialog", 20*time.Second)
	app.WaitFor("id:workspace-surface", 5*time.Second)
}

func FileObservationVisualAcceptance(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	cwd := fixture.DemoWorkspaceCwd(t, d)

	// 1. Explorer files tree with the demo sources and an open editor tab.
	app.WaitFor("id:explorer-file-main.go", 3*time.Second)
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:code-editor", 5*time.Second)
	app.Settle()
	app.Screenshot("fo-explorer-editor")

	// 2. Markdown opens in the rendered preview; Source switches to the editor and back.
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:editor-tab-README.md", 5*time.Second)
	app.WaitFor("id:editor-markdown-preview", 5*time.Second)
	app.Settle()
	app.Screenshot("fo-markdown")
	app.Press("id:editor-view-source")
	app.WaitFor("id:code-editor", 3*time.Second)
	app.Press("id:editor-view-preview")
	app.WaitFor("id:editor-markdown-preview", 3*time.Second)

	// 3. A clean tab reloads by itself when a session rewrites the file on disk.
	if err := os.WriteFile(filepath.Join(cwd, "README.md"), []byte("# Kaji Demo Workspace\n\nUpdated by the session while the tab was open.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("text:Updated by the session while the tab was open.", 5*time.Second)

	// 4. Create a folder, then a file inside it from the folder's menu; the tree expands to show it.
	app.Press("id:btn-explorer-new-folder")
	app.WaitFor("id:explorer-create-bar", 3*time.Second)
	app.Type("id:explorer-new-file-input", "docs")
	app.Press("id:explorer-create-submit")
	app.WaitFor("id:explorer-file-docs", 5*time.Second)
	app.Press("id:explorer-menu-docs")
	app.Press("id:explorer-new-file-in-docs")
	app.WaitFor("id:explorer-create-bar", 3*time.Second)
	app.Type("id:explorer-new-file-input", "guide.md")
	app.Press("id:explorer-create-submit")
	app.WaitFor("id:explorer-file-guide.md", 5*time.Second)
	app.WaitFor("id:editor-tab-guide.md", 5*time.Second)
	if _, err := os.Stat(filepath.Join(cwd, "docs", "guide.md")); err != nil {
		t.Fatalf("guide.md not created: %v", err)
	}
	app.Settle()
	app.Screenshot("fo-tree")

	// 5. Duplicate an entry from its menu.
	app.Press("id:explorer-menu-go.mod")
	app.Press("id:explorer-duplicate-go.mod")
	app.WaitFor("id:explorer-file-go copy.mod", 5*time.Second)

	// 6. The workspace-wide filter finds nested files; picking one opens and reveals it.
	app.Press("id:explorer-file-docs") // collapse
	app.WaitForGone("id:explorer-file-guide.md", 3*time.Second)
	app.Type("id:explorer-filter-input", "guide")
	app.WaitFor("id:explorer-result-guide.md", 5*time.Second)
	app.Settle()
	app.Screenshot("fo-filter")
	app.Press("id:explorer-result-guide.md")
	app.WaitFor("id:explorer-file-guide.md", 5*time.Second)

	// 7. A dirty tab keeps its buffer when the file changes on disk and offers Reload / Overwrite.
	app.Press("id:editor-tab-main.go")
	app.WaitFor("id:code-editor", 5*time.Second)
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-bar", 3*time.Second)
	app.Type("id:editor-find-input", "greet(")
	app.Type("id:editor-replace-input", "welcome(")
	app.Press("id:editor-replace-one")
	app.Press("id:editor-find-toggle")
	if err := os.WriteFile(filepath.Join(cwd, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:editor-conflict-banner", 5*time.Second)
	app.Settle()
	app.Screenshot("fo-conflict")

	// Reload discards the local edit and takes the disk version.
	app.Press("id:editor-conflict-reload")
	app.WaitForGone("id:editor-conflict-banner", 5*time.Second)

	// 8. Reveal in files expands the tree to the active file.
	app.Press("id:explorer-file-docs") // collapse again
	app.WaitForGone("id:explorer-file-guide.md", 3*time.Second)
	app.Press("id:editor-tab-guide.md")
	app.Press("id:editor-reveal-in-files")
	app.WaitFor("id:explorer-file-guide.md", 5*time.Second)
}

func TerminalDepthVisualAcceptance(t *testing.T) {
	// A zsh of its own: no user config, history or machine name in the terminal, and Kaji's shell integration restores this ZDOTDIR.
	zdotdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(zdotdir, ".zshrc"), []byte("PROMPT='%1~ %# '\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZDOTDIR", zdotdir)
	t.Setenv("SHELL", "/bin/zsh")
	// The zshrc of Debian and Ubuntu sets up completion, which asks a question that takes the first keys where its folders are writable by others.
	t.Setenv("skip_global_compinit", "1")
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)

	// Terminal pane: tabs toolbar with the live shell.
	fixture.ShowToolPane(app, "terminal")
	app.WaitFor("id:btn-kill-terminal", 5*time.Second)
	app.WaitFor("id:terminal-active", 5*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	var tid string
	app.WaitUntil(5*time.Second, func() bool {
		list, err := cl.ListTerminals(ctx, "")
		if err != nil || len(list) == 0 {
			return false
		}
		tid = list[0].ID
		return true
	})
	captureHas := func(text string) func() bool {
		return func() bool {
			res, err := cl.CaptureTerminalLines(ctx, protocol.TerminalCaptureRequest{TerminalID: tid})
			return err == nil && strings.Contains(res.Output, text)
		}
	}
	// Keys sent before the prompt can be lost while the shell starts.
	app.WaitUntil(10*time.Second, captureHas(" %"))
	report := func(state string) {
		t.Helper()
		// Ctrl-U first drops what waits at the prompt, such as a dropped path.
		cmd := "\x15" + `curl -s -X POST -H 'Content-Type: application/json' -d "{\"terminalId\":\"$KAJI_TERMINAL_ID\",\"token\":\"$KAJI_ACTIVITY_TOKEN\",\"state\":\"` + state + `\"}" "$KAJI_TERMINAL_ACTIVITY_URL"; clear` + "\r"
		if err := cl.SendTerminalInput(ctx, tid, cmd); err != nil {
			t.Fatal(err)
		}
	}

	// A session hook in the terminal reports a running turn: the tab shows the working dot.
	report(protocol.HookActivityRunning)
	app.WaitFor("id:terminal-activity-"+tid, 8*time.Second)

	// Rename the terminal, and drop a file, whose quoted path is typed at the prompt. A target run cannot synthesize the dialog's submit or a file drop, so it takes the same steps through the daemon.
	if err := cl.SendTerminalInput(ctx, tid, "echo kaji find demo\r"); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, captureHas("kaji find demo"))
	if nsgotest.Target() == "" {
		app.Press("id:btn-terminal-rename")
		app.WaitFor("id:terminal-rename-dialog", 3*time.Second)
		app.Clear("id:terminal-rename-input")
		app.Type("id:terminal-rename-input", "Session run")
		app.Press("id:terminal-rename-submit")
		app.DropFiles("id:terminal-active", "file:///tmp/demo%20dir/notes.md")
	} else {
		if _, err := cl.RenameTerminal(ctx, tid, "Session run"); err != nil {
			t.Fatal(err)
		}
		if err := cl.SendTerminalInput(ctx, tid, "'/tmp/demo dir/notes.md' "); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitFor("text:Session run", 3*time.Second)
	app.WaitUntil(5*time.Second, captureHas("'/tmp/demo dir/notes.md'"))

	// Find in the scrollback.
	app.Press("id:btn-terminal-find")
	app.WaitFor("id:find-input", 3*time.Second)
	app.Type("id:find-input", "kaji find")
	app.WaitUntil(3*time.Second, func() bool {
		return app.Exists("id:find-count") && strings.Contains(app.Find("id:find-count").Text, "/")
	})
	app.Settle()
	app.Screenshot("terminal-depth-01-terminal-pane")

	// The turn ends while the terminal is in view: its finished attention is cleared at once.
	app.Press("id:find-close")
	app.WaitForGone("id:find-bar", 3*time.Second)
	report(protocol.HookActivityIdle)
	app.WaitForGone("id:terminal-activity-"+tid, 8*time.Second)

	// General settings, where terminal agent hooks are enabled.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-general")
	app.Press("id:settings-automation")
	app.WaitFor("id:settings-terminal-hooks-switch", 3*time.Second)
	app.Settle()
	app.Screenshot("terminal-depth-02-settings-general")

	// New workspace dialog with its launch target.
	fixture.OpenNewWorkspaceDialog(app)
	app.WaitFor("id:new-ws-launch", 3*time.Second)
	app.Screenshot("terminal-depth-03-new-workspace")
}

func WorkspaceShellVisual(t *testing.T) {
	fixture.SeedSessionHistory(t)
	app, d := fixture.StartTestApp(t, 1280, 820)

	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// A second workspace in its own project, so grouping, ranges and tab switching have something to work with.
	second := filepath.Join(t.TempDir(), "notes-app")
	if err := os.MkdirAll(second, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(second, "TODO.md"), []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: second, Title: "notes-app"})
	if err != nil {
		t.Fatal(err)
	}
	wsList, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var demo protocol.Workspace
	for _, w := range wsList {
		if w.ID != created.Workspace.ID {
			demo = w
		}
	}
	app.WaitFor("id:ws-row-"+created.Workspace.ID, 5*time.Second)

	// Per-workspace tabs: a file opened in the demo workspace is still open after visiting another workspace.
	app.WaitFor("id:explorer-file-main.go", 3*time.Second)
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:editor-tab-main.go", 3*time.Second)
	fixture.RevealRow(app, created.Workspace.ID)
	app.Press("id:ws-row-" + created.Workspace.ID)
	app.WaitForGone("id:editor-tab-main.go", 3*time.Second)
	// With the demo agent's finish read, the row restores the workspace's layout instead of landing on the session.
	fixture.ReadWorkspaceFinish(t, app, cl, demo.ID)
	app.Press("id:ws-row-" + demo.ID)
	app.WaitFor("id:editor-tab-main.go", 3*time.Second)
	// The other workspace stays open as a tab, closable from its row's menu while the tab row is hidden.
	app.RightClick("id:ws-row-" + created.Workspace.ID)
	app.Press("id:ws-menu-more-" + created.Workspace.ID)
	app.WaitFor("id:ws-menu-tab-"+created.Workspace.ID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-tab-"+created.Workspace.ID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-rename-"+created.Workspace.ID, 3*time.Second)
	fixture.ShowDocument(app, "chat")
	app.Settle()
	app.Screenshot("workspace-shell/after-sidebar")

	// Sidebar grouped by project, with a collapsible section per project.
	app.Press("id:sidebar-options")
	app.Press("id:sidebar-group-project")
	section := "id:sidebar-section-project:" + created.Workspace.ProjectID
	app.WaitFor(section, 3*time.Second)
	app.Press(section)
	app.WaitForGone("id:ws-row-"+created.Workspace.ID, 3*time.Second)
	app.Press(section)
	app.WaitFor("id:ws-row-"+created.Workspace.ID, 3*time.Second)
	app.Screenshot("workspace-shell/after-sidebar-grouped")

	// Shift-click enters select mode; a second Shift-click selects the range; the bar archives or clears it.
	app.PressWith("id:ws-row-"+demo.ID, core.Modifiers{Shift: true})
	app.WaitFor("id:sidebar-selection-bar", 3*time.Second)
	app.PressWith("id:ws-row-"+created.Workspace.ID, core.Modifiers{Shift: true})
	app.Settle()
	app.Screenshot("workspace-shell/after-sidebar-selection")
	app.Press("id:btn-selection-clear")
	app.WaitForGone("id:sidebar-selection-bar", 3*time.Second)

	// Rename opens from the row's context menu.
	app.RightClick("id:ws-row-" + created.Workspace.ID)
	app.Press("id:ws-menu-rename-" + created.Workspace.ID)
	app.WaitFor("id:workspace-rename-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:workspace-rename-dialog", 3*time.Second)

	// Command center: the full palette, then file search alone opening a file.
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Screenshot("workspace-shell/after-command-center")
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 2*time.Second)
	fixture.ShowDocument(app, "chat")
	app.Key("mod+p")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "notes")
	app.WaitFor("id:command-center-palette >> role:option notes.md", 5*time.Second)
	app.Screenshot("workspace-shell/after-command-files")
	app.Key("enter")
	app.WaitFor("id:editor-tab-notes.md", 5*time.Second)

	fixture.OpenNewWorkspaceDialog(app)
	app.Screenshot("workspace-shell/after-new-workspace")
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 2*time.Second)

	// Settings: theme variants, What's new, onboarding, and rebinding a shortcut.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:theme-picker", 3*time.Second)
	app.Press("id:theme-choice-dark-midnight")
	app.Settle()
	app.Screenshot("workspace-shell/after-settings-appearance")
	app.Press("id:theme-choice-light")
	app.Settle()

	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "changelog")
	app.Key("enter")
	app.WaitFor("id:changelog-dialog", 3*time.Second)
	app.WaitFor("id:changelog-release-0.1.0", 3*time.Second)
	app.Screenshot("workspace-shell/after-changelog")
	app.Press("id:changelog-close")
	app.WaitForGone("id:changelog-dialog", 3*time.Second)

	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "onboarding")
	app.Key("enter")
	app.WaitFor("id:onboarding-dialog", 3*time.Second)
	app.Screenshot("workspace-shell/after-onboarding")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-providers", 3*time.Second)
	app.Press("id:onboarding-skip")
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)

	app.Press("id:settings-nav-shortcuts")
	app.WaitFor("id:settings-shortcuts", 3*time.Second)
	app.Press("id:shortcut-unassign-theme.cycle")
	app.Press("id:shortcut-record-command-center.toggle")
	app.Settle()
	app.Screenshot("workspace-shell/after-settings-shortcuts")
	app.Press("id:shortcuts-reset-all")

	// Add-project flow: create a new folder on the host and register it.
	fixture.OpenFromMore(app, "nav-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)
	app.Screenshot("workspace-shell/after-projects")
	app.Press("id:projects-add-btn")
	app.WaitFor("id:add-project-dialog", 3*time.Second)
	app.WaitFor("id:suggestion-check-tetris-clone", 5*time.Second)
	app.Screenshot("workspace-shell/after-add-project")
	app.Press("id:add-project-tab-new-folder")
	app.Type("id:add-project-parent", filepath.Dir(second))
	app.Type("id:add-project-name", "fresh-folder")
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-dialog", 5*time.Second)
	app.WaitFor("id:home-project >> text:fresh-folder", 5*time.Second)
	fixture.OpenFromMore(app, "nav-projects")
	app.WaitFor("id:archive-return", 3*time.Second)
	app.Press("id:archive-return")
	app.WaitFor("id:archive-shelf >> label:fresh-folder", 5*time.Second)
	if info, err := os.Stat(filepath.Join(filepath.Dir(second), "fresh-folder")); err != nil || !info.IsDir() {
		t.Fatalf("new folder not created: %v", err)
	}
}

func DirtyTabCloseConfirm(t *testing.T) {
	// Closing an editor tab with unsaved edits asks first; cancelling keeps the tab and its edits, discarding closes it.
	app := fixture.StartShellTestApp(t, state.BootOptions{SkipFirstRun: true})
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:explorer-file-notes.md", fixture.DemoStart)
	app.Press("id:explorer-file-notes.md")
	app.WaitFor("id:editor-tab-notes.md", 3*time.Second)
	// Markdown opens in the rendered preview; Source shows the editor.
	app.Press("id:editor-view-source")
	app.WaitFor("id:code-editor", 3*time.Second)
	app.Type("id:code-editor", "draft ")
	app.Press("id:editor-tab-close-notes.md")
	app.WaitFor("id:dirty-close-dialog", 3*time.Second)
	app.Press("id:dirty-close-cancel")
	app.WaitForGone("id:dirty-close-dialog", 3*time.Second)
	app.WaitFor("id:editor-tab-notes.md", 3*time.Second)
	app.Press("id:editor-tab-close-notes.md")
	app.WaitFor("id:dirty-close-dialog", 3*time.Second)
	app.Press("id:dirty-close-discard")
	app.WaitForGone("id:editor-tab-notes.md", 3*time.Second)
}

func ArchiveUndoKeepsWorktree(t *testing.T) {
	// Archiving a worktree workspace keeps its checkout on disk while Undo is offered, so Undo restores a working workspace; the checkout is removed once the undo toast closes.
	app, d := fixture.StartTestApp(t, 1280, 820)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	repo := filepath.Join(t.TempDir(), "archive-repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "test@kaji.dev"},
		{"config", "user.name", "Kaji Test"},
		{"commit", "--allow-empty", "-m", "init"},
	} {
		fixture.RunGitT(t, repo, args...)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "archive-wt", CreateWorktree: true, BranchName: "feat/archive-undo"})
	if err != nil {
		t.Fatal(err)
	}
	wt := created.Workspace.Cwd
	row := "id:ws-row-" + created.Workspace.ID
	archive := func() {
		app.WaitFor(row, 5*time.Second)
		app.RightClick(row)
		app.Press("id:ws-menu-archive-" + created.Workspace.ID)
		app.WaitForGone(row, 5*time.Second)
	}

	archive()
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree removed while undo is still offered: %v", err)
	}
	// The daemon's push can take the row away before the archive call's reply shows the toast that offers Undo.
	app.WaitFor("text:Undo", 5*time.Second)
	app.Press("text:Undo")
	app.WaitFor(row, 5*time.Second)
	// The undo window is the archive toast's lifetime, which runs on the app's clock.
	app.Advance(7 * time.Second)
	time.Sleep(time.Second)
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("undone archive still removed the worktree: %v", err)
	}

	archive()
	app.Advance(7 * time.Second)
	if !fixture.PollSettle(app, 15*time.Second, func() bool {
		_, err := os.Stat(wt)
		return os.IsNotExist(err)
	}) {
		t.Fatal("worktree still on disk after the undo window passed")
	}
}

// ConfirmedArchiveUndo archives an open worktree with uncommitted work through its confirmation: it goes on to the workspace that needs the user, and Undo brings the workspace back with its checkout.
func ConfirmedArchiveUndo(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 5*time.Second)
	repo := seedLifecycleRepo(t)
	cl := dialTestClient(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Deploy", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:sidebar-section-inbox:needs", 10*time.Second)
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "checkout-flow", CreateWorktree: true, BranchName: "feat/checkout-flow"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace
	if err := os.WriteFile(filepath.Join(ws.Cwd, "README.md"), []byte("# Acme Shop\n\nOne page checkout.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current := func() protocol.Workspace {
		t.Helper()
		list, err := cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if w.ID == ws.ID {
				return w
			}
		}
		t.Fatal("the workspace is gone")
		return protocol.Workspace{}
	}
	row := "id:ws-row-" + ws.ID
	app.WaitFor(row, 5*time.Second)
	app.Press(row)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitUntil(10*time.Second, func() bool { st := current().CheckoutStatus; return st != nil && st.Dirty })
	// The app asks by what it knows, which the row shows.
	app.WaitFor(row+" >> text:/^\\+[1-9]/", 10*time.Second)
	app.Screenshot("confirmed-archive-00-changes")

	app.RightClick(row)
	app.Press("id:ws-menu-archive-" + ws.ID)
	app.WaitFor("id:archive-confirm-dialog", 10*time.Second)
	app.Press("id:archive-confirm-delete")
	// The page of the next workspace can have an Undo of its own.
	undo := "label:Archived checkout-flow >> text:Undo"
	app.WaitFor(undo, 10*time.Second)
	// The waits below may move the clock past the toast's five seconds; the pointer over it holds its timeout.
	app.Hover(undo)
	app.WaitForGone(row, 5*time.Second)
	app.WaitFor("id:session-conversation >> text:Run shell verification with permission >> nth=0", 5*time.Second)
	app.Settle()
	app.Screenshot("confirmed-archive-01-undo")
	if _, err := os.Stat(ws.Cwd); err != nil {
		t.Fatalf("worktree removed while undo is still offered: %v", err)
	}
	app.Press(undo)
	app.WaitFor(row, 5*time.Second)
	// The undo window is the archive toast's lifetime, which runs on the app's clock.
	fixture.ExpireToasts(app)
	app.WaitForGone(undo, 3*time.Second)
	if w := current(); w.Archived {
		t.Fatal("Undo left the workspace archived")
	}
	if b, err := os.ReadFile(filepath.Join(ws.Cwd, "README.md")); err != nil || !strings.Contains(string(b), "One page checkout.") {
		t.Fatalf("Undo lost the uncommitted work: %v", err)
	}
}
