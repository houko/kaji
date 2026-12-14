//go:build !js

package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/browserauto"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/browsertools"
	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
)

func TestMain(m *testing.M) {
	// Test daemons list providers, which would start catalog probes of every coding agent CLI installed on this machine (`opencode serve`, `codex app-server`, ...). Tests that need discovery run it explicitly.
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	// Metadata generation (workspace and agent naming, diff file order, commit drafts) would otherwise pick a coding agent CLI installed on this machine in Automatic mode. Tests that exercise it configure a fake provider as a Manual list.
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	nsgotest.Main(m)
}

func startTestApp(t *testing.T, w, h core.Points, opts ...nsgotest.Option) (*nsgotest.App, *server.Daemon) {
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
			SkipFirstRun:   true,
		})
	}, append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil)}, opts...)...)
	return app, d
}

// expireToasts moves the app clock past a toast's lifetime, so toasts stop covering the bottom-right corner where buttons such as a dialog's Save sit. Under -target the clock moves only as the test moves it, so a toast never times out by itself there and a press under it lands on the toast.
func expireToasts(app *nsgotest.App) {
	app.Advance(6 * time.Second)
}

// englishStorage starts the app with entries in its storage and English as its language, so tests read the same words headless and under -target. Kaji forces its locale from kaji.language and follows the system's only while that is unset, which under -target macos is the build machine's. Storage replaces the whole store, so a test that seeds other entries passes them here.
func englishStorage(entries map[string]string) nsgotest.Option {
	seed := map[string]string{"kaji.language": `{"version":0,"value":"en"}`}
	maps.Copy(seed, entries)
	return nsgotest.Storage(seed)
}

func TestKajiDesktopFullWorkflow(t *testing.T) {
	app, _ := startTestApp(t, 1280, 820)

	// 1. Welcome screen renders before any workspace is created.
	app.WaitFor("id:home-surface", 3*time.Second)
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
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer", 5*time.Second)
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

	showToolPane(app, "browser")
	app.WaitFor("id:pane-browser", 3*time.Second)
	app.Press("id:browser-devtools-toggle")
	app.WaitFor("id:browser-devtools-drawer", 3*time.Second)
	app.Screenshot("32-desktop-browser-devtools")

	showToolPane(app, "scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)

	showToolPane(app, "terminal")
	app.WaitFor("id:pane-terminal", 3*time.Second)
	app.WaitFor("id:btn-kill-terminal", 5*time.Second)
	app.Settle()
	if ship, segs := app.Find("id:ship-primary").WindowFrame(), app.Find("id:ws-pane-segments").WindowFrame(); ship.Origin.X+ship.Size.Width > segs.Origin.X+1 {
		t.Fatalf("workspace header primary action %+v overlaps pane segments %+v when 4 tool tabs are open", ship, segs)
	}
	app.Screenshot("07-desktop-terminal")

	// 6. Toggle split pane side-by-side (Chat + real Diff!).
	app.Press("id:tab-chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	toggleReviewSplit(app)
	app.WaitFor("id:split-pane-host", 3*time.Second)
	app.Settle()
	if chip, mic := app.Find("id:composer-config-face").WindowFrame(), app.Find("id:composer-mic").WindowFrame(); chip.Origin.X+chip.Size.Width > mic.Origin.X+1 {
		t.Fatalf("composer config chip %+v overlaps microphone control %+v in split pane", chip, mic)
	}
	app.Screenshot("08-desktop-split-pane")
	toggleReviewSplit(app)
	app.WaitForGone("id:split-pane-host", 2*time.Second)

	// 7. Open Command Center via shortcut and navigate to Settings.
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Screenshot("09-desktop-command-center")
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 2*time.Second)

	// 8. Visit Projects, Automations' Schedules, the Import Session dialog, Plugins, and Settings.
	openFromMore(app, "nav-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)

	openAutomationsTab(app, "schedules")
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Nightly audit")
	app.Type("id:sched-prompt", "Check dependencies")
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Nightly audit", 3*time.Second)

	resumeSessionFromPalette(app)
	app.Press("id:import-session-close")
	app.WaitForGone("id:import-session-dialog", 3*time.Second)

	openSettingsSection(app, "plugins")

	selectSettingsSection(app, "providers")
	app.WaitFor("id:provider-row-claude", 3*time.Second)
	selectSettingsSection(app, "hosts")
	app.WaitFor("id:settings-relay-switch", 3*time.Second)
	app.Screenshot("10-desktop-settings")

	// 9. Open Pair Device QR modal.
	openFromMore(app, "nav-more-pair")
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
	chooseNewWorkspaceProvider(app, "Kaji Demo Agent")
	app.Type("id:new-ws-prompt", "Run shell verification with permission")
	app.Press("id:new-ws-submit")

	// Wait for permission prompt card and click Allow once. The demo agent's turn reaches it, and finishes, slower on a loaded machine.
	app.WaitFor("id:perm-allow-once", 15*time.Second)
	app.Settle()
	app.Screenshot("12-desktop-permission-prompt")
	app.Press("id:perm-allow-once")
	app.WaitForGone("id:permission-card", 15*time.Second)
	app.WaitFor("text:Analysis for", 20*time.Second)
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
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(390, 844))

	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Settle()
	if chip, mic := app.Find("id:composer-config-face").WindowFrame(), app.Find("id:composer-mic").WindowFrame(); chip.Origin.X+chip.Size.Width > mic.Origin.X+1 {
		t.Fatalf("composer config chip %+v overlaps microphone control %+v on mobile", chip, mic)
	}
	if plus, findBtn := app.Find("id:btn-new-agent").WindowFrame(), app.Find("id:btn-chat-find").WindowFrame(); plus.Size.Width < 20 || plus.Origin.X+plus.Size.Width > findBtn.Origin.X+1 {
		t.Fatalf("new agent button %+v clipped or overlaps find button %+v on mobile", plus, findBtn)
	}
	app.Screenshot("13-mobile-chat")

	// Verify mobile bottom-sheet Explorer opens cleanly: Files in the header's ⋯.
	app.Press("id:ws-mobile-more")
	app.Press("id:ws-mobile-files")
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
			SkipFirstRun:      true,
		})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Screenshot("15-desktop-dark-welcome")
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	toggleReviewSplit(app)
	app.WaitFor("id:split-pane-host", 3*time.Second)
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer", 5*time.Second)
	app.Screenshot("16-desktop-dark-chat-diff-split")

	// Also verify live interactive Ghostty terminal in dark mode with real shell command output.
	toggleReviewSplit(app)
	showToolPane(app, "terminal")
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
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. Global Chat Search dialog, from the chat header's ⋯
	app.Press("id:chat-more")
	app.Press("id:chat-more-search")
	app.WaitFor("id:chat-search-dialog", 3*time.Second)
	app.Type("id:chat-search-input", "Analysis")
	time.Sleep(400 * time.Millisecond)
	app.Settle()
	app.Screenshot("18-desktop-chat-search")
	app.Press("id:chat-search-close")
	app.WaitForGone("id:chat-search-dialog", 2*time.Second)

	// 2. Workspace Label Manager dialog
	app.Press("id:sidebar-options")
	app.Press("id:sidebar-labels")
	app.Press("id:sidebar-manage-labels")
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

	showToolPane(app, "browser")
	app.WaitFor("id:browser-new-tab-btn", 3*time.Second)
	app.Press("id:browser-new-tab-btn")
	app.WaitFor("id:browser-tab-2", 3*time.Second)

	// 4. Usage dialog
	openUsage(app)
	app.WaitFor("id:usage-card-claude", 5*time.Second)
	app.Screenshot("21-desktop-usage-dashboard")
	app.Key("escape")
	app.WaitForGone("id:usage-modal", 3*time.Second)

	// 5. Workflows Studio screen (create Gate Sample, run it, see Approval Gate, click Approve!)
	openAutomationsTab(app, "workflows")
	app.Press("id:workflow-gate-sample-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	app.WaitFor("text:3 steps", 5*time.Second)
	app.Screenshot("22-desktop-workflows-studio")

	// 6. Plugins Catalog (18 official builtin plugins, no Copilot) + inline Plugin Settings
	openSettingsSection(app, "plugins")
	app.WaitFor("id:plugin-settings-cloudflared-tunnel", 5*time.Second)
	app.Press("id:plugin-settings-cloudflared-tunnel")
	app.WaitFor("id:plugin-settings-binary-input", 3*time.Second)
	app.Screenshot("23-desktop-plugins-catalog")

	// 7. Settings -> Profiles & Skills + Tunnels & Hub (add connected host!)
	app.Press("id:settings-nav-general")
	app.WaitFor("id:settings-check-updates", 3*time.Second)
	selectSettingsSection(app, "profiles")
	app.WaitFor("text:Architect", 3*time.Second)
	app.Screenshot("24-desktop-settings-profiles")

	selectSettingsSection(app, "tunnels")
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

	// 4. Realtime Voice Overlay with live 7-bar volume meter, a long press on the composer's microphone
	app.LongPress("id:composer-mic")
	app.WaitFor("id:realtime-voice-overlay", 3*time.Second)
	app.WaitFor("id:voice-volume-meter", 3*time.Second)
	app.Screenshot("29-desktop-realtime-voice-overlay")
	app.Press("id:voice-overlay-end")
	app.WaitForGone("id:realtime-voice-overlay", 2*time.Second)

	// 5. 3-Mode Git Checkpoint Rewind Modal
	app.Press("id:chat-more")
	app.Press("id:chat-more-rewind")
	app.WaitFor("id:rewind-modal-dialog", 3*time.Second)
	app.WaitFor("id:rewind-mode-both", 3*time.Second)
	app.Screenshot("30-desktop-rewind-modal")
	app.Press("id:rewind-confirm-btn")
	app.WaitForGone("id:rewind-modal-dialog", 3*time.Second)
	// The rewound prompt comes back to the composer; clear it for the slash command below.
	app.WaitUntil(5*time.Second, func() bool {
		return app.Find("id:agent-composer-input").Text == "Create an implementation plan"
	})
	app.Clear("id:agent-composer")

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

	// 8. Context Window Breakdown Dialog, from the chat header's context ring
	app.Press("id:context-meter")
	app.Press("id:context-meter-details")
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
	runPaletteCommand(app, "Arena…")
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
	app.Key("mod+alt+6") // Workspace -> Browser pane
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
	showToolPane(app, "scripts")
	app.WaitFor("id:ws-env-section", 5*time.Second)
	app.Type("id:ws-env-key-input", "KAJI_STAGE")
	app.Type("id:ws-env-val-input", "production")
	app.Press("id:btn-ws-env-add")
	app.WaitFor("id:ws-env-row-KAJI_STAGE", 5*time.Second)
	app.Screenshot("42-desktop-workspace-env")

	// 7. Side-by-Side Split Terminal Grid (two live Ghostty PTYs)
	showToolPane(app, "terminal")
	app.WaitFor("id:btn-terminal-split", 5*time.Second)
	app.Press("id:btn-terminal-split")
	app.WaitFor("id:terminal-split-pane", 8*time.Second)
	time.Sleep(800 * time.Millisecond)
	app.Settle()
	app.Screenshot("43-desktop-terminal-split")
}

