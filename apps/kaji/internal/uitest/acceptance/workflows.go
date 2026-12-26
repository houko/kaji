//go:build !js

package acceptance

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func DesktopFullWorkflow(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)

	// 1. Welcome screen renders before any workspace is created.
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Screenshot("01-desktop-welcome")

	// 2. Click "Try interactive demo workspace" -> creates real workspace, files, and runs demo agent.
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Screenshot("02-desktop-workspace-chat")

	// 3. Open a file from the right Explorer sidebar into the Editor pane.
	app.WaitFor("id:explorer-file-main.go", 3*time.Second)
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:pane-editor", 3*time.Second)
	app.Find("id:code-editor")
	app.Screenshot("03-desktop-editor")

	// 4. Switch to Diff pane (demo repo has real uncommitted edits!) and toggle Unified vs Split reactively.
	fixture.ShowDocument(app, "diff")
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
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:git-commit-graph", 5*time.Second)
	app.Screenshot("06-desktop-git")

	fixture.ShowToolPane(app, "browser")
	app.WaitFor("id:pane-browser", 3*time.Second)
	app.Press("id:browser-devtools-toggle")
	app.WaitFor("id:browser-devtools-drawer", 3*time.Second)
	app.Screenshot("32-desktop-browser-devtools")

	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)

	fixture.ShowToolPane(app, "terminal")
	app.WaitFor("id:pane-terminal", 3*time.Second)
	app.WaitFor("id:btn-kill-terminal", 5*time.Second)
	app.Settle()
	if ship, segs := app.Find("id:ship-primary").WindowFrame(), app.Find("id:workspace-documents").WindowFrame(); ship.Origin.Y+ship.Size.Height > segs.Origin.Y+1 {
		t.Fatalf("workspace header primary action %+v overlaps pane segments %+v when 4 tool tabs are open", ship, segs)
	}
	app.Screenshot("07-desktop-terminal")

	// 6. Toggle split pane side-by-side (Chat + real Diff!).
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	fixture.ToggleReviewSplit(app)
	app.WaitFor("id:split-pane-host", 3*time.Second)
	app.Settle()
	if chip, mic := app.Find("id:composer-config-face").WindowFrame(), app.Find("id:composer-mic").WindowFrame(); chip.Origin.X+chip.Size.Width > mic.Origin.X+1 {
		t.Fatalf("composer config chip %+v overlaps microphone control %+v in split pane", chip, mic)
	}
	app.Screenshot("08-desktop-split-pane")
	fixture.ToggleReviewSplit(app)
	app.WaitForGone("id:split-pane-host", 2*time.Second)

	// 7. Open Command Center via shortcut and navigate to Settings.
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Screenshot("09-desktop-command-center")
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 2*time.Second)

	// 8. Visit Projects, Automations' Schedules, the Import Session dialog, Plugins, and Settings.
	fixture.OpenFromMore(app, "nav-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)

	fixture.OpenAutomationsTab(app, "schedules")
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Nightly audit")
	app.Type("id:sched-prompt", "Check dependencies")
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Nightly audit", 3*time.Second)

	fixture.ResumeSessionFromPalette(app)
	app.Press("id:import-session-close")
	app.WaitForGone("id:import-session-dialog", 3*time.Second)

	fixture.OpenSettingsSection(app, "plugins")

	fixture.SelectSettingsSection(app, "providers")
	app.WaitFor("id:provider-row-claude", 3*time.Second)
	fixture.SelectSettingsSection(app, "hosts")
	app.WaitFor("id:settings-tailnet-host", 3*time.Second)
	app.Screenshot("10-desktop-settings")

	// 9. Open Pair Device QR modal.
	fixture.OpenFromMore(app, "nav-more-pair")
	app.WaitFor("id:pair-device-dialog", 3*time.Second)
	app.Screenshot("11-desktop-pair-qr")
}

func PhaseADVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	fixture.OpenJournal(app)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	// The search finds a reply once it is complete.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("%d sessions, %v", len(sessions), err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, sessions[0].ID)
	fixture.ShowTools(app)

	// 1. Global Chat Search dialog, from the chat header's ⋯
	app.Press("id:chat-more")
	app.Press("id:chat-more-search")
	app.WaitFor("id:chat-search-dialog", 3*time.Second)
	app.Type("id:chat-search-input", "Analysis")
	app.WaitFor("id:chat-search-dialog >> text:/Analysis for/", 3*time.Second)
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
	// The journal opens with the file explorer folded away; the desk's Files toggle shows it.
	app.Press("id:atelier-files")
	app.WaitFor("id:desktop-explorer-panel", 3*time.Second)
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:code-editor", 5*time.Second)
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-bar", 3*time.Second)
	app.Type("id:editor-find-input", "func")
	app.WaitFor("id:editor-replace-input", 3*time.Second)
	app.Screenshot("20-desktop-editor-find")

	fixture.ShowToolPane(app, "browser")
	app.WaitFor("id:browser-new-tab-btn", 3*time.Second)
	app.Press("id:browser-new-tab-btn")
	app.WaitFor("id:browser-tab-2", 3*time.Second)

	// 4. Usage dialog
	fixture.OpenUsage(app)
	app.WaitFor("id:usage-card-claude", 5*time.Second)
	app.Screenshot("21-desktop-usage-dashboard")
	app.Key("escape")
	app.WaitForGone("id:usage-modal", 3*time.Second)

	// 5. Workflows Studio screen (create Gate Sample, run it, see Approval Gate, click Approve!)
	fixture.OpenAutomationsTab(app, "workflows")
	app.Press("id:workflow-gate-sample-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	app.WaitFor("text:3 steps", 5*time.Second)
	app.Screenshot("22-desktop-workflows-studio")

	// 6. Plugins Catalog (18 official builtin plugins, no Copilot) + inline Plugin Settings
	fixture.OpenSettingsSection(app, "plugins")
	app.WaitFor("id:plugin-settings-cloudflared-tunnel", 5*time.Second)
	app.Press("id:plugin-settings-cloudflared-tunnel")
	app.WaitFor("id:plugin-settings-binary-input", 3*time.Second)
	app.Screenshot("23-desktop-plugins-catalog")

	// 7. Settings -> Profiles & Skills + Tunnels & Hub (add connected host!)
	app.Press("id:settings-nav-general")
	app.WaitFor("id:settings-check-updates", 3*time.Second)
	fixture.SelectSettingsSection(app, "profiles")
	app.WaitFor("text:Architect", 3*time.Second)
	app.Screenshot("24-desktop-settings-profiles")

	fixture.SelectSettingsSection(app, "tunnels")
	app.WaitFor("id:hub-add-host-btn", 3*time.Second)
	app.Type("id:hub-host-name-input", "Mac Studio")
	app.Type("id:hub-host-url-input", "http://127.0.0.1:6767")
	app.Press("id:hub-add-host-btn")
	app.WaitFor("id:hub-host-row-Mac Studio", 3*time.Second)
	app.Screenshot("25-desktop-settings-tunnels-hub")
}

func DeepParityVisualAcceptance(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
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
	app.Press("id:session-conversation >> role:button /^Edit(,|$)/")
	app.WaitFor("id:session-conversation >> id:tool-diff", 3*time.Second)
	app.Press("id:session-conversation >> role:button /^Edit(,|$)/")
	app.WaitForGone("id:tool-diff", 3*time.Second)

	// 2. Interactive QuestionFormCard flow
	app.Type("id:session-composer", "Please ask a question about storage")
	app.Key("enter")
	app.WaitFor("id:question-form-card", 5*time.Second)
	app.Screenshot("27-desktop-question-form-card")
	app.Press("id:question-submit-btn")
	app.WaitForGone("id:question-form-card", 5*time.Second)
	app.WaitFor("text:SQLite WAL", 5*time.Second)

	// 3. Interactive PlanApprovalCard flow
	app.Type("id:session-composer", "Create an implementation plan")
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
		return app.Find("id:session-composer-input").Text == "Create an implementation plan"
	})
	app.Clear("id:session-composer")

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
	app.Type("id:session-composer", "/diagnostics")
	app.Key("enter")
	app.WaitFor("id:diagnostics-dialog", 3*time.Second)
	app.Screenshot("35-desktop-diagnostics")
	app.Press("id:diagnostics-close")
	app.WaitForGone("id:diagnostics-dialog", 2*time.Second)
}

func OrcaFeaturesVisualAcceptance(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)

	// Start from interactive demo git workspace so Arena spawns real isolated git worktrees!
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. Open Parallel Worktree Arena Launcher Modal & launch 2 concurrent worktree lanes
	fixture.RunPaletteCommand(app, "Arena…")
	app.WaitFor("id:arena-launcher-dialog", 3*time.Second)
	app.Type("id:arena-prompt-input", "Compare two caching implementations across parallel worktrees")
	app.Type("id:arena-check-input", "echo cache.go is missing; exit 1")
	app.Screenshot("37-desktop-arena-launcher")
	app.Press("id:arena-launch-submit")

	// 2. Session Fleet Dashboard with live Parallel Worktree Arena comparison + KPI cards
	app.WaitFor("id:screen-fleet", 8*time.Second)
	app.WaitFor("id:fleet-arena-section", 8*time.Second)
	app.WaitFor("id:fleet-arena-section >> text:Check failed >> nth=1", 30*time.Second)
	app.WaitFor("id:fleet-arena-section >> text:cache.go is missing >> nth=1", 3*time.Second)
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
	if !fixture.Headless() {
		time.Sleep(500 * time.Millisecond)
	}
	app.Settle()
	app.Screenshot("41-desktop-explorer-ports")

	// 6. Per-Workspace .env Environment Editor in Scripts pane
	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:ws-env-section", 5*time.Second)
	app.Type("id:ws-env-key-input", "KAJI_STAGE")
	app.Type("id:ws-env-val-input", "production")
	app.Press("id:btn-ws-env-add")
	app.WaitFor("id:ws-env-row-KAJI_STAGE", 5*time.Second)
	app.Screenshot("42-desktop-workspace-env")

	// 7. Split terminal panes (two live Ghostty PTYs)
	fixture.ShowToolPane(app, "terminal")
	app.WaitFor("id:btn-terminal-split-right", 5*time.Second)
	app.Press("id:btn-terminal-split-right")
	app.Advance(time.Second)
	app.WaitFor("id:split-divider-", 8*time.Second)
	if !fixture.Headless() {
		time.Sleep(800 * time.Millisecond)
	}
	app.Settle()
	app.Screenshot("43-desktop-terminal-split")
}
