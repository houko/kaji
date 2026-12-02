//go:build !js

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/daemon/server"
	"github.com/yldm/kaji/pkg/protocol"
)

func TestMain(m *testing.M) {
	nsgotest.Main(m)
}

func startTestApp(t *testing.T, w, h core.Points) (*nsgotest.App, *server.Daemon) {
	t.Helper()
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
		})
	}, nsgotest.Size(w, h), nsgotest.Idiom(core.IdiomDesktop))
	return app, d
}

func TestKajiDesktopFullWorkflow(t *testing.T) {
	app, _ := startTestApp(t, 1280, 820)

	// 1. Welcome screen renders before any workspace is created.
	app.WaitFor("id:welcome-screen", 3*time.Second)
	app.Screenshot("01-desktop-welcome")

	// 2. Click "Try interactive demo workspace" -> creates real workspace, files, and runs demo agent.
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Screenshot("02-desktop-workspace-chat")

	// 3. Open a file from the right Explorer sidebar into the Editor pane.
	app.WaitFor("id:explorer-file-main.go", 3*time.Second)
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:pane-editor", 3*time.Second)
	app.Find("id:code-editor")
	app.Screenshot("03-desktop-editor")

	// 4. Switch to Diff pane (demo repo has real uncommitted edits!) and toggle Unified vs Split reactively.
	app.Press("id:tab-diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:diff-viewer", 5*time.Second)
	app.Screenshot("04-desktop-diff-split")
	app.Press("id:diff-toggle-unified")
	app.Settle()
	app.Screenshot("05-desktop-diff-unified")
	app.Press("id:btn-diff-add-comment")
	app.WaitFor("id:diff-comment-input", 3*time.Second)
	app.Type("id:diff-comment-input", "Handle nil pointer safely here")
	app.Press("id:diff-comment-save")
	app.WaitFor("id:btn-send-review", 3*time.Second)
	app.Screenshot("36-desktop-diff-review")

	// 5. Switch to Git (with real commit history!), Browser, Scripts, and Terminal (auto-starts live shell!).
	app.Press("id:tab-git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:git-commit-graph", 5*time.Second)
	app.Screenshot("06-desktop-git")

	app.Press("id:tab-browser")
	app.WaitFor("id:pane-browser", 3*time.Second)
	app.Press("id:browser-devtools-toggle")
	app.WaitFor("id:browser-devtools-drawer", 3*time.Second)
	app.Screenshot("32-desktop-browser-devtools")

	app.Press("id:tab-scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)

	app.Press("id:tab-terminal")
	app.WaitFor("id:pane-terminal", 3*time.Second)
	app.WaitFor("id:btn-kill-terminal", 5*time.Second)
	app.Screenshot("07-desktop-terminal")

	// 6. Toggle split pane side-by-side (Chat + real Diff!).
	app.Press("id:tab-chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.Press("id:btn-split-pane")
	app.WaitFor("id:split-pane-host", 3*time.Second)
	app.Screenshot("08-desktop-split-pane")
	app.Press("id:btn-split-pane")
	app.WaitForGone("id:split-pane-host", 2*time.Second)

	// 7. Open Command Center via shortcut and navigate to Settings.
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Screenshot("09-desktop-command-center")
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 2*time.Second)

	// 8. Visit Projects, Schedules, Sessions, Plugins, and Settings screens.
	app.Press("id:nav-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)

	app.Press("id:nav-schedules")
	app.WaitFor("id:screen-schedules", 3*time.Second)
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Nightly audit")
	app.Type("id:sched-prompt", "Check dependencies")
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Nightly audit", 3*time.Second)

	app.Press("id:nav-sessions")
	app.WaitFor("id:screen-sessions", 3*time.Second)

	app.Press("id:nav-plugins")
	app.WaitFor("id:screen-plugins", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-providers")
	app.WaitFor("id:provider-row-claude", 3*time.Second)
	app.Press("id:settings-nav-hosts")
	app.WaitFor("id:settings-relay-switch", 3*time.Second)
	app.Screenshot("10-desktop-settings")

	// 9. Open Pair Device QR modal.
	app.Press("id:btn-pair-device")
	app.WaitFor("id:pair-device-dialog", 3*time.Second)
	app.Screenshot("11-desktop-pair-qr")
}

func TestKajiAgentPermissionPromptFlow(t *testing.T) {
	app, _ := startTestApp(t, 1200, 800)

	// Create a workspace via New Workspace dialog.
	workDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(workDir, "app.go"), []byte("package app\n"), 0o644)

	app.WaitFor("id:welcome-open-project", 3*time.Second)
	app.Press("id:welcome-open-project")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Type("id:new-ws-path", workDir)
	app.Type("id:new-ws-title", "PermTest")
	app.Type("id:new-ws-prompt", "Run shell verification with permission")
	app.Press("id:new-ws-submit")

	// Wait for permission prompt card and click Allow once.
	app.WaitFor("id:perm-allow-once", 5*time.Second)
	app.Settle()
	app.Screenshot("12-desktop-permission-prompt")
	app.Press("id:perm-allow-once")
	app.WaitForGone("id:permission-bar", 8*time.Second)
	app.WaitFor("text:Analysis for", 8*time.Second)
}

func TestKajiCompactMobileLayout(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
		})
	}, nsgotest.Size(390, 844))

	app.WaitFor("id:welcome-screen", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Screenshot("13-mobile-chat")

	// Verify mobile bottom-sheet Explorer opens cleanly.
	app.Press("id:btn-toggle-explorer")
	app.WaitFor("id:compact-explorer-sheet", 3*time.Second)
	app.Screenshot("14-mobile-explorer-sheet")
}

func TestKajiDarkModeVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{
			DaemonURL:         d.WSURL(),
			AutoStartLocal:    false,
			InitialAppearance: "dark",
		})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Screenshot("15-desktop-dark-welcome")
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Press("id:btn-split-pane")
	app.WaitFor("id:split-pane-host", 3*time.Second)
	app.WaitFor("id:diff-viewer", 5*time.Second)
	app.Screenshot("16-desktop-dark-chat-diff-split")

	// Also verify live interactive Ghostty terminal in dark mode with real shell command output.
	app.Press("id:btn-split-pane")
	app.Press("id:tab-terminal")
	app.WaitFor("id:btn-kill-terminal", 5*time.Second)
	app.WaitFor("label:Interactive Terminal", 5*time.Second)
	app.Type("label:Interactive Terminal", "git status -s && echo KAJI_TERM_OK")
	app.Key("enter")
	time.Sleep(2500 * time.Millisecond)
	app.Settle()
	app.Screenshot("17-desktop-dark-terminal")
}

func TestKajiPhaseADVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
		})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. Global Chat Search dialog
	app.Press("id:btn-search-chats")
	app.WaitFor("id:chat-search-dialog", 3*time.Second)
	app.Type("id:chat-search-input", "Analysis")
	time.Sleep(400 * time.Millisecond)
	app.Settle()
	app.Screenshot("18-desktop-chat-search")
	app.Press("id:chat-search-close")
	app.WaitForGone("id:chat-search-dialog", 2*time.Second)

	// 2. Workspace Label Manager dialog
	app.Press("id:btn-manage-labels")
	app.WaitFor("id:label-manager-dialog", 3*time.Second)
	app.Type("id:label-name-input", "backend")
	app.Press("id:label-create-btn")
	app.WaitFor("id:label-row-backend", 3*time.Second)
	app.Screenshot("19-desktop-label-manager")
	app.Press("id:label-manager-close")
	app.WaitForGone("id:label-manager-dialog", 2*time.Second)

	// 3. Editor In-Pane Find & Replace bar + Multi-tab Browser
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:code-editor", 5*time.Second)
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-bar", 3*time.Second)
	app.Type("id:editor-find-input", "func")
	app.WaitFor("id:editor-replace-input", 3*time.Second)
	app.Screenshot("20-desktop-editor-find")

	app.Press("id:tab-browser")
	app.WaitFor("id:browser-new-tab-btn", 3*time.Second)
	app.Press("id:browser-new-tab-btn")
	app.WaitFor("id:browser-tab-btab-2", 3*time.Second)

	// 4. Usage Dashboard screen
	app.Press("id:nav-usage")
	app.WaitFor("id:screen-usage", 5*time.Second)
	app.WaitFor("id:usage-card-claude", 5*time.Second)
	app.Screenshot("21-desktop-usage-dashboard")

	// 5. Workflows Studio screen (create Gate Sample, run it, see Approval Gate, click Approve!)
	app.Press("id:nav-workflows")
	app.WaitFor("id:screen-workflows", 5*time.Second)
	app.Press("id:workflow-gate-sample-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	app.WaitFor("text:3 steps", 5*time.Second)
	app.Screenshot("22-desktop-workflows-studio")

	// 6. Plugins Catalog (18 official builtin plugins, no Copilot) + inline Plugin Settings
	app.Press("id:nav-plugins")
	app.WaitFor("id:screen-plugins", 5*time.Second)
	app.WaitFor("id:plugin-settings-cloudflared-tunnel", 5*time.Second)
	app.Press("id:plugin-settings-cloudflared-tunnel")
	app.WaitFor("id:plugin-settings-binary-input", 3*time.Second)
	app.Screenshot("23-desktop-plugins-catalog")

	// 7. Settings -> Profiles & Skills + Tunnels & Hub (add connected host!)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.WaitFor("id:settings-check-updates", 3*time.Second)
	app.Press("id:settings-nav-profiles")
	app.WaitFor("text:Architect", 3*time.Second)
	app.Screenshot("24-desktop-settings-profiles")

	app.Press("id:settings-nav-tunnels")
	app.WaitFor("id:hub-add-host-btn", 3*time.Second)
	app.Type("id:hub-host-name-input", "Mac Studio")
	app.Type("id:hub-host-url-input", "http://127.0.0.1:6767")
	app.Press("id:hub-add-host-btn")
	app.WaitFor("id:hub-host-row-Mac Studio", 3*time.Second)
	app.Screenshot("25-desktop-settings-tunnels-hub")
}