func TestKajiDaemonSecurityVisual(t *testing.T) {
	app, _ := startTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	selectSettingsSection(app, "hosts")
	app.WaitFor("id:settings-relay-switch", 3*time.Second)
	app.WaitFor("id:settings-nav-access", 3*time.Second)
	app.Screenshot("daemon-security/after-settings-hosts")

	// Access: live sessions, paired devices, and a scoped single-use invitation.
	selectSettingsSection(app, "access")
	app.WaitFor("id:access-clients", 3*time.Second)
	app.WaitFor("id:access-client-current", 3*time.Second)
	app.Press("id:access-preset-viewer")
	app.Press("id:access-create-invite")
	app.WaitFor("id:access-invite-link", 3*time.Second)
	app.WaitFor("id:access-pending", 3*time.Second)
	app.Screenshot("daemon-security/after-settings-access")
}

func TestKajiNewWorkspaceCreationProgress(t *testing.T) {
	app, d := startTestApp(t, 1200, 800)

	// A demo git repo plus a worktree setup hook that takes a few seconds, so the in-flight creation is visible.
	repo, err := os.MkdirTemp("/tmp", "kaji-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	_ = os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n"), 0o644)
	for _, args := range [][]string{{"init", "-b", "main"}, {"add", "."}, {"-c", "user.name=Demo", "-c", "user.email=demo@example.com", "commit", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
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
	chooseNewWorkspaceProvider(app, "Kaji Demo Agent")
	app.Type("id:new-ws-prompt", "Summarize the demo files")
	app.Press("id:new-ws-submit")
	app.Screenshot("44-desktop-new-workspace-creating")

	// The keyed creation completes, closes the dialog, and selects the new workspace with its agent.
	app.WaitForGone("id:new-workspace-dialog", 15*time.Second)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	// The demo agent's turn runs after the 3 s setup hook, and both slow down on a loaded machine.
	app.WaitFor("text:Analysis for", 20*time.Second)
}

// seedLongConversation creates a demo workspace through the daemon RPC surface and runs turns prompts on its agent, so the conversation holds far more rows than one timeline page.
func seedLongConversation(t *testing.T, d *server.Daemon, turns int) protocol.CreateWorkspaceResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "long-session-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Long session demo\n"), 0o644)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:           dir,
		Title:         "Long session",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release review"},
		InitialPrompt: "Follow-up 01",
	})
	if err != nil || res.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Agent.ID, 20000); err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= turns; i++ {
		if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: res.Agent.ID, Text: fmt.Sprintf("Follow-up %02d", i)}); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Agent.ID, 20000); err != nil {
			t.Fatal(err)
		}
	}
	return res
}

func TestKajiTimelineHistoryWindow(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	res := seedLongConversation(t, d, 40)

	// Opening a long conversation shows its latest whole turns, with older history one press away.
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:agent-conversation", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:Follow-up 40") })
	app.WaitFor("id:timeline-load-older", 5*time.Second)
	if app.Exists("text:Follow-up 01") {
		t.Fatal("the first turn should not load until older history is requested")
	}
	time.Sleep(500 * time.Millisecond)
	app.Settle()
	app.Screenshot("timeline-open-long-conversation")

	// Export copies the whole conversation, not only the turns the chat holds, and leaves the chat's window as it was.
	app.Press("id:chat-more")
	app.Press("id:chat-more-export")
	app.WaitUntil(10*time.Second, func() bool {
		return strings.Contains(app.Clipboard, "Follow-up 01") && strings.Contains(app.Clipboard, "Follow-up 40")
	})
	if app.Exists("text:Follow-up 01") {
		t.Fatal("exporting should not mount older history in the chat")
	}

	// Scrolling to the start of the transcript loads the older turns by itself.
	app.ScrollIntoView("id:timeline-load-older")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:Follow-up 33") })
	app.Settle()
	app.Screenshot("timeline-history-start")

	// The prompt outline jumps straight back to the first prompt.
	app.Press("id:chat-more")
	app.Press("id:chat-more-timeline")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:Follow-up 01") })
	app.Settle()
	app.Screenshot("timeline-prompt-outline")
	app.Press("id:timeline-prompt-1")
	app.WaitForGone("id:timeline-load-older", 5*time.Second)
	app.Settle()
	app.Screenshot("timeline-jumped-to-first-prompt")
}

// dialTestDaemon connects an SDK client to the test daemon, standing in for another device.
func dialTestDaemon(t *testing.T, d *server.Daemon) *client.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "attention-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func agentAttention(t *testing.T, cl *client.Client, agentID string) protocol.AgentSnapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := cl.GetAgent(ctx, agentID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// readWorkspaceFinish lets the workspace's agents finish, marks their finish read and waits until its sidebar row no longer offers Mark as read, so a row press that follows restores the workspace's layout instead of opening the agent (AppState.OpenAttention).
func readWorkspaceFinish(t *testing.T, app *nsgotest.App, cl *client.Client, wsID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	agents, err := cl.ListAgents(ctx, wsID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		if _, err := cl.WaitForFinish(ctx, a.ID, 10000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cl.ClearWorkspaceAttention(ctx, wsID); err != nil {
		t.Fatal(err)
	}
	revealRow(app, wsID)
	app.RightClick("id:ws-row-" + wsID)
	app.WaitFor("id:ws-menu-rename-"+wsID, 3*time.Second)
	app.Press("id:ws-menu-more-" + wsID)
	app.WaitFor("id:ws-menu-regenerate-title-"+wsID, 3*time.Second)
	app.WaitForGone("id:ws-mark-read-"+wsID, 3*time.Second)
	// Escape closes More, then the menu.
	app.Key("escape")
	app.WaitForGone("id:ws-menu-regenerate-title-"+wsID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-rename-"+wsID, 3*time.Second)
}

func TestKajiAttentionVisualAcceptance(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", 5*time.Second)

	cl := dialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wss, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(wss) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	wsID := wss[0].ID
	agents, err := cl.ListAgents(ctx, wsID, false)
	if err != nil || len(agents) == 0 {
		t.Fatalf("list agents: %v", err)
	}
	agentID := agents[0].ID

	// The demo agent finished while it was on screen, so its finish stays unread until the user marks it read or comes back to it.
	app.WaitUntil(5*time.Second, func() bool { return agentAttention(t, cl, agentID).AttentionRequired })

	// Show a demo file rather than the chat, whose tool output names the host's temp directory.
	app.WaitFor("id:explorer-file-README.md", 3*time.Second)
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:pane-editor", 3*time.Second)
	app.Screenshot("attention-01-sidebar")

	app.RightClick("id:ws-row-" + wsID)
	app.Press("id:ws-menu-more-" + wsID)
	app.WaitFor("id:ws-mark-read-"+wsID, 3*time.Second)
	app.Screenshot("attention-02-context-menu")
	app.Press("id:ws-mark-read-" + wsID)
	app.WaitUntil(5*time.Second, func() bool { return !agentAttention(t, cl, agentID).AttentionRequired })

	app.RightClick("id:ws-row-" + wsID)
	app.Press("id:ws-menu-more-" + wsID)
	app.WaitFor("id:ws-mark-unread-"+wsID, 3*time.Second)
	app.Screenshot("attention-04-context-menu-read")
	app.Press("id:ws-mark-unread-" + wsID)
	app.WaitUntil(5*time.Second, func() bool {
		a := agentAttention(t, cl, agentID)
		return a.AttentionRequired && a.AttentionReason == protocol.AttentionFinished
	})

	// Coming back to the agent reads it again.
	app.Press("id:tab-chat")
	app.WaitUntil(5*time.Second, func() bool { return !agentAttention(t, cl, agentID).AttentionRequired })
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:pane-editor", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-notifications")
	app.WaitFor("id:settings-notify-enabled", 3*time.Second)
	app.Screenshot("attention-03-settings")
}

// TestKajiAttentionNotificationRouting checks that the daemon picks this app to notify when another agent finishes while the user works elsewhere, that the preference gates it, and that pressing the notification opens the agent.
func TestKajiAttentionNotificationRouting(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)
	// The test grants notifications itself, so under -target the model answers the request and shows the notification instead of the system prompt, which nobody answers on an unattended machine.
	app.NotificationAnswer = core.NotificationsGranted
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.WaitFor("id:explorer-file-README.md", 3*time.Second)
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:pane-editor", 3*time.Second)

	// Finished agents notify only once the user opts in, as in Paseo.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-notifications")
	app.Press("id:settings-notify-agent-finished")

	cl := dialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wss, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(wss) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	// Back to the first workspace's editor: the user is present but not looking at the new agent. With its finish read, the row restores the editor instead of landing on the agent.
	readWorkspaceFinish(t, app, cl, wss[0].ID)
	app.Press("id:ws-row-" + wss[0].ID)
	app.WaitFor("id:pane-editor", 3*time.Second)

	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:           t.TempDir(),
		Title:         "Second demo",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo"},
		InitialPrompt: "Review the attention flow",
	})
	if err != nil || res.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	noteID := "agent:" + res.Agent.ID
	app.WaitUntil(8*time.Second, func() bool {
		for _, n := range app.Notifications {
			if n.ID == noteID {
				return true
			}
		}
		return false
	})

	app.PressNotification(noteID)
	app.WaitUntil(3*time.Second, func() bool { return len(app.Query("text:Review the attention flow")) > 0 })
	// Opening the agent from the notification reads its finish.
	app.WaitUntil(5*time.Second, func() bool { return !agentAttention(t, cl, res.Agent.ID).AttentionRequired })
}