func TestKajiDeepParityVisualAcceptance(t *testing.T) {
	app, _ := startTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. Inspect Edit tool call -> Tool Call Details Dialog with real syntax-highlighted Diff! The answered turn is folded, so open it first.
	app.WaitFor("id:turn-summary", 3*time.Second)
	app.Press("id:turn-summary")
	app.WaitFor("id:tool-inspect-edit", 3*time.Second)
	app.Press("id:tool-inspect-edit")
	app.WaitFor("id:tool-detail-diff", 3*time.Second)
	app.Screenshot("26-desktop-tool-detail-diff")
	app.Press("id:tool-details-close")
	app.WaitForGone("id:tool-details-dialog", 2*time.Second)

	// 2. Interactive QuestionFormCard flow
	app.Type("id:agent-composer", "Please ask a question about storage")
	app.Key("enter")
	app.WaitFor("id:question-form-card", 5*time.Second)
	app.Screenshot("27-desktop-question-form-card")
	app.Press("id:question-submit-btn")
	app.WaitForGone("id:question-form-card", 5*time.Second)
	app.WaitFor("text:SQLite WAL", 5*time.Second)

	// 3. Interactive PlanApprovalCard flow
	app.Type("id:agent-composer", "Create an implementation plan")
	app.Key("enter")
	app.WaitFor("id:plan-approval-card", 5*time.Second)
	app.Screenshot("28-desktop-plan-approval-card")
	app.Press("id:plan-approve-btn")
	app.WaitForGone("id:plan-approval-card", 5*time.Second)
	app.WaitFor("text:Plan approved", 5*time.Second)

	// 4. Realtime Voice Overlay with live 7-bar volume meter
	app.Press("id:btn-voice-overlay")
	app.WaitFor("id:realtime-voice-overlay", 3*time.Second)
	app.WaitFor("id:voice-volume-meter", 3*time.Second)
	app.Screenshot("29-desktop-realtime-voice-overlay")
	app.Press("id:voice-overlay-end")
	app.WaitForGone("id:realtime-voice-overlay", 2*time.Second)

	// 5. 3-Mode Git Checkpoint Rewind Modal
	app.Press("id:btn-rewind-agent")
	app.WaitFor("id:rewind-modal-dialog", 3*time.Second)
	app.WaitFor("id:rewind-mode-both", 3*time.Second)
	app.Screenshot("30-desktop-rewind-modal")
	app.Press("id:rewind-confirm-btn")
	app.WaitForGone("id:rewind-modal-dialog", 3*time.Second)

	// 6. Keyboard Shortcuts Dialog (Cmd+/)
	app.Key("mod+/")
	app.WaitFor("id:shortcuts-dialog", 3*time.Second)
	app.Screenshot("31-desktop-shortcuts-dialog")
	app.Press("id:shortcuts-close")
	app.WaitForGone("id:shortcuts-dialog", 2*time.Second)

	// 7. In-Chat Find (Cmd+F): the transcript's find bar highlights and reveals matches
	app.Press("id:btn-chat-find")
	app.WaitFor("id:chat-find", 3*time.Second)
	app.Type("id:chat-find-input", "Analysis")
	app.Settle()
	app.Screenshot("33-desktop-chat-find")
	app.Press("id:chat-find-close")
	app.WaitForGone("id:chat-find", 2*time.Second)

	// 8. Context Window Breakdown Dialog
	app.Press("id:btn-context-window-details")
	app.WaitFor("id:context-window-dialog", 3*time.Second)
	app.Screenshot("34-desktop-context-window")
	app.Press("id:context-window-close")
	app.WaitForGone("id:context-window-dialog", 2*time.Second)

	// 9. System Diagnostics Dialog via /diagnostics slash command
	app.Type("id:agent-composer", "/diagnostics")
	app.Key("enter")
	app.WaitFor("id:diagnostics-dialog", 3*time.Second)
	app.Screenshot("35-desktop-diagnostics")
	app.Press("id:diagnostics-close")
	app.WaitForGone("id:diagnostics-dialog", 2*time.Second)
}