func TestKajiAgentToolsSettingsVisual(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	selectSettingsSection(app, "agent-tools")
	app.WaitFor("id:settings-kaji-tools-switch", 3*time.Second)
	app.WaitFor("id:settings-tool-group-orchestration", 3*time.Second)

	// The group switches stay disabled until the daemon's config, which turns Kaji tools on, has loaded.
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:settings-tool-group-browser") })

	// Turning a group off shows at once and persists it in the daemon config.
	app.Press("id:settings-tool-group-browser")
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:settings-tool-group-browser").Props.Checked })
	app.WaitUntil(5*time.Second, func() bool { return !d.Config().KajiToolGroupEnabled(protocol.KajiToolGroupBrowser) })
	app.Settle()
	app.Screenshot("agent-mcp-orchestration/settings-host")

	// Turning Kaji tools off persists too; the group switches stay visible but disabled.
	app.Press("id:settings-kaji-tools-switch")
	app.WaitUntil(5*time.Second, func() bool { return !d.Config().InjectKajiTools })
	app.WaitUntil(5*time.Second, func() bool { return !app.Enabled("id:settings-tool-group-orchestration") })
	if d.Config().KajiToolGroupEnabled(protocol.KajiToolGroupBrowser) {
		t.Fatal("turning Kaji tools off turned the browser tool group back on")
	}
}

func TestKajiRewindRestoresPrompt(t *testing.T) {
	app, _ := startTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// Rewinding the conversation at the last prompt removes that prompt and hands it back to the composer.
	app.Press("id:chat-more")
	app.Press("id:chat-more-rewind")
	app.WaitFor("id:rewind-modal-dialog", 3*time.Second)
	app.Press("id:rewind-mode-conversation")
	app.Press("id:rewind-confirm-btn")
	app.WaitForGone("id:rewind-modal-dialog", 3*time.Second)
	app.WaitForGone("text:Analysis for", 5*time.Second)
	const prompt = "Inspect the demo workspace and summarize the files."
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:agent-composer-input").Text == prompt })
	app.Screenshot("38-desktop-rewind-restores-prompt")
}

func TestKajiProviderCatalogVisualAcceptance(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	// Keep the host's own skills and provider settings out of the screenshots.
	t.Setenv("HOME", t.TempDir())
	app, _ := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// The agent configuration's mode and thinking submenus come from the provider snapshot.
	app.Press("id:composer-config")
	app.Press("id:composer-mode")
	app.WaitFor("id:composer-mode-plan", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-catalog/composer-mode")
	app.Press("id:composer-mode-plan")
	app.WaitForGone("id:composer-mode-plan", 2*time.Second)
	app.WaitFor("id:composer-config-face >> text:/Plan/", 3*time.Second)
	app.Press("id:composer-config")
	app.Press("id:composer-thinking")
	app.WaitFor("id:composer-thinking-high", 3*time.Second)
	app.Press("id:composer-thinking-high")
	app.WaitForGone("id:composer-thinking-high", 2*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	selectSettingsSection(app, "providers")
	app.WaitFor("id:provider-row-claude", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-catalog/settings-providers")

	// Provider detail: diagnostics, model curation and enablement.
	app.Press("id:provider-detail-demo")
	app.WaitFor("id:provider-detail-dialog", 3*time.Second)
	app.Press("id:provider-diagnostic-btn")
	app.WaitFor("id:provider-diagnostic-output", 5*time.Second)
	app.WaitFor("id:provider-model-kaji-fast", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-catalog/provider-detail")
	app.Press("id:provider-enabled-switch")
	app.WaitFor("id:provider-disabled-demo", 5*time.Second)
	app.Press("id:provider-enabled-switch")
	app.WaitForGone("id:provider-disabled-demo", 5*time.Second)
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)

	// ACP preset catalog: add Qwen Code as an `extends: acp` provider.
	app.Press("id:acp-catalog-open")
	app.WaitFor("id:acp-catalog-dialog", 3*time.Second)
	app.WaitFor("id:acp-catalog-add-qwen-code", 5*time.Second)
	app.Type("id:acp-catalog-filter", "qwen")
	app.Settle()
	app.Screenshot("provider-catalog/acp-catalog")
	app.Press("id:acp-catalog-add-qwen-code")
	app.WaitFor("id:provider-row-qwen-code", 5*time.Second)
	app.Press("id:acp-catalog-close")
	app.WaitForGone("id:acp-catalog-dialog", 3*time.Second)

	// Profile editor: edit an existing profile with every field.
	selectSettingsSection(app, "profiles")
	app.WaitFor("text:Architect", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-catalog/settings-profiles")
	app.Press("id:profile-save")
	app.WaitFor("id:profile-form-error", 3*time.Second)
	app.Type("id:profile-name-input", "Reviewer")
	app.Type("id:profile-description-input", "Reviews diffs")
	app.Type("id:profile-mcp-input", `{"docs": {"type": "http", "url": "https://example.com/mcp"}}`)
	app.Settle()
	app.Screenshot("provider-catalog/profile-editor")
	app.Press("id:profile-save")
	app.WaitFor("text:Reviews diffs", 5*time.Second)
}

// A provider snapshot refresh (RefreshAll after a workspace is created, a catalog refresh) that lands while a composer submenu is open must not close it: the submenus are keyed by render order, so rebuilding one on an unchanged snapshot dropped the open submenu and the user's click with it.
func TestKajiComposerSubmenuSurvivesProviderRefresh(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", t.TempDir())
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	resetProviders := func() {
		app.Post(func() { st.Providers.Set(slices.Clone(st.Providers.GetUntracked())) })
		app.Settle()
	}
	for _, sub := range []struct{ trigger, item string }{
		{"id:composer-model", "id:composer-model-kaji-fast"},
		{"id:composer-mode", "id:composer-mode-plan"},
		{"id:composer-thinking", "id:composer-thinking-high"},
	} {
		app.Press("id:composer-config")
		app.Press(sub.trigger)
		app.WaitFor(sub.item, 3*time.Second)
		resetProviders()
		if !app.Exists(sub.item) {
			t.Fatalf("%s closed when the provider snapshot was refreshed", sub.trigger)
		}
		app.Press(sub.item)
		app.WaitForGone(sub.item, 2*time.Second)
	}
}

func TestKajiBackgroundWorkAndSubagentTracks(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil))

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// The demo agent delegates a survey to a subagent and leaves a watcher running in the background. The prompt goes through the daemon so the flow also runs on targets without keyboard focus.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	agents, lerr := cl.ListAgents(ctx, "", false)
	if lerr != nil || len(agents) != 1 {
		t.Fatalf("demo agent: %v %+v", lerr, agents)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: agents[0].ID, Text: "Keep the test watcher running in the background"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, agents[0].ID, 10000); err != nil {
		t.Fatal(err)
	}
	parentID := agents[0].ID

	// 1. Pills above the composer: task progress, background work and subagents.
	app.WaitFor("id:composer-tray", 5*time.Second)
	app.WaitFor("id:track-pill-tasks", 3*time.Second)
	app.WaitFor("id:track-pill-background", 3*time.Second)
	app.WaitFor("id:track-pill-subagents", 3*time.Second)
	app.Settle()
	app.Screenshot("after-chat-tracks")

	// 2. The task list pill expands to the latest todo list.
	app.Press("id:track-pill-tasks")
	app.WaitFor("id:track-panel-tasks", 3*time.Second)
	app.WaitFor("id:track-panel-tasks >> text:Draft solution and verify checks", 3*time.Second)
	app.Screenshot("after-tasks-panel")

	// 3. Background work lists the watcher with its command and stops it.
	app.Press("id:track-pill-background")
	app.WaitFor("id:background-work-item-demo-watch", 3*time.Second)
	app.WaitFor("text:go test ./... -run Watch -count=1", 3*time.Second)
	app.Screenshot("after-background-panel")
	app.Press("id:background-work-stop-demo-watch")
	app.WaitForGone("id:track-pill-background", 5*time.Second)

	// 4. Subagents: a Kaji child agent next to the provider subagent the demo delegated to.
	child, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: agents[0].WorkspaceID, Cwd: agents[0].Cwd, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parentID, Title: "Write release notes"}})
	if err != nil {
		t.Fatal(err)
	}
	subs, err := cl.ListProviderSubagents(ctx, parentID, false)
	if err != nil || len(subs.Subagents) != 1 {
		t.Fatalf("provider subagents: %v %+v", err, subs)
	}
	subID := subs.Subagents[0].ID
	app.Press("id:track-pill-subagents")
	app.WaitFor("id:track-panel-subagents", 3*time.Second)
	app.WaitFor("id:subagent-row-"+child.ID, 3*time.Second)
	app.WaitFor("id:provider-subagent-row-"+subID, 3*time.Second)
	app.WaitFor("id:subagents-archive-finished", 3*time.Second)
	app.Settle()
	app.Screenshot("after-subagents-panel")

	// 5. The provider subagent opens its own transcript.
	app.Press("id:provider-subagent-open-" + subID)
	app.WaitFor("id:subagent-transcript-dialog", 3*time.Second)
	app.WaitFor("id:subagent-transcript", 5*time.Second)
	app.WaitFor("text:Listing top-level files before reading any of them.", 3*time.Second)
	app.Settle()
	app.Screenshot("after-subagent-transcript")
	app.Press("id:subagent-transcript-close")
	app.WaitForGone("id:subagent-transcript-dialog", 3*time.Second)

	// 6. Archive finished clears the idle child and the completed provider subagent.
	app.Press("id:subagents-archive-finished")
	app.WaitForGone("id:track-pill-subagents", 5*time.Second)
	if snap, err := cl.GetAgent(ctx, child.ID); err != nil || !snap.Archived {
		t.Fatalf("child not archived: %v %+v", err, snap)
	}

	// 7. A child agent shows its parent and detaches into a standalone agent.
	other, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: agents[0].WorkspaceID, Cwd: agents[0].Cwd, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parentID, Title: "Audit dependencies"}})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:track-pill-subagents", 5*time.Second)
	app.Press("id:track-pill-subagents")
	app.WaitFor("id:subagent-row-"+other.ID, 3*time.Second)
	app.Press("id:subagent-detach-" + other.ID)
	app.WaitFor("id:subagent-detach-dialog", 3*time.Second)
	app.Screenshot("after-detach-confirm")
	app.Press("id:subagent-detach-confirm")
	app.WaitForGone("id:subagent-detach-dialog", 3*time.Second)
	for deadline := time.Now().Add(5 * time.Second); ; {
		snap, err := cl.GetAgent(ctx, other.ID)
		if err == nil && snap.ParentAgentID == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("child not detached: %v %+v", err, snap)
		}
		time.Sleep(100 * time.Millisecond)
	}

	// 8. Opened on its own, a child links back to its parent and can detach from there.
	third, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{WorkspaceID: agents[0].WorkspaceID, Cwd: agents[0].Cwd, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parentID, Title: "Triage flaky tests"}})
	if err != nil {
		t.Fatal(err)
	}
	// Detaching opened the detached agent; return to the parent first.
	app.Press("id:agent-tab-" + parentID)
	app.WaitFor("id:track-pill-subagents", 5*time.Second)
	app.Press("id:track-pill-subagents")
	app.Press("id:subagent-open-" + third.ID)
	app.WaitFor("id:subagent-parent-callout", 3*time.Second)
	app.Settle()
	app.Screenshot("after-parent-callout")
	app.Press("id:subagent-parent-detach")
	app.WaitFor("id:subagent-parent-detach-confirm", 3*time.Second)
	app.Press("id:subagent-parent-detach-confirm")
	app.WaitForGone("id:subagent-parent-callout", 5*time.Second)
	if snap, err := cl.GetAgent(ctx, third.ID); err != nil || snap.ParentAgentID != "" {
		t.Fatalf("child not detached from the callout: %v %+v", err, snap)
	}
}