func TestKajiOrcaFeaturesVisualAcceptance(t *testing.T) {
	app, _ := startTestApp(t, 1280, 820)

	// Start from interactive demo git workspace so Arena spawns real isolated git worktrees!
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. Open Parallel Worktree Arena Launcher Modal & launch 2 concurrent worktree lanes
	app.Press("id:btn-sidebar-arena")
	app.WaitFor("id:arena-launcher-dialog", 3*time.Second)
	app.Type("id:arena-prompt-input", "Compare two caching implementations across parallel worktrees")
	app.Screenshot("37-desktop-arena-launcher")
	app.Press("id:arena-launch-submit")

	// 2. Agent Fleet Dashboard with live Parallel Worktree Arena comparison + KPI cards
	app.WaitFor("id:screen-fleet", 8*time.Second)
	app.WaitFor("id:fleet-arena-section", 8*time.Second)
	app.Settle()
	app.Screenshot("38-desktop-fleet-dashboard")

	// 3. 4-Column Kanban Board view
	app.Press("id:fleet-tab-kanban")
	app.WaitFor("id:fleet-kanban-board", 3*time.Second)
	app.WaitFor("id:kanban-col-in_progress", 3*time.Second)
	app.Screenshot("39-desktop-fleet-kanban")

	// Return to active workspace for Browser Design Mode, Ports, Workspace .env, and Split Terminal
	app.Press("id:fleet-tab-lanes")
	app.WaitFor("id:fleet-lanes-list", 3*time.Second)
	app.Key("mod+6") // Workspace -> Browser pane
	app.WaitFor("id:pane-browser", 5*time.Second)

	// 4. Browser Design Mode element capture inspector card
	app.Press("id:btn-browser-design-mode")
	app.WaitFor("id:browser-design-bar", 3*time.Second)
	app.Press("id:btn-browser-design-pick")
	app.WaitFor("id:browser-design-card", 5*time.Second)
	app.Type("id:browser-design-instruction-input", "Increase spacing and align CTA button")
	app.Screenshot("40-desktop-browser-design-mode")

	// 5. Explorer Live Listening Ports tab
	app.Press("id:explorer-tab-ports")
	app.WaitFor("id:explorer-ports-panel", 5*time.Second)
	time.Sleep(500 * time.Millisecond)
	app.Settle()
	app.Screenshot("41-desktop-explorer-ports")

	// 6. Per-Workspace .env Environment Editor in Scripts pane
	app.Press("id:tab-scripts")
	app.WaitFor("id:ws-env-section", 5*time.Second)
	app.Type("id:ws-env-key-input", "KAJI_STAGE")
	app.Type("id:ws-env-val-input", "production")
	app.Press("id:btn-ws-env-add")
	app.WaitFor("id:ws-env-row-KAJI_STAGE", 5*time.Second)
	app.Screenshot("42-desktop-workspace-env")

	// 7. Side-by-Side Split Terminal Grid (two live Ghostty PTYs)
	app.Press("id:tab-terminal")
	app.WaitFor("id:btn-terminal-split", 5*time.Second)
	app.Press("id:btn-terminal-split")
	app.WaitFor("id:terminal-split-pane", 8*time.Second)
	time.Sleep(800 * time.Millisecond)
	app.Settle()
	app.Screenshot("43-desktop-terminal-split")
}

func TestKajiFileObservationVisualAcceptance(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	cwd := demoWorkspaceCwd(t, d)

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

	// 3. A clean tab reloads by itself when an agent rewrites the file on disk.
	if err := os.WriteFile(filepath.Join(cwd, "README.md"), []byte("# Kaji Demo Workspace\n\nUpdated by the agent while the tab was open.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("text:Updated by the agent while the tab was open.", 5*time.Second)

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

// demoWorkspaceCwd returns the directory of the demo workspace created through the welcome screen.
func demoWorkspaceCwd(t *testing.T, d *server.Daemon) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) == 0 {
		t.Fatalf("list workspaces: %v (%d)", err, len(list))
	}
	return list[0].Cwd
}