func TestKajiGitCheckoutOpsVisualAcceptance(t *testing.T) {
	app, _ := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// Git pane: base branch picker and merge menu beside the branch switcher.
	app.Press("id:tab-git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:git-commit-graph", 5*time.Second)
	app.WaitFor("id:git-base-branch-select", 3*time.Second)
	app.Settle()
	app.Screenshot("git-checkout-ops/git-pane")

	// Rename the demo branch through the merge menu once the checkout status has loaded.
	app.WaitFor(`id:git-branch-select >> text:"main"`, 5*time.Second)
	app.Press("id:git-merge-menu")
	app.WaitFor("id:git-rename-branch", 3*time.Second)
	app.Press("id:git-rename-branch")
	app.WaitFor("id:git-rename-branch-input", 3*time.Second)
	app.Clear("id:git-rename-branch-input")
	app.Type("id:git-rename-branch-input", "feat/demo-rename")
	app.Press("id:git-rename-branch-submit")
	app.WaitForGone("id:git-rename-branch-input", 3*time.Second)
	app.WaitFor(`id:git-branch-select >> text:"feat/demo-rename"`, 5*time.Second)

	// With a feature branch checked out, merging with the base branch becomes available.
	app.Press("id:git-merge-menu")
	app.WaitFor("id:git-merge-from-base", 3*time.Second)
	app.Settle()
	app.Screenshot("git-checkout-ops/git-merge-menu")
	app.Key("escape")
	app.WaitForGone("id:git-merge-from-base", 3*time.Second)

	// Choosing a commit opens its diff under the graph.
	app.Press("text:feat: extract greeting helper for demo")
	app.WaitFor("id:git-commit-diff", 5*time.Second)
	app.WaitFor("id:git-commit-diff-viewer", 5*time.Second)
	app.Settle()
	app.Screenshot("git-checkout-ops/git-commit-diff")
	app.Press("id:git-commit-diff-close")
	app.WaitForGone("id:git-commit-diff", 3*time.Second)

	// Diff pane: the all-changes mode and the ignore-whitespace toggle.
	app.Press("id:tab-diff")
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer", 5*time.Second)
	app.Press("id:diff-ignore-whitespace")
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer-ignore-whitespace", 5*time.Second)
	app.Settle()
	app.Screenshot("git-checkout-ops/diff-pane")
}

// fakeGitHubCLI installs a `gh` stand-in on PATH that answers the forge reads the daemon makes with demo pull request data, so PR surfaces render without network access. PR #57 is a fork's: its head repository is forkURL, a local bare repository.
func fakeGitHubCLI(t *testing.T, forkURL string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"pr view")
  cat <<'JSON'
{"number":42,"title":"Polish onboarding flow","body":"Tightens spacing on the welcome screen.","state":"OPEN","url":"https://github.com/acme/widgets/pull/42","isDraft":false,"headRefName":"feat/pr-demo","baseRefName":"main","mergeable":"MERGEABLE","author":{"login":"octo-dev"},"statusCheckRollup":[{"name":"build","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://github.com/acme/widgets/actions/runs/1"},{"name":"unit-tests","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"https://github.com/acme/widgets/actions/runs/2"},{"name":"lint","status":"IN_PROGRESS","conclusion":"","detailsUrl":"https://github.com/acme/widgets/actions/runs/3"}]}
JSON
  ;;
"pr list")
  cat <<'JSON'
[{"number":42,"title":"Polish onboarding flow","body":"","state":"OPEN","url":"https://github.com/acme/widgets/pull/42","isDraft":false,"headRefName":"feat/pr-demo","baseRefName":"main","author":{"login":"octo-dev"},"updatedAt":"2026-11-30T10:00:00Z","statusCheckRollup":[]},{"number":57,"title":"Add dark mode tokens","body":"","state":"OPEN","url":"https://github.com/acme/widgets/pull/57","isDraft":false,"headRefName":"dark-tokens","baseRefName":"main","author":{"login":"fork-contributor"},"updatedAt":"2026-11-29T08:00:00Z","statusCheckRollup":[]}]
JSON
  ;;
"repo view")
  echo '{"owner":{"login":"acme"},"name":"widgets"}'
  ;;
"api graphql")
  case "$*" in
  *isCrossRepository*)
    echo '{"data":{"repository":{"pullRequest":{"number":57,"baseRefName":"main","headRefName":"dark-tokens","isCrossRepository":true,"headRepositoryOwner":{"login":"fork-contributor"},"headRepository":{"sshUrl":"","url":"FORK_URL"}}}}}'
    ;;
  *)
    cat <<'JSON'
{"data":{"repository":{"pullRequest":{"number":42,"reviewDecision":"CHANGES_REQUESTED","comments":{"nodes":[{"id":"IC_1","url":"https://github.com/acme/widgets/pull/42#issuecomment-1","body":"Thanks! Could you add a screenshot of the new layout?","createdAt":"2026-11-30T11:00:00Z","author":{"login":"design-lead"}}]},"reviews":{"nodes":[{"id":"PRR_1","url":"https://github.com/acme/widgets/pull/42#pullrequestreview-1","body":"Spacing looks good, one nit on the button.","state":"CHANGES_REQUESTED","submittedAt":"2026-11-30T12:00:00Z","author":{"login":"reviewer-a"}}]},"reviewThreads":{"nodes":[{"id":"PRRT_1","isResolved":false,"isOutdated":false,"path":"internal/ui/welcome.go","line":48,"startLine":null,"comments":{"nodes":[{"id":"PRRC_1","url":"https://github.com/acme/widgets/pull/42#discussion_r1","body":"Use the theme spacing token instead of 18.","createdAt":"2026-11-30T12:00:00Z","author":{"login":"reviewer-a"},"pullRequestReview":{"id":"PRR_1"}},{"id":"PRRC_2","url":"https://github.com/acme/widgets/pull/42#discussion_r2","body":"Done in the next commit.","createdAt":"2026-11-30T12:30:00Z","author":{"login":"octo-dev"},"pullRequestReview":{"id":"PRR_2"}}]}}]}}}}}
JSON
    ;;
  esac
  ;;
*)
  echo "unsupported fake gh call: $*" >&2
  exit 1
  ;;
esac
`
	script = strings.ReplaceAll(script, "FORK_URL", forkURL)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func runGitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Kaji", "GIT_AUTHOR_EMAIL=kaji@example.com", "GIT_COMMITTER_NAME=Kaji", "GIT_COMMITTER_EMAIL=kaji@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
}

func TestKajiChangeRequestsVisualAcceptance(t *testing.T) {
	forkDir := filepath.Join(t.TempDir(), "fork-contributor", "widgets.git")
	fakeGitHubCLI(t, forkDir)
	app, d := startTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// Give the demo repository an origin that serves PR #57's head, as GitHub serves refs/pull/<n>/head.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) == 0 {
		t.Fatalf("list workspaces: %v %v", list, err)
	}
	demoDir := list[0].Cwd
	originDir := filepath.Join(t.TempDir(), "origin.git")
	runGitT(t, demoDir, "init", "--bare", "-b", "main", originDir)
	runGitT(t, demoDir, "init", "--bare", "-b", "main", forkDir)
	runGitT(t, demoDir, "remote", "add", "origin", originDir)
	runGitT(t, demoDir, "push", "origin", "main")
	runGitT(t, demoDir, "push", originDir, "main:refs/pull/57/head")
	runGitT(t, demoDir, "push", forkDir, "main:refs/heads/dark-tokens")

	// Move the demo checkout onto a feature branch so the daemon looks up its pull request.
	app.Press("id:tab-git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:git-new-branch-btn")
	app.Type("id:git-new-branch-input", "feat/pr-demo")
	app.Key("enter")
	app.WaitFor("text:Polish onboarding flow", 8*time.Second)
	app.Settle()
	app.Screenshot("44-desktop-git-pr-card")

	// Pull request activity: per-check rows, a review and a comment. The review's thread is in the Review pane's comment column, which the card's thread line opens.
	app.Press("id:btn-git-pr-activity")
	app.WaitFor("id:git-pr-checks", 3*time.Second)
	app.WaitFor("id:pr-entry-PRR_1", 5*time.Second)
	app.WaitFor("id:git-pr-threads-review", 5*time.Second)
	app.Settle()
	app.Screenshot("46-desktop-git-pr-activity")
	app.Press("id:btn-pr-check-attach-unit-tests")
	app.Press("id:btn-git-pr-activity")
	app.WaitForGone("id:git-pr-activity", 3*time.Second)
	app.Press("id:git-pr-threads-review")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:review-comment-PRRT_1", 5*time.Second)
	app.WaitFor("text:Use the theme spacing token instead of 18.", 3*time.Second)
	app.Press("id:tab-git")
	app.WaitFor("id:pane-git", 3*time.Second)

	app.Press("id:git-open-prs-btn")
	app.WaitFor("id:git-open-prs-drawer", 3*time.Second)
	app.WaitFor("text:#57 Add dark mode tokens", 5*time.Second)
	app.Settle()
	app.Screenshot("45-desktop-git-open-prs")

	// Checking out a fork's PR creates an untrusted worktree workspace with scripts blocked until allowed.
	app.Press("id:btn-pr-checkout-57")
	app.WaitFor("id:untrusted-workspace-banner", 20*time.Second)
	app.WaitFor("text:fork-contributor/widgets", 3*time.Second)
	app.Settle()
	app.Screenshot("47-desktop-untrusted-pr-workspace")
	app.Press("id:btn-trust-workspace")
	app.WaitForGone("id:untrusted-workspace-banner", 5*time.Second)

	// The attached check reaches the chat composer as a context chip.
	app.Press("id:tab-chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.WaitFor("text:unit-tests", 3*time.Second)
}

// fakeGlab answers the glab calls the forge layer makes with demo GitLab data, so the forge UI can be exercised without a real account.
const fakeGlab = `#!/bin/sh
case "$*" in
  "issue list"*) echo '[{"iid":4,"title":"Engine overheats on ascent","web_url":"https://gitlab.com/acme/rocket/-/issues/4","state":"opened","updated_at":"2026-11-03T00:00:00Z","author":{"username":"ada"}},{"iid":6,"title":"Telemetry drops packets","web_url":"https://gitlab.com/acme/rocket/-/issues/6","state":"opened","updated_at":"2026-11-01T00:00:00Z","author":{"username":"lin"}}]' ;;
  "mr list"*) echo '[{"iid":9,"title":"Cool the engine with regenerative channels","web_url":"https://gitlab.com/acme/rocket/-/merge_requests/9","state":"opened","source_branch":"cooling","target_branch":"main","updated_at":"2026-11-02T00:00:00Z","references":{"full":"acme/rocket!9"}}]' ;;
  "mr view 9"*) echo '{"iid":9,"title":"Cool the engine with regenerative channels","description":"Routes fuel through the nozzle walls.","web_url":"https://gitlab.com/acme/rocket/-/merge_requests/9","state":"opened","source_branch":"cooling","target_branch":"main","references":{"full":"acme/rocket!9"}}' ;;
  "issue view 4"*) echo '{"iid":4,"title":"Engine overheats on ascent","description":"Chamber temperature exceeds limits after 40 s.","web_url":"https://gitlab.com/acme/rocket/-/issues/4","state":"opened"}' ;;
  *) echo "unexpected glab call: $*" >&2; exit 1 ;;
esac
`

// useDemoGitLabForge puts a fake glab on PATH and gives every repository created by `git init` an origin on a demo gitlab.com project, through a git template directory whose config git copies into the new repository.
func useDemoGitLabForge(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "glab"), []byte(fakeGlab), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	tpl := t.TempDir()
	if err := os.WriteFile(filepath.Join(tpl, "config"), []byte("[remote \"origin\"]\n\turl = https://gitlab.com/acme/rocket.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_TEMPLATE_DIR", tpl)
	// Keep screenshots free of the machine's per-user temp path: the demo workspace is created under TMPDIR.
	demoRoot, err := os.MkdirTemp("/tmp", "kaji-forge-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(demoRoot) })
	t.Setenv("TMPDIR", demoRoot)
}

func TestKajiMultiForgeVisualAcceptance(t *testing.T) {
	useDemoGitLabForge(t)
	app, _ := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Settle()
	app.Screenshot("multi-forge-composer")

	// Pick an open merge request from the composer's "/" list. The composer loads the forge's items as it takes the focus, and a list asks for its rows once per query, so the query is typed again until they are in.
	const mr = "id:agent-composer-suggestions >> text:!9 Cool the engine with regenerative channels"
	app.Focus("id:agent-composer-input")
	app.WaitUntil(10*time.Second, func() bool {
		app.Clear("id:agent-composer")
		app.Type("id:agent-composer", "/9")
		return app.Exists(mr)
	})
	app.Screenshot("multi-forge-composer-picker")
	app.Press(mr)
	app.WaitFor("id:composer-forge-attachment-forge-change_request-9", 3*time.Second)

	// Pasting an issue URL of the same repository attaches the issue automatically.
	app.Type("id:agent-composer", "Fix https://gitlab.com/acme/rocket/-/issues/4 before release")
	app.WaitFor("id:composer-forge-attachment-forge-issue-4", 5*time.Second)
	app.Settle()
	app.Screenshot("multi-forge-composer-attached")

	app.Press("id:ws-header-more")
	app.Press("id:ws-more-tasks")
	app.Press("id:ws-more-tasks-github")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:git-issues-section", 3*time.Second)
	app.WaitFor("id:git-issues-section >> text:Engine overheats on ascent", 5*time.Second)
	app.Settle()
	app.Screenshot("multi-forge-git-issues")

	app.Press("id:git-open-prs-btn")
	app.WaitFor("id:git-open-prs-drawer", 3*time.Second)
	app.WaitFor("id:git-open-prs-drawer >> text:!9 Cool the engine with regenerative channels", 5*time.Second)
	app.Settle()
	app.Screenshot("multi-forge-git-prs")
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

func TestKajiTerminalDepthVisualAcceptance(t *testing.T) {
	// A zsh of its own: no user config, history or machine name in the terminal, and Kaji's shell integration restores this ZDOTDIR.
	zdotdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(zdotdir, ".zshrc"), []byte("PROMPT='%1~ %# '\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZDOTDIR", zdotdir)
	t.Setenv("SHELL", "/bin/zsh")
	app, d := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)

	// Terminal pane: tabs toolbar with the live shell.
	showToolPane(app, "terminal")
	app.WaitFor("id:btn-kill-terminal", 5*time.Second)
	app.WaitFor("label:Interactive Terminal", 5*time.Second)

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
	report := func(state string) {
		t.Helper()
		// Ctrl-U first drops what waits at the prompt, such as a dropped path.
		cmd := "\x15" + `curl -s -X POST -H 'Content-Type: application/json' -d "{\"terminalId\":\"$KAJI_TERMINAL_ID\",\"token\":\"$KAJI_ACTIVITY_TOKEN\",\"state\":\"` + state + `\"}" "$KAJI_TERMINAL_ACTIVITY_URL"; clear` + "\r"
		if err := cl.SendTerminalInput(ctx, tid, cmd); err != nil {
			t.Fatal(err)
		}
	}

	// An agent hook in the terminal reports a running turn: the tab shows the working dot.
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
		app.Type("id:terminal-rename-input", "Agent run")
		app.Press("id:terminal-rename-submit")
		app.DropFiles("id:terminal-viewport", "file:///tmp/demo%20dir/notes.md")
	} else {
		if _, err := cl.RenameTerminal(ctx, tid, "Agent run"); err != nil {
			t.Fatal(err)
		}
		if err := cl.SendTerminalInput(ctx, tid, "'/tmp/demo dir/notes.md' "); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitFor("text:Agent run", 3*time.Second)
	app.WaitUntil(5*time.Second, captureHas("'/tmp/demo dir/notes.md'"))

	// Find in the scrollback.
	app.Press("id:btn-terminal-find")
	app.WaitFor("id:terminal-find-input", 3*time.Second)
	app.Type("id:terminal-find-input", "kaji find")
	time.Sleep(600 * time.Millisecond)
	app.Settle()
	app.Screenshot("terminal-depth-01-terminal-pane")

	// The turn ends while the terminal is in view: its finished attention is cleared at once.
	app.Press("id:terminal-find-close")
	app.WaitForGone("id:terminal-find-bar", 3*time.Second)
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
	openNewWorkspaceDialog(app)
	app.WaitFor("id:new-ws-launch", 3*time.Second)
	app.Screenshot("terminal-depth-03-new-workspace")
}

// demoWorkspaceDirs returns demo workspace directories created at or after since (the temp dir keeps earlier runs' demos).
func demoWorkspaceDirs(t *testing.T, since time.Time) []string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "kaji-demo-*"))
	var out []string
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && fi.IsDir() && !fi.ModTime().Before(since) {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		t.Fatal("demo workspace directory not found")
	}
	return out
}

func TestKajiSchedulesAndScriptsVisual(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	started := time.Now().Add(-time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	kajiYAML := "scripts:\n  - id: web\n    type: service\n    command: python3 -m http.server $PORT --bind 127.0.0.1\n  - id: worker\n    type: service\n    command: sleep 600\n  - id: test\n    command: go test ./...\n"
	for _, dir := range demoWorkspaceDirs(t, started) {
		if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(kajiYAML), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	showToolPane(app, "scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)
	app.WaitFor("text:worker", 5*time.Second)
	app.Screenshot("scripts-pane")

	// A service probes healthy once its port accepts connections.
	app.Press("id:script-run-web")
	app.WaitFor("id:script-health-web", 5*time.Second)
	app.WaitFor("id:script-health-web >> text:/Healthy/", 20*time.Second)
	app.Press("id:script-run-worker")
	app.WaitFor("id:script-health-worker", 5*time.Second)
	app.Settle()
	app.Screenshot("scripts-pane-health")

	openAutomationsTab(app, "schedules")
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Nightly audit")
	app.Type("id:sched-timezone", "Asia/Tokyo")
	app.Type("id:sched-max-runs", "10")
	app.Type("id:sched-prompt", "Check dependencies and report outdated modules")
	app.Settle()
	app.Screenshot("schedule-form")
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Nightly audit", 3*time.Second)
	app.WaitFor("text:/0\\/10/", 3*time.Second)

	// Heartbeat: re-prompt the demo agent on a fixed interval.
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Agent check-in")
	app.Press("id:sched-target")
	app.Press("id:sched-target-1")
	app.WaitFor("id:sched-agent", 3*time.Second)
	app.Type("id:sched-prompt", "Reassess progress and continue")
	// Submitting without an agent must not fall back to a new-agent schedule.
	app.Press("id:sched-create-submit")
	app.WaitFor("text:/Choose the agent to send the prompt to/", 3*time.Second)
	app.Press("id:sched-agent")
	app.Press("id:sched-agent-0")
	app.Press("id:sched-cadence")
	app.Press("id:sched-cadence-8")
	app.WaitFor("id:sched-interval", 3*time.Second)
	app.WaitForGone("id:sched-isolation", 2*time.Second)
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Agent check-in", 3*time.Second)
	app.WaitFor("text:/30m/", 3*time.Second)
	app.Settle()
	app.Screenshot("schedules-list")

	// Edit the heartbeat's interval in place. Its row is found by ID: the list's order follows the daemon's last write to each schedule, and the nightly one can be written after the heartbeat.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	scheds, err := dialTestDaemon(t, d).ListSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	heartbeat := ""
	for _, sc := range scheds {
		if sc.Name == "Agent check-in" {
			heartbeat = sc.ID
		}
	}
	if heartbeat == "" {
		t.Fatalf("no Agent check-in schedule in %+v", scheds)
	}
	// "Agent check-in" above also matches the form's name field, so the card may not be listed yet.
	app.WaitFor("id:schedule-edit-"+heartbeat, 5*time.Second)
	app.Press("id:schedule-edit-" + heartbeat)
	app.WaitFor("id:sched-interval", 3*time.Second)
	app.Type("id:sched-name", " v2")
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Agent check-in v2", 3*time.Second)
}

func TestKajiDaemonLifecycleVisualAcceptance(t *testing.T) {
	app, _ := startTestApp(t, 1280, 1240)
	app.WaitFor("id:home-surface", 3*time.Second)

	// Settings > General: update checks and mode; Settings > Daemon: command-line tool and the daemon status/restart/logs/diagnostics rows.
	openSettingsSection(app, "general")
	app.WaitFor("id:settings-check-updates", 3*time.Second)
	app.WaitFor("id:settings-update-mode", 3*time.Second)
	selectSettingsSection(app, "daemon")
	app.WaitFor("id:settings-cli-row", 3*time.Second)
	app.WaitFor("id:settings-daemon-status", 3*time.Second)
	app.WaitFor("text:PID", 5*time.Second)
	app.WaitFor("id:settings-daemon-restart", 3*time.Second)
	app.WaitFor("id:settings-daemon-manage", 3*time.Second)
	app.Settle()
	app.Screenshot("daemon-lifecycle-settings-general")

	// The logs viewer tails the connected daemon's daemon.log.
	app.Press("id:settings-daemon-logs")
	app.WaitFor("id:daemon-logs-dialog", 3*time.Second)
	app.WaitFor("id:daemon-logs-text", 5*time.Second)
	app.WaitFor("text:daemon listening", 5*time.Second)
	app.Settle()
	app.Screenshot("daemon-lifecycle-logs")
	app.Press("id:daemon-logs-close")
	app.WaitForGone("id:daemon-logs-dialog", 3*time.Second)

	// Diagnostics opens from Settings and can copy the daemon's own report.
	app.Press("id:settings-open-diagnostics")
	app.WaitFor("id:diagnostics-dialog", 3*time.Second)
	app.WaitFor("id:btn-copy-daemon-diagnostics", 3*time.Second)
	app.Settle()
	app.Screenshot("daemon-lifecycle-diagnostics")
}

// startRemoteHost runs a second daemon with one demo workspace, standing in for another machine.
func startRemoteHost(t *testing.T, title string) *server.Daemon {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	dir := filepath.Join(t.TempDir(), title)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir, Name: title})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: dir, Title: title}); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestKajiConnectedHostsVisualAcceptance(t *testing.T) {
	t.Setenv("KAJI_DEVICE_NAME", "Studio Desktop")
	app, local := startTestApp(t, 1280, 820)
	remote := startRemoteHost(t, "billing-api")
	app.WaitFor("id:home-surface", 3*time.Second)

	// The add-host dialog offers pairing links and SSH.
	openFromMore(app, "nav-more-add-host")
	app.WaitFor("id:add-host-dialog", 3*time.Second)
	app.Press("id:add-host-method-ssh")
	app.WaitFor("id:add-host-ssh-target", 3*time.Second)
	app.Type("id:add-host-ssh-target", "dev@build-box")
	app.Type("id:add-host-ssh-daemon-password", "example-secret")
	app.Settle()
	app.Screenshot("connected-hosts/add-host-ssh")
	app.Press("id:add-host-ssh-daemon-password-toggle")
	app.Settle()
	if got := app.Find("id:add-host-ssh-daemon-password").Text; got != "example-secret" {
		t.Fatalf("revealed daemon password = %q, want the typed value kept across the toggle", got)
	}
	app.Screenshot("connected-hosts/add-host-ssh-password-shown")
	app.Press("id:add-host-ssh-daemon-password-toggle")
	app.Settle()
	app.Press("id:add-host-method-pairing")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Screenshot("connected-hosts/add-host")
	app.Key("escape")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)

	// A phone paired with the local daemon shows up as a connected device.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	phone := client.New(client.Options{URL: local.WSURL(), ClientType: protocol.ClientMobile, ClientName: "Pixel 9", Platform: "android"}, client.EventHandlers{})
	if err := phone.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer phone.Close()

	// Adding the second daemon switches to it; the local workspaces stay listed under other hosts; the host switcher's menu adds a host too.
	app.Press("id:btn-host-status")
	app.Press("id:host-menu-add-host")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-name", "Build Server")
	app.Type("id:add-host-url", remote.WSURL())
	app.Press("id:add-host-submit")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)
	app.WaitFor("text:billing-api", 10*time.Second)
	app.WaitFor("id:sidebar-other-hosts", 10*time.Second)

	// Opening a local workspace from the other-hosts list switches back to the local daemon, and the remote one keeps its host badge.
	localCli := client.New(client.Options{URL: local.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := localCli.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer localCli.Close()
	localWS, err := localCli.ListWorkspaces(ctx, false)
	if err != nil || len(localWS) == 0 {
		t.Fatalf("local workspaces: %v", err)
	}
	app.Press("id:host-ws-row-local-" + localWS[0].ID)
	app.WaitFor("id:ws-row-"+localWS[0].ID, 10*time.Second)
	app.WaitFor("id:workspace-surface", 10*time.Second)
	app.WaitFor("text:Build Server", 10*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	selectSettingsSection(app, "devices")
	app.WaitFor("text:Pixel 9", 10*time.Second)
	app.WaitFor("text:Studio Desktop", 5*time.Second)
	app.Settle()
	app.Screenshot("connected-hosts/settings-hosts")

	// Disconnecting the phone removes it from the list.
	phoneSessions, err := phone.ListConnectedClients(ctx, false, false)
	if err != nil || len(phoneSessions.Sessions) == 0 || !phoneSessions.Sessions[0].IsCurrentSession {
		t.Fatalf("phone session: %v", err)
	}
	app.Press("id:device-disconnect-" + phoneSessions.Sessions[0].SessionID)
	app.WaitForGone("text:Pixel 9", 5*time.Second)
}

func TestKajiBrowserToolsVisualAcceptance(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// Agent browser tools are off by default and switched on in General settings.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-general")
	app.Press("id:settings-control")
	app.WaitFor("id:settings-browser-tools-switch", 3*time.Second)
	app.Press("id:settings-browser-tools-switch")
	app.Settle()
	app.Screenshot("browser-tools-settings")

	app.Key("mod+alt+6")
	app.WaitFor("id:pane-browser", 5*time.Second)
	app.WaitFor("id:browser-tab-1", 3*time.Second)
	app.Press("id:browser-new-tab-btn")
	app.WaitFor("id:browser-tab-2", 3*time.Second)

	// An agent opens a background tab and sizes it like a phone through the daemon's browser tool broker.
	results := make(chan protocol.BrowserAutomationResponse, 2)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		opened := d.ExecuteBrowserTool(ctx, browsertools.ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: "http://127.0.0.1:5173"}})
		results <- opened
		if opened.OK {
			results <- d.ExecuteBrowserTool(ctx, browsertools.ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdResize, BrowserID: opened.Result.BrowserID, Width: 390, Height: 844}})
		}
	}()
	app.WaitFor("id:browser-tab-3", 10*time.Second)
	// The app answers each tool command on its UI goroutine, so the test keeps settling it while it waits: blocking here would leave the resize unanswered until the broker gives up on it.
	for answered := 0; answered < 2; {
		app.WaitUntil(20*time.Second, func() bool { return len(results) > 0 })
		if res := <-results; !res.OK {
			t.Fatalf("browser tool failed: %+v", res.Error)
		}
		answered++
	}
	app.Press("id:browser-tab-3")
	app.WaitFor("id:browser-viewport-reset", 3*time.Second)
	app.Settle()
	app.Screenshot("browser-tools-tabs")

	app.Press("id:browser-viewport-reset")
	app.WaitForGone("id:browser-viewport-reset", 3*time.Second)
}

const browserDemoPage = `<!doctype html><html><head><title>Demo</title></head><body>
<h1>Welcome</h1>
<label for="email">Email</label><input id="email" type="email">
<select id="plan" aria-label="Plan"><option value="free">Free</option><option value="pro">Pro</option></select>
<button id="go" onclick="console.log('clicked'); alert('Signing in'); document.getElementById('out').textContent = 'Signed in as ' + document.getElementById('email').value + ' on ' + document.getElementById('plan').value;">Sign in</button>
<p id="out"></p>
</body></html>`

func TestKajiBrowserAutomationLivePage(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(browserDemoPage))
	}))
	defer page.Close()

	var opts []nsgotest.Option
	if nsgotest.Target() == "" {
		opts = append(opts, nsgotest.Environment(core.Environment{HasWebView: true}))
	}
	app, d := startTestApp(t, 1280, 820, opts...)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.Key("mod+alt+6")
	app.WaitFor("id:browser-tab-1", 5*time.Second)

	// Tool calls block until the browser host answers, so they run beside the UI.
	exec := func(cmd protocol.BrowserAutomationCommand) protocol.BrowserAutomationResponse {
		t.Helper()
		ch := make(chan protocol.BrowserAutomationResponse, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ch <- d.ExecuteBrowserTool(ctx, browsertools.ExecuteInput{Command: cmd, Timeout: 25 * time.Second})
		}()
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case res := <-ch:
				return res
			default:
				app.Settle()
				time.Sleep(20 * time.Millisecond)
			}
		}
		t.Fatalf("%s did not answer", cmd.Command)
		return protocol.BrowserAutomationResponse{}
	}
	must := func(res protocol.BrowserAutomationResponse) *protocol.BrowserAutomationResult {
		t.Helper()
		if !res.OK {
			t.Fatalf("browser command failed: %+v", res.Error)
		}
		return res.Result
	}

	opened := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: page.URL}))
	tab := opened.BrowserID
	if nsgotest.Target() == "" {
		// Headless WebViews record their configuration. A native target runs the page and its JavaScript.
		selector := "id:browser-webview-" + tab
		app.WaitUntil(3*time.Second, func() bool { return len(app.QueryMounted(selector)) == 1 })
		web := app.QueryMounted(selector)[0].Web
		if web.Source.Src != page.URL {
			t.Fatalf("background tab source = %q, want %q", web.Source.Src, page.URL)
		}
		if web.InjectedJavaScriptBeforeContent != browserauto.RuntimeScript {
			t.Fatal("background tab is missing the browser automation runtime")
		}
		app.Press("id:browser-tab-2")
		app.WaitFor(selector, 3*time.Second)
		return
	}
	waited := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: tab, Text: "Welcome", TimeoutMs: 15000})
	if !waited.OK && waited.Error.Code == protocol.BrowserErrUnsupported {
		t.Skip("this target has no web view")
	}
	must(waited)

	snap := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tab}))
	refFor := func(prefix string) string {
		for _, line := range strings.Split(snap.Snapshot, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, prefix) {
				if i := strings.Index(line, "ref=@e"); i >= 0 {
					return strings.TrimSuffix(line[i+4:], "]")
				}
			}
		}
		t.Fatalf("no %q ref in snapshot:\n%s", prefix, snap.Snapshot)
		return ""
	}
	email, plan, signIn := refFor(`- textbox "Email"`), refFor(`- combobox "Plan"`), refFor(`- button "Sign in"`)

	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdFill, BrowserID: tab, Ref: email, Value: "demo@example.com"}))
	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSelect, BrowserID: tab, Ref: plan, Value: "Pro"}))
	clicked := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tab, Ref: signIn, Button: "middle"})
	must(clicked)
	clicked = exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tab, Ref: signIn, Modifiers: []string{"Shift"}})
	must(clicked)
	if len(clicked.Dialogs) != 1 || clicked.Dialogs[0].Type != "alert" || clicked.Dialogs[0].Action != "accepted" {
		t.Fatalf("click should report the handled alert: %+v", clicked.Dialogs)
	}
	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: tab, Text: "Signed in as demo@example.com on pro", TimeoutMs: 5000}))

	evaluated := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdEvaluate, BrowserID: tab, Ref: email, Function: "(el) => ({ title: document.title, value: el.value })"}))
	if evaluated.ResultJSON != `{"title":"Demo","value":"demo@example.com"}` {
		t.Fatalf("evaluate returned %s", evaluated.ResultJSON)
	}
	logs := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdLogs, BrowserID: tab}))
	if len(logs.Console) == 0 || logs.Console[len(logs.Console)-1].Message != "clicked" || len(logs.Network) == 0 {
		t.Fatalf("logs missing the click or the page load: %+v", logs)
	}
	stale := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tab, Ref: "@e99"})
	if stale.OK || stale.Error.Code != protocol.BrowserErrStaleRef {
		t.Fatalf("unknown ref should be stale: %+v", stale)
	}

	app.Press("id:browser-tab-2")
	app.Settle()
	shot := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdScreenshot, BrowserID: tab}))
	if shot.Width == 0 || shot.Height == 0 || shot.DataBase64 == "" {
		t.Fatalf("empty screenshot: %+v", shot.Width)
	}
	app.Screenshot("browser-tools-live-page")

	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNavigate, BrowserID: tab, URL: page.URL + "/second"}))
	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdBack, BrowserID: tab}))
	closed := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdCloseTab, BrowserID: tab}))
	if closed.BrowserID != tab {
		t.Fatalf("close_tab answered for %s", closed.BrowserID)
	}
	app.WaitForGone("id:browser-tab-2", 3*time.Second)
}

func TestKajiVoiceDictationVisualAcceptance(t *testing.T) {
	app, _ := startTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. Realtime voice overlay, a long press on the composer's microphone.
	app.LongPress("id:composer-mic")
	app.WaitFor("id:realtime-voice-overlay", 3*time.Second)
	app.WaitFor("id:voice-volume-meter", 3*time.Second)
	app.Press("id:voice-overlay-mute")
	app.Settle()
	app.Screenshot("voice-overlay")
	app.Press("id:voice-overlay-mute")
	app.Settle()
	app.Press("id:voice-overlay-end")
	app.WaitForGone("id:realtime-voice-overlay", 2*time.Second)

	// 2. Settings > Voice.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-voice")
	app.WaitFor("id:settings-voice-mode-switch", 3*time.Second)
	app.WaitFor("id:settings-voice-agent-switch", 3*time.Second)
	app.WaitFor("id:settings-voice-language", 3*time.Second)
	app.WaitFor("id:local-model-row-whisper-base-en", 5*time.Second)
	app.WaitFor("id:local-model-download-whisper-base-en", 3*time.Second)
	app.Press("id:settings-voice-agent-switch")
	app.Settle()
	app.Screenshot("settings-voice")
}

func TestKajiWorkflowsSkillsVisualAcceptance(t *testing.T) {
	// Keep any skill installer reads and writes inside the test's own home directory.
	t.Setenv("HOME", t.TempDir())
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
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil))
	app.WaitFor("id:home-surface", 3*time.Second)

	openAutomationsTab(app, "workflows")
	app.Press("id:workflow-gate-sample-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	app.WaitFor("text:3 steps", 5*time.Second)

	// A state-machine workflow: its run stops at a gate with labeled choices, a summary, and a note.
	app.Press("id:workflow-machine-sample-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	app.WaitFor("text:2 states", 5*time.Second)
	app.Press("id:wf-run-release-review")
	app.WaitFor("id:workflow-gate-card", 5*time.Second)
	app.WaitFor("text:Tests: 128 passed", 5*time.Second)
	app.WaitFor("text:Request changes", 3*time.Second)
	app.Screenshot("after-workflows")
	app.Type("id:wf-gate-note", "Looks good")
	app.Press("id:wf-gate-choice-ship")
	app.WaitFor("text:Released 1.4.0", 5*time.Second)
	app.Screenshot("after-workflows-done")

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	selectSettingsSection(app, "profiles")
	app.WaitFor("id:settings-bundled-skills", 3*time.Second)
	app.ScrollIntoView("id:settings-bundled-skills")
	app.WaitFor("text:Not installed", 5*time.Second)
	app.WaitFor("id:skills-bundle-toggle-kaji-handoff", 3*time.Second)
	app.Screenshot("after-settings-skills")

	// The workflows' saved toasts sit over Install.
	expireToasts(app)
	app.Press("id:skills-bundle-install")
	app.WaitFor("text:Up to date", 5*time.Second)
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".claude", "skills", "kaji-handoff", "SKILL.md")); err != nil {
		t.Fatalf("bundled skill not installed: %v", err)
	}
	app.Press("id:skills-bundle-toggle-kaji-plugin")
	app.WaitFor("id:skills-bundle-confirm", 5*time.Second)
	app.ScrollIntoView("id:settings-bundled-skills")
	app.Screenshot("after-settings-skills-confirm")
	app.Press("id:skills-bundle-confirm-remove")
	app.WaitForGone("id:skills-bundle-confirm", 5*time.Second)
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".claude", "skills", "kaji-plugin")); !os.IsNotExist(err) {
		t.Fatalf("deselected skill still installed: %v", err)
	}
}

func TestKajiChatUXVisualAcceptance(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Type("id:agent-composer", "Summarize the README")
	app.Key("enter")
	time.Sleep(3 * time.Second)
	app.Settle()

	// 1. Answered turns fold into summary rows; the outline rail lists the prompts.
	app.WaitFor("id:turn-summary >> nth=0", 3*time.Second)
	app.WaitFor("id:chat-outline-rail", 3*time.Second)
	app.Screenshot("chat-ux/01-chat-timeline")
	composerText := func() string { return app.Find("id:agent-composer-input").Text }
	waitComposer := func(want string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return composerText() == want })
		if got := composerText(); got != want {
			t.Fatalf("composer = %q, want %q", got, want)
		}
	}

	// 2. Opening a turn reveals its tool calls beneath it; the outline jumps to a prompt.
	app.Press("id:turn-summary >> nth=0")
	app.Press("id:chat-outline-tick >> nth=0")
	app.Settle()
	app.Screenshot("chat-ux/02-turn-expanded")

	// 3. Find highlights matches in the transcript, prompts included; the Find button gives the focus back to the composer as the bar closes, as Mod+F does.
	app.Focus("id:agent-composer-input")
	app.Press("id:btn-chat-find")
	app.WaitFor("id:chat-find", 3*time.Second)
	app.Type("id:chat-find-input", "README")
	app.Settle()
	app.Screenshot("chat-ux/03-chat-find")
	app.Press("id:btn-chat-find")
	app.WaitForGone("id:chat-find", 2*time.Second)
	if !app.Find("id:agent-composer-input").Focused {
		t.Fatal("closing Find from its button should give the focus back to the composer")
	}
	app.Press("id:btn-chat-find")
	app.WaitFor("id:chat-find", 3*time.Second)
	app.Press("id:chat-find-close")
	app.WaitForGone("id:chat-find", 2*time.Second)

	// 4. A message queued behind a running turn can be edited back into the composer.
	app.Type("id:agent-composer", "Run shell verification with permission")
	app.Key("enter")
	app.WaitFor("id:perm-allow-once", 5*time.Second)
	// While a permission waits, sending from the composer denies it with a reason, so the follow-up is queued from another client; the tray counts it and opens the queue.
	cl := dialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	agents, err := cl.ListAgents(ctx, "", false)
	if err != nil || len(agents) != 1 {
		t.Fatalf("demo agent: %v %+v", err, agents)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: agents[0].ID, Text: "Queued follow-up"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:tray-queue", 5*time.Second)
	app.Press("id:tray-queue")
	app.WaitFor("id:agent-queue-drawer", 5*time.Second)
	app.Screenshot("chat-ux/04-queue")
	app.Press("id:queue-edit >> nth=0")
	app.WaitForGone("id:agent-queue-drawer", 5*time.Second)
	waitComposer("Queued follow-up")
	app.Settle()
	app.Screenshot("chat-ux/05-queue-edited")
	app.Press("id:perm-allow-once")
	app.WaitForGone("id:permission-card", 8*time.Second)
	app.Key("enter")
	time.Sleep(2 * time.Second)
	app.Settle()

	// 5. Up from an empty composer recalls the last prompt sent.
	waitComposer("")
	app.Focus("id:agent-composer-input")
	app.Key("up")
	waitComposer("Queued follow-up")
	app.Settle()
	app.Screenshot("chat-ux/06-recall")
	app.Key("down")
	waitComposer("")
	app.Settle()

	// 6. Each agent keeps its own draft: a new-agent draft starts empty and the agent's text comes back.
	app.Type("id:agent-composer", "draft for the demo agent")
	app.Press("id:btn-new-agent")
	waitComposer("")
	app.Settle()
	app.Screenshot("chat-ux/07-new-agent-draft")
	app.Press("text:Inspect the demo")
	app.WaitFor("id:chat-more", 3*time.Second)
	waitComposer("draft for the demo agent")
	app.Settle()
	app.Screenshot("chat-ux/08-draft-restored")

	// 7. /exit archives the agent and leaves a fresh draft.
	app.Key("enter")
	time.Sleep(1500 * time.Millisecond)
	app.Type("id:agent-composer", "/exit")
	app.Key("enter")
	app.WaitForGone("id:chat-more", 5*time.Second)
	app.Settle()
	app.Screenshot("chat-ux/09-agent-archived")

	// 8. Chat display and outline settings.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-chat-display-select", 3*time.Second)
	app.WaitFor("id:settings-chat-outline-switch", 3*time.Second)
	app.Screenshot("chat-ux/10-settings-appearance")
}

// seedAgentHistory points HOME at a temporary folder holding Claude Code sessions for two demo folders, so project suggestions show demo data rather than the machine's own history.
func seedAgentHistory(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for name, sessions := range map[string]int{"tetris-clone": 3, "blog": 1} {
		dir := filepath.Join(home, "src", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		store := filepath.Join(home, ".claude", "projects", "-src-"+name)
		if err := os.MkdirAll(store, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < sessions; i++ {
			line := fmt.Sprintf(`{"type":"user","cwd":%q,"message":{"role":"user","content":"Session %d"}}`, dir, i+1)
			if err := os.WriteFile(filepath.Join(store, fmt.Sprintf("%s-%d.jsonl", name, i)), []byte(line+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestKajiWorkspaceShellVisual(t *testing.T) {
	seedAgentHistory(t)
	app, d := startTestApp(t, 1280, 820)

	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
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
	revealRow(app, created.Workspace.ID)
	app.Press("id:ws-row-" + created.Workspace.ID)
	app.WaitForGone("id:editor-tab-main.go", 3*time.Second)
	// With the demo agent's finish read, the row restores the workspace's layout instead of landing on the agent.
	readWorkspaceFinish(t, app, cl, demo.ID)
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
	app.Press("id:tab-chat")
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
	app.Press("id:tab-chat")
	app.Key("mod+p")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "notes")
	app.WaitFor("id:command-center-palette >> role:option notes.md", 5*time.Second)
	app.Screenshot("workspace-shell/after-command-files")
	app.Key("enter")
	app.WaitFor("id:editor-tab-notes.md", 5*time.Second)

	openNewWorkspaceDialog(app)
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
	openFromMore(app, "nav-projects")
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
	app.WaitFor("label:fresh-folder", 5*time.Second)
	if info, err := os.Stat(filepath.Join(filepath.Dir(second), "fresh-folder")); err != nil || !info.IsDir() {
		t.Fatalf("new folder not created: %v", err)
	}
}

func startShellTestApp(t *testing.T, opts state.BootOptions, extra ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	opts.DaemonURL = d.WSURL()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, opts)
	}, append([]nsgotest.Option{nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil)}, extra...)...)
}

func TestKajiShortcutOverridesRebind(t *testing.T) {
	// A stored override moves the command center from mod+k to mod+alt+j (Paseo shortcut-override-store).
	app := startShellTestApp(t, state.BootOptions{SkipFirstRun: true}, englishStorage(map[string]string{
		"kaji.shortcutOverrides": `{"version":0,"value":{"command-center.toggle":"mod+alt+j","theme.cycle":""}}`,
	}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Key("mod+k")
	app.Settle()
	if app.Exists("id:command-center-palette") {
		t.Fatal("the default key still opens the command center after a rebind")
	}
	app.Key("mod+alt+j")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 2*time.Second)

	app.Press("id:nav-settings")
	app.Press("id:settings-nav-shortcuts")
	app.WaitFor("id:shortcut-key-theme.cycle >> text:Unassigned", 3*time.Second)
	app.Press("id:shortcut-reset-command-center.toggle")
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
}

func TestKajiFirstRunOnboarding(t *testing.T) {
	// A fresh client opens onboarding once the host connects; finishing it marks the release notes as seen.
	app := startShellTestApp(t, state.BootOptions{})
	app.WaitFor("id:onboarding-dialog", 5*time.Second)
	for i := 0; i < state.OnboardingStepCount; i++ {
		app.Press("id:onboarding-next")
	}
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
}

func TestKajiDirtyTabCloseConfirm(t *testing.T) {
	// Closing an editor tab with unsaved edits asks first; cancelling keeps the tab and its edits, discarding closes it.
	app := startShellTestApp(t, state.BootOptions{SkipFirstRun: true})
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:explorer-file-notes.md", 5*time.Second)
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

func TestKajiArchiveUndoKeepsWorktree(t *testing.T) {
	// Archiving a worktree workspace keeps its checkout on disk while Undo is offered, so Undo restores a working workspace; the checkout is removed once the undo toast closes.
	app, d := startTestApp(t, 1280, 820)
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
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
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
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(wt); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worktree still on disk after the undo window passed")
		}
		app.Settle()
		time.Sleep(200 * time.Millisecond)
	}
}
