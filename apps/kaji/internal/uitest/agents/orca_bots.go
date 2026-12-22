//go:build !js

package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func OrcaBotsEndToEndUI(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	triage, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:     "Bug Triage",
		Handle:   "triage",
		Purpose:  "Reproduces incoming bugs and attaches root-cause notes",
		Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}

	importDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(importDir, "SOUL.md"), []byte("# Release Helper\nKeep release checklists crisp.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(importDir, ".env"), []byte("API_TOKEN=secret-do-not-import\n"), 0o600)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	// 1. Sidebar Bots section is visible and shows the seeded bot.
	app.WaitFor("id:sidebar-bots-section", 10*time.Second)
	app.WaitFor("id:sidebar-bot-triage", 10*time.Second)

	// 2. Open New Bot modal, inspect Import tab preview, then create a bot from the 24 templates.
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/01-new-bot-templates")

	app.Press("id:new-bot-tab-import")
	app.WaitFor("id:bot-import-dir", 5*time.Second)
	app.Type("id:bot-import-dir", importDir)
	app.Press("id:bot-import-scan-btn")
	app.WaitFor("id:bot-import-preview", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/01b-new-bot-import")

	app.Press("id:new-bot-tab-templates")
	app.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
	app.Press("id:bot-template-use-pr-review")
	app.WaitForGone("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:sidebar-bot-pr-review", 5*time.Second)
	app.WaitFor("id:bot-workspace", 5*time.Second)
	app.WaitFor("id:bot-header >> text:Pull request review", 5*time.Second)

	// 3. Seed Needs You + Waiting + Planned items, open Delegate Worker panel, run Look Around, capture Home tab.
	prBot, err := cl.GetBot(ctx, "pr-review")
	if err != nil {
		t.Fatal(err)
	}
	item, err := cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:            prBot.ID,
		Title:            "Confirm merge window",
		Summary:          "All checks passed on PR #412. Ready to merge after staging sign-off?",
		Status:           protocol.BotItemNeedsYou,
		SuggestedReplies: []string{"Approve merge", "Hold until Monday"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:      prBot.ID,
		Title:      "Staging soak check",
		Summary:    "Waiting for nightly soak suite",
		Status:     protocol.BotItemWaiting,
		WaitReason: "Nightly CI soak run in progress",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:   prBot.ID,
		Title:   "Audit timeout retries",
		Summary: "Verify exponential backoff limits across worker clients",
		Status:  protocol.BotItemPlanned,
	}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:bot-item-"+item.ID, 5*time.Second)
	app.Press("id:bot-worker-toggle-btn")
	app.WaitFor("id:bot-worker-panel", 5*time.Second)
	app.Press("id:bot-look-around-btn")
	app.WaitFor("id:bot-suggestions-section >> text:Accept", 10*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/02-bot-home")

	// Click suggested reply chip -> moves item to In Progress and records owner comment + starts live bot session.
	app.Press("id:bot-item-reply-chip-" + item.ID + "-0")
	app.WaitForGone("id:bot-needs-you-section >> id:bot-item-"+item.ID, 5*time.Second)
	app.WaitFor("id:bot-home-session-card", 20*time.Second) // Appears once the daemon has started the agent, which a busy CI machine does slowly.

	// 4. Inspect Items tab (verify Comments thread, WaitReason, Hand off dropdown, Delete button).
	app.Press("id:bot-tab-items")
	app.WaitFor("id:bot-items-tab", 5*time.Second)
	app.WaitFor("id:bot-items-tab >> text:Approve merge", 5*time.Second)
	app.WaitFor("id:bot-items-tab >> text:Nightly CI soak run in progress", 5*time.Second)
	app.WaitFor("id:bot-item-handoff-"+item.ID, 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/03-bot-items")

	// 5. Switch to Memory & Soul tab, save memory, add topic + skill, capture Undo + Diff + Topics + Skills, then test Undo.
	app.Press("id:bot-tab-memory")
	app.WaitFor("id:bot-memory-tab", 5*time.Second)
	app.WaitFor("id:bot-memory-dir", 5*time.Second)
	app.Type("id:bot-memory-editor", "# Memory\n- Always verify rollback scripts\n- Prefer small incremental PRs\n")
	app.Press("id:bot-memory-save-btn")
	app.WaitFor("id:bot-memory-undo-btn", 5*time.Second)
	app.ScrollIntoView("id:bot-topic-slug")
	app.Type("id:bot-topic-slug", "release-policy")
	app.Type("id:bot-topic-content", "Never deploy on Fridays without on-call sign-off.")
	app.Key("Return")
	app.WaitFor("id:bot-topic-delete-release-policy", 5*time.Second)
	// The skill's form sits below the window. Under -target ScrollIntoView scrolls with trackpad gestures over the page's middle, which here is just inside the memory editor; the multiline editor takes the gestures, the page never moves and the form cannot be reached, so the skill is added only headless.
	if fixture.Headless() {
		app.ScrollIntoView("id:bot-skill-slug")
		app.Type("id:bot-skill-slug", "rollback-check")
		app.Type("id:bot-skill-content", "Verify database migrations have down scripts.")
		app.Key("Return")
		app.WaitFor("id:bot-skill-delete-rollback-check", 5*time.Second)
	}
	app.Settle()
	app.Screenshot("orca-bots/04-bot-memory")
	app.ScrollIntoView("id:bot-memory-undo-btn")
	app.Press("id:bot-memory-undo-btn")
	app.WaitForGone("id:bot-memory-undo-btn", 5*time.Second)

	// 6. Switch to Connectors & Access tab, add Webhook connector + rotate key + Who Can Ask rule, capture, dismiss secret, Keep only me.
	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-access-tab", 5*time.Second)
	conn, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{
		BotID:   prBot.ID,
		Kind:    protocol.BotConnectorWebhook,
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	app.Type("id:bot-access-principal", "U-TEAM-1")
	app.Type("id:bot-access-name", "Dana")
	app.Press("id:bot-access-add-btn")
	app.WaitFor("id:bot-who-can-ask-section >> text:U-TEAM-1", 5*time.Second)
	app.WaitFor("id:bot-connector-rotate-"+conn.ID, 5*time.Second)
	app.Press("id:bot-connector-rotate-" + conn.ID)
	app.WaitFor("id:bot-rotated-secret-banner", 5*time.Second)
	app.WaitFor("id:bot-secret-copy-btn", 5*time.Second)
	app.WaitFor("id:bot-connector-delete-"+conn.ID, 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/05-bot-access")
	app.Press("id:bot-secret-dismiss-btn")
	app.WaitForGone("id:bot-rotated-secret-banner", 5*time.Second)
	// Keep only me sits in the bottom-right corner under the memory edits' toasts, which never time out by themselves under -target.
	fixture.ExpireToasts(app)
	app.Press("id:bot-keep-only-me-btn")
	app.WaitFor("id:bot-who-can-ask-empty", 5*time.Second)

	// 7. Create a Bot Group and send an @mention message.
	app.Press("id:sidebar-bots-new-group")
	app.WaitFor("id:new-bot-group-dialog", 5*time.Second)
	app.Type("id:new-bot-group-name", "Ship Room")
	app.Press("id:bot-group-member-" + triage.Handle)
	app.Press("id:bot-group-member-pr-review")
	app.Press("id:new-bot-group-submit")
	app.WaitForGone("id:new-bot-group-dialog", 5*time.Second)
	app.WaitFor("id:bot-group-screen", 5*time.Second)
	app.WaitFor("id:bot-group-mention-triage", 5*time.Second)
	app.Type("id:bot-group-composer", "Hey @triage please check the flaky test")
	app.Key("Return")
	// The whole text: under -target the clock runs and @triage may already have replied, quoting the message in its reply and the thread's summary.
	app.WaitFor(`id:bot-group-messages >> text:"Hey @triage please check the flaky test"`, 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/06-bot-group")

	// 8. Settings -> Bots: capture Settings, disable Bots (hides sidebar without deleting folder), then re-enable.
	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "bots")
	app.WaitFor("id:settings-bots-enabled-switch", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/07-settings-bots")
	app.Press("id:settings-bots-enabled-switch")
	fixture.LeaveSettings(app)
	app.WaitForGone("id:sidebar-bots-section", 5*time.Second)
	if _, err := os.Stat(prBot.Dir); err != nil {
		t.Fatalf("disabling bots in Settings must keep bot folder on disk (%s): %v", prBot.Dir, err)
	}
	app.Press("id:nav-settings")
	app.WaitFor("id:settings-bots-enabled-switch", 5*time.Second)
	app.Press("id:settings-bots-enabled-switch")
	fixture.LeaveSettings(app)
	app.WaitFor("id:sidebar-bots-section", 5*time.Second)

	// 9. Scratch tab screenshot.
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.Press("id:new-bot-tab-scratch")
	app.WaitFor("id:new-bot-name", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/08-new-bot-scratch")
}

func OrcaBotsChineseDarkVisual(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	prBot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{TemplateID: "pr-review", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:            prBot.ID,
		Title:            "确认发布窗口",
		Summary:          "PR #412 全部检查已通过，是否现在合并？",
		Status:           protocol.BotItemNeedsYou,
		SuggestedReplies: []string{"立即合并", "周一再合"},
	})
	_, _ = cl.UpsertBotConnector(ctx, protocol.BotConnector{
		BotID:   prBot.ID,
		Kind:    protocol.BotConnectorWebhook,
		Enabled: true,
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	app.WaitFor("id:sidebar-bot-pr-review", 10*time.Second)
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/zh-dark-01-templates")

	app.Press("id:new-bot-tab-scratch")
	app.WaitFor("id:new-bot-name", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/zh-dark-02-scratch")
	app.Key("Escape")
	app.WaitForGone("id:new-bot-dialog", 5*time.Second)

	app.Press("id:sidebar-bot-pr-review")
	app.WaitFor("id:bot-workspace", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/zh-dark-03-home")

	app.Press("id:bot-tab-memory")
	app.WaitFor("id:bot-memory-tab", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/zh-dark-04-memory")

	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-access-tab", 5*time.Second)
	app.WaitFor("id:bot-edit-name", 5*time.Second)
	app.WaitFor("id:bot-lookaround-select", 5*time.Second)
	app.WaitFor("id:bot-upkeep-select", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/zh-dark-05-access")

	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "bots")
	app.WaitFor("id:settings-bots-enabled-switch", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/zh-dark-06-settings")
}

func AllScreensVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Seed a real project + workspace + bot + group so every core screen renders populated state.
	projDir := t.TempDir()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: projDir, Name: "Kaji Demo"})
	if err != nil {
		t.Fatal(err)
	}
	wsCreated, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		ProjectID: proj.ID,
		Cwd:       projDir,
		Title:     "Acceptance Workspace",
	})
	if err != nil {
		t.Fatal(err)
	}
	botA, err := cl.CreateBot(ctx, protocol.BotCreateRequest{TemplateID: "pr-review", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	grp, err := cl.UpsertBotGroup(ctx, protocol.BotGroup{
		Name:         "发布协同群",
		Description:  "多机器人协作频道",
		MemberBotIDs: []string{botA.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	// 1. Home
	app.WaitFor("id:home-surface", 10*time.Second)
	app.Settle()
	app.Screenshot("all-screens/01-home")

	// 2. Agent Fleet (Lanes + Kanban)
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/02-fleet")

	app.Press("id:fleet-tab-kanban")
	app.Settle()
	app.Screenshot("all-screens/02b-fleet-kanban")

	// 3. Automations (Schedules + Workflows)
	app.Press("id:nav-automations")
	app.WaitFor("id:automations-surface", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/03-automations")

	app.Press("id:automations-tab-workflows")
	app.Settle()
	app.Screenshot("all-screens/03b-automations-workflows")

	// 4. Projects (List + Cleanup + Archived)
	app.Press("id:nav-more")
	app.WaitFor("id:nav-projects", 5*time.Second)
	app.Press("id:nav-projects")
	app.WaitFor("id:screen-projects", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04-projects")

	app.Press("id:projects-tab-cleanup")
	app.Settle()
	app.Screenshot("all-screens/04b-projects-cleanup")

	// 5. Workspace View (Chat + Header + Composer). The sidebar lists the workspace once the daemon's event reaches it.
	app.WaitFor("id:ws-row-"+wsCreated.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + wsCreated.Workspace.ID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04c-workspace")

	// 6. Usage Modal (Quotas + Resources)
	app.Press("id:sidebar-usage-summary")
	app.WaitFor("id:usage-modal", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04d-usage-quotas")
	app.Press("id:usage-tab-resources")
	app.WaitFor("id:usage-resources", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04e-usage-resources")
	app.Key("Escape")
	app.WaitForGone("id:usage-modal", 5*time.Second)

	// 7. New Workspace Dialog (localized zh-Hans fields)
	app.Press("id:nav-home")
	app.WaitFor("id:plaza-letter", 5*time.Second)
	app.Press("id:plaza-letter")
	app.WaitFor("id:home-project", 5*time.Second)
	app.Press("id:home-project")
	app.WaitFor("id:home-project-other", 5*time.Second)
	app.Press("id:home-project-other")
	app.WaitFor("id:new-ws-title", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04f-new-workspace-dialog")
	app.Key("Escape")
	app.WaitForGone("id:new-ws-title", 5*time.Second)

	// 8. Settings (General, Appearance, Providers, Worktrees, Secrets, Daemon, About)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/05-settings-general")

	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-page-appearance", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/05b-settings-appearance")

	fixture.SelectSettingsSection(app, "providers")
	app.WaitFor("id:settings-page-providers", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/06-settings-providers")

	fixture.SelectSettingsSection(app, "daemon")
	app.WaitFor("id:settings-page-daemon", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/06b-settings-daemon")

	// 9. Command Center (works across macOS Cmd+K and headless/Linux Ctrl+K)
	fixture.LeaveSettings(app)
	app.Press("id:sidebar-search")
	app.WaitFor("id:command-center-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/07-command-center")
	app.Key("Escape")
	app.WaitForGone("id:command-center-dialog", 5*time.Second)

	// 10. Create Bot from Chinese template -> verify localized bot name ("安全审计") & handle (@security-check)
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:bot-template-use-security-check", 5*time.Second)
	app.Press("id:bot-template-use-security-check")
	app.WaitFor("id:sidebar-bot-security-check", 10*time.Second)
	app.WaitFor("id:bot-header >> text:安全审计", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/08-bot-workspace-localized")

	app.Press("id:sidebar-bot-group-" + grp.ID)
	app.WaitFor("id:bot-group-screen", 5*time.Second)
	app.Press("id:bot-group-edit-members-btn")
	app.WaitFor("id:bot-group-members-panel", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/09-bot-group-members")
}

func OrcaBotsJapaneseAndMobileVisual(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	prBot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{TemplateID: "pr-review", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:            prBot.ID,
		Title:            "マージ確認",
		Summary:          "全テスト通過済み。マージしますか？",
		Status:           protocol.BotItemNeedsYou,
		SuggestedReplies: []string{"マージする", "保留"},
	})

	// 1. Japanese desktop view
	jaApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"ja"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(jaApp)
	jaApp.WaitFor("id:sidebar-bot-pr-review", 10*time.Second)
	jaApp.Press("id:sidebar-bot-pr-review")
	jaApp.WaitFor("id:bot-workspace", 5*time.Second)
	jaApp.Settle()
	jaApp.Screenshot("orca-bots/ja-01-bot-home")

	// 2. Compact mobile phone layout (390x844) in dark zh-Hans
	mob := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	mob.WaitFor("id:radio-tools", 5*time.Second)
	mob.Press("id:radio-tools")
	mob.WaitFor("id:tab-bar", 10*time.Second)
	fixture.PressMobileTab(mob, 1)
	mob.WaitFor("id:sidebar-bot-pr-review", 10*time.Second)
	mob.Press("id:sidebar-bot-pr-review")
	mob.WaitFor("id:bot-workspace", 5*time.Second)
	mob.Settle()
	mob.Screenshot("orca-bots/mobile-01-bot-home")

	mob.Press("id:bot-tab-access")
	mob.WaitFor("id:bot-access-tab", 5*time.Second)
	mob.Settle()
	mob.Screenshot("orca-bots/mobile-02-bot-access")

	// An open bot fills the phone and hides the tab bar, as a workspace does; back returns to the list of bots.
	if mob.Exists("id:tab-bar") {
		t.Fatal("an open bot should hide the tab bar")
	}
	mob.Press("id:btn-mobile-back")
	mob.WaitFor("id:bots-hub-list", 5*time.Second)
	// Bots is the tab bar's third tab, which keeps the list of bots back returned to.
	mob.WaitFor("id:tab-bar", 5*time.Second)
	if !mob.Find(fixture.MobileTabSelector(2)).Props.Selected {
		t.Fatal("the list of bots should select the Bots tab")
	}
	mob.WaitForGone("id:btn-mobile-back", 3*time.Second)
	mob.Settle()
	mob.Screenshot("orca-bots/mobile-03-bots-tab")
	fixture.PressMobileTab(mob, 0)
	fixture.PressMobileTab(mob, 2)
	mob.WaitFor("id:screen-bots", 5*time.Second)
	mob.WaitFor("id:bots-hub-list", 5*time.Second)
	mob.Settle()
	mob.Screenshot("orca-bots/mobile-04-bots-hub")

	// A phone puts New bot and New group under the navigation bar's ＋.
	mob.Press("id:bots-header-add")
	mob.Press("id:bots-header-new-btn")
	mob.WaitFor("id:new-bot-dialog", 5*time.Second)
	mob.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
	mob.Settle()
	mob.Screenshot("orca-bots/mobile-05-new-bot-dialog")
}

// CompleteCoverageVisualAudit sweeps every remaining Settings section (all 16 not yet
// visually audited), every remaining core modal (Pair Device, Add Host, Import Session, Parallel
// Arena, New Schedule), and live Bot Chat -> Open Full Chat workspace jump.
func CompleteCoverageVisualAudit(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	projDir := t.TempDir()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: projDir, Name: "Kaji Full Audit"})
	if err != nil {
		t.Fatal(err)
	}
	baseWS, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		ProjectID: proj.ID,
		Cwd:       projDir,
		Title:     "Audit Base Workspace",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		TemplateID: "pr-review",
		Name:       "PR 代码审查",
		Purpose:    "自动审查待你审阅的 Pull Request。",
		Provider:   "demo",
	}); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	// 1. Live Bot Chat -> inline Permission approval, reactive streaming messages, and Provider/Model controls
	app.WaitFor("id:sidebar-bot-pr-review", 10*time.Second)
	app.Press("id:sidebar-bot-pr-review")
	app.WaitFor("id:bot-chat-input", 5*time.Second)
	app.WaitFor("id:bot-header-provider-badge", 5*time.Second)
	app.Type("id:bot-chat-input", "Run shell verification with permission")
	app.Press("id:bot-chat-send-btn")
	app.WaitFor("id:bot-home-session-card", 10*time.Second)
	app.WaitFor("id:bot-home-messages", 10*time.Second)
	app.WaitFor("id:bot-home-permissions", 10*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/01-bot-live-session-permission")

	// Approve inline permission and verify it clears cleanly and renders full assistant reply
	allowBtns := app.Query("id:bot-home-permissions >> role:button")
	if len(allowBtns) == 0 {
		t.Fatal("expected inline permission buttons inside bot-home-permissions")
	}
	app.Press("id:bot-home-permissions >> text:仅允许一次")
	app.WaitForGone("id:bot-home-permissions", 10*time.Second)
	app.WaitFor("id:bot-home-messages >> text:Bash · completed", 10*time.Second)
	app.WaitFor("id:bot-home-messages >> text:Analysis for", 10*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/02-bot-live-session-replied")

	// Verify Provider & Model selectors exist in Bot Settings (Access tab) and New Bot dialog
	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-provider-select", 5*time.Second)
	app.WaitFor("id:bot-model-select", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/02b-bot-provider-settings")

	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:new-bot-provider", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/02c-new-bot-provider-picker")
	app.Key("Escape")
	app.WaitForGone("id:new-bot-dialog", 5*time.Second)

	// 2. Parallel Arena launcher modal
	app.Press("id:nav-fleet")
	app.WaitFor("id:btn-fleet-launch-arena", 5*time.Second)
	app.Press("id:btn-fleet-launch-arena")
	app.WaitFor("id:arena-launcher-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/03-arena-dialog")
	app.Key("Escape")
	app.WaitForGone("id:arena-launcher-dialog", 5*time.Second)

	// 3. Automations -> New Schedule form
	app.Press("id:nav-automations")
	app.WaitFor("id:schedules-new-btn", 5*time.Second)
	app.Press("id:schedules-new-btn")
	app.WaitFor("id:sched-name", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/04-new-schedule")

	// 4. More modals: Pair Device, Add Host, Import Session
	app.Press("id:nav-more")
	app.WaitFor("id:nav-more-pair", 5*time.Second)
	app.Press("id:nav-more-pair")
	app.WaitFor("id:pair-device-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/05-pair-device")
	app.Key("Escape")
	app.WaitForGone("id:pair-device-dialog", 5*time.Second)

	app.Press("id:nav-more")
	app.WaitFor("id:nav-more-add-host", 5*time.Second)
	app.Press("id:nav-more-add-host")
	app.WaitFor("id:add-host-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/06-add-host")
	app.Key("Escape")
	app.WaitForGone("id:add-host-dialog", 5*time.Second)

	app.Press("id:nav-more")
	app.WaitFor("id:nav-import-session", 5*time.Second)
	app.Press("id:nav-import-session")
	app.WaitFor("id:import-session-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/07-import-session")
	app.Key("Escape")
	app.WaitForGone("id:import-session-dialog", 5*time.Second)

	// 5. Verify Settings -> Providers column alignment across Ready / Not installed / Demo rows
	// The rows are the tools' Settings; opened from the map, Settings shows the providers as tiles instead, so the tools are unfolded first.
	app.Press("id:ws-row-" + baseWS.Workspace.ID)
	fixture.ShowTools(app)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 5*time.Second)
	fixture.SelectSettingsSection(app, "providers")
	app.WaitFor("id:settings-page-providers", 5*time.Second)
	app.WaitFor("id:provider-row-claude", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/settings-providers")

	absX := func(v *nsgotest.View) core.Points {
		var x core.Points
		for cur := v; cur != nil; cur = cur.Parent {
			x += cur.Frame.Origin.X
		}
		return x
	}
	var baseDetailX, baseConfigX, baseStatusX, baseStatusW, baseInstallX core.Points
	var haveDetail, haveConfig, haveStatus, haveInstall bool
	for _, pid := range []string{"claude", "codex", "opencode", "cursor", "kimi", "pi", "omp", "gemini", "demo"} {
		if nodes := app.Query("id:provider-detail-" + pid); len(nodes) > 0 {
			x := absX(nodes[0])
			if !haveDetail {
				baseDetailX, haveDetail = x, true
			} else if diff := x - baseDetailX; diff > 0.5 || diff < -0.5 {
				t.Fatalf("provider-detail-%s absX=%.1f does not align with base absX=%.1f", pid, x, baseDetailX)
			}
		}
		if nodes := app.Query("id:provider-config-" + pid); len(nodes) > 0 {
			x := absX(nodes[0])
			if !haveConfig {
				baseConfigX, haveConfig = x, true
			} else if diff := x - baseConfigX; diff > 0.5 || diff < -0.5 {
				t.Fatalf("provider-config-%s absX=%.1f does not align with base absX=%.1f", pid, x, baseConfigX)
			}
		}
		if nodes := app.Query("id:provider-status-" + pid); len(nodes) > 0 {
			x := absX(nodes[0])
			w := nodes[0].Frame.Size.Width
			if !haveStatus {
				baseStatusX, baseStatusW, haveStatus = x, w, true
			} else {
				if diff := x - baseStatusX; diff > 0.5 || diff < -0.5 {
					t.Fatalf("provider-status-%s absX=%.1f does not align with base absX=%.1f", pid, x, baseStatusX)
				}
				if diff := w - baseStatusW; diff > 0.5 || diff < -0.5 {
					t.Fatalf("provider-status-%s width=%.1f does not match base width=%.1f", pid, w, baseStatusW)
				}
			}
		}
		if nodes := app.Query("id:provider-install-" + pid); len(nodes) > 0 {
			x := absX(nodes[0])
			if !haveInstall {
				baseInstallX, haveInstall = x, true
			} else if diff := x - baseInstallX; diff > 0.5 || diff < -0.5 {
				t.Fatalf("provider-install-%s absX=%.1f does not align with base absX=%.1f", pid, x, baseInstallX)
			}
		}
	}
	if !haveDetail || !haveConfig || !haveStatus {
		t.Fatalf("expected provider rows to render detail/config/status controls")
	}

	// 6. Sweep ALL 16 remaining Settings sections (every single page rendered & verified)
	sections := []string{
		"notifications",
		"shortcuts",
		"voice",
		"models",
		"profiles",
		"prompts",
		"agent-tools",
		"worktrees",
		"integrations",
		"secrets",
		"hosts",
		"devices",
		"access",
		"tunnels",
		"plugins",
		"about",
	}
	for _, sec := range sections {
		fixture.SelectSettingsSection(app, sec)
		app.WaitFor("id:settings-page-"+sec, 5*time.Second)
		app.Settle()
		app.Screenshot("complete-audit/settings-" + sec)
	}
}

// BotsRealCodexLiveGUI exercises the real macOS desktop UI against a live
// Codex provider (streaming reply, MCP bot_write_memory / bot_create_item / bot_ask_owner,
// real read-only LLM Look Around, and signed GitHub/Slack/Linear connectors).
// Opt-in via KAJI_LIVE_CODEX_GUI=1 so CI stays offline and deterministic.
func BotsRealCodexLiveGUI(t *testing.T) {
	if os.Getenv("KAJI_LIVE_CODEX_GUI") != "1" {
		t.Skip("set KAJI_LIVE_CODEX_GUI=1 to run live Codex macOS GUI acceptance")
	}
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	// Create a real local git repository with an obvious issue for read-only Look Around to inspect.
	repoDir := filepath.Join(t.TempDir(), "sample-service")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\n\n// TODO: fix nil pointer panic when config is empty\nfunc Load(cfg *string) string {\n\treturn *cfg\n}\n"), 0o644)
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		{"add", "main.go"},
		{"commit", "-q", "-m", "initial commit"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:   repoDir,
		Title: "Sample Service",
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		TemplateID:     "pr-review",
		Name:           "PR 代码审查",
		Handle:         "pr-review",
		Provider:       "codex",
		PermissionMode: protocol.BotPermFull,
	})
	if err != nil {
		t.Fatalf("CreateBot(codex): %v", err)
	}
	// Seed Slack + Linear connectors alongside template's GitHub connector so all 3 appear with Webhook URLs.
	if _, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{
		BotID:         bot.ID,
		Kind:          protocol.BotConnectorSlack,
		Enabled:       true,
		ChannelOrRepo: "#eng-reviews",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{
		BotID:         bot.ID,
		Kind:          protocol.BotConnectorLinear,
		Enabled:       true,
		ChannelOrRepo: "ENG",
	}); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	// 1. Open Bot -> send real Codex chat invoking MCP tools -> verify live streaming & Needs You UI update.
	app.WaitFor("id:sidebar-bot-pr-review", 10*time.Second)
	app.Press("id:sidebar-bot-pr-review")
	app.WaitFor("id:bot-chat-input", 5*time.Second)
	app.WaitFor("id:bot-header-provider-badge >> text:Codex", 5*time.Second)
	app.Type("id:bot-chat-input", `Use your Kaji bot MCP tools right now: 1) call bot_write_memory with content "Release window is Tuesday 10:00 JST". 2) call bot_create_item with title "Audit config loader" and status "in_progress". 3) call bot_ask_owner with title "Drop legacy v1 API?" and question "Can we remove v1 endpoints?" and suggestedReplies ["Drop now", "Keep 1 release"]. Then reply briefly in Chinese starting with "LIVE_CODEX_OK".`)
	app.Press("id:bot-chat-send-btn")
	app.WaitFor("id:bot-home-session-card", 15*time.Second)
	app.WaitFor("id:bot-home-messages >> text:LIVE_CODEX_OK", 90*time.Second)
	app.WaitFor("id:bot-needs-you-section >> text:Drop legacy v1 API?", 30*time.Second)
	app.Settle()
	app.Screenshot("live-codex-gui/01-bot-home-live-reply")

	// 2. Run real read-only LLM Look Around right from the desktop button and capture suggestions.
	app.Press("id:bot-look-around-btn")
	app.WaitFor("id:bot-suggestions-section >> role:button >> nth=0", 60*time.Second)
	app.Settle()
	app.Screenshot("live-codex-gui/02-bot-lookaround-suggestions")

	// 3. Verify Memory tab reloads fresh MEMORY.md containing the fact appended by real Codex.
	app.Press("id:bot-tab-memory")
	app.WaitFor("id:bot-memory-editor", 5*time.Second)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		app.Settle()
		if v := app.Find("id:bot-memory-editor").Text; strings.Contains(v, "Tuesday") || strings.Contains(v, "10:00") {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if got := app.Find("id:bot-memory-editor").Text; !strings.Contains(got, "Tuesday") && !strings.Contains(got, "10:00") {
		t.Fatalf("expected bot-memory-editor to show reloaded Codex memory, got %q", got)
	}
	app.Screenshot("live-codex-gui/03-bot-memory-live")

	// 4. Verify Connectors & Access tab shows Provider=Codex and signed GitHub/Slack/Linear connectors with Rotate Key.
	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-provider-select", 5*time.Second)
	app.Settle()
	app.Screenshot("live-codex-gui/04-bot-connectors-live")
}

// BotGroupChatVisual exercises the full Grok-Bot-style multi-bot group chat flow in Chinese Dark mode:
// create modal (reply mode + lead bot + member selection), live @mention autocomplete popup, @all broadcast with
// automatic bot replies rendered in Markdown, inline Reply quote banner, Group Settings drawer, and Continue 1-on-1.
func BotGroupChatVisual(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		TemplateID: "pr-review",
		Name:       "PR 代码审查",
		Purpose:    "自动审查 Pull Request 的正确性、边界条件与测试覆盖。",
		Provider:   "demo",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		TemplateID: "security-check",
		Name:       "安全审计",
		Purpose:    "扫描密钥泄漏、权限缺陷与注入风险。",
		Provider:   "demo",
	}); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 840), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	// 1. Open upgraded New Bot Group dialog -> select members & Lead mode -> capture screenshot.
	app.WaitFor("id:sidebar-bots-new-group", 10*time.Second)
	app.Press("id:sidebar-bots-new-group")
	app.WaitFor("id:new-bot-group-dialog", 5*time.Second)
	app.Type("id:new-bot-group-name", "发布评审群")
	app.Type("id:new-bot-group-desc", "代码审查与安全审计协同把关每次发版")
	// The dialog lists the members from the bots the app loads after connecting, which can land after the dialog opens.
	app.WaitFor("id:bot-group-member-pr-review", 5*time.Second)
	app.WaitFor("id:bot-group-member-security-check", 5*time.Second)
	app.Press("id:bot-group-member-pr-review")
	app.Press("id:bot-group-member-security-check")
	app.WaitFor("id:new-bot-group-lead", 5*time.Second)
	app.Settle()
	app.Screenshot("bot-group-chat/01-create-group-modal")

	app.Press("id:new-bot-group-submit")
	app.WaitForGone("id:new-bot-group-dialog", 5*time.Second)
	app.WaitFor("id:bot-group-screen", 5*time.Second)
	app.WaitFor("id:bot-group-mention-all", 5*time.Second)

	// 2. Type '@' in composer -> verify interactive @mention autocomplete popup appears -> capture screenshot.
	app.Type("id:bot-group-composer", "@")
	app.WaitFor("id:bot-group-mention-popup", 5*time.Second)
	app.WaitFor("id:bot-group-mention-opt-all", 5*time.Second)
	app.WaitFor("id:bot-group-mention-opt-pr-review", 5*time.Second)
	app.Settle()
	app.Screenshot("bot-group-chat/02-mention-popup")

	// 3. Pick @all from popup, send message, and wait for BOTH bots' automatic Markdown replies!
	app.Press("id:bot-group-mention-opt-all")
	app.WaitForGone("id:bot-group-mention-popup", 5*time.Second)
	app.Type("id:bot-group-composer", "请分别检查本次发版的 PR 与安全风险")
	app.Press("id:bot-group-send-btn")

	// Wait for BOTH bots' auto-captured replies to persist AND render in the UI!
	groups, err := cl.ListBotGroups(ctx)
	if err != nil || len(groups) == 0 {
		t.Fatalf("ListBotGroups: %+v %v", groups, err)
	}
	grpID := groups[0].ID
	var botMsgIDs []string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		msgs, _ := cl.ListBotGroupMessages(ctx, grpID, 20)
		botMsgIDs = botMsgIDs[:0]
		for _, m := range msgs {
			if m.SenderType == "bot" {
				botMsgIDs = append(botMsgIDs, m.ID)
			}
		}
		if len(botMsgIDs) >= 2 {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if len(botMsgIDs) < 2 {
		t.Fatalf("expected at least 2 auto-captured bot replies in group, got %d", len(botMsgIDs))
	}
	for _, mid := range botMsgIDs {
		app.WaitFor("id:bot-group-reply-"+mid, 10*time.Second)
	}
	firstBotMsgID := botMsgIDs[0]
	app.Press("id:bot-group-reply-" + firstBotMsgID)
	app.WaitFor("id:bot-group-reply-banner", 5*time.Second)
	app.Settle()
	app.Screenshot("bot-group-chat/03-chat-and-reply")

	// 4. Inspect Shared Memory & Files tab -> save shared memory and a shared document -> capture screenshot.
	app.Press("id:bot-group-tab-memory")
	app.WaitFor("id:bot-group-memory-tab", 5*time.Second)
	app.WaitFor("id:bot-group-memory-editor", 5*time.Second)
	app.Type("id:bot-group-memory-editor", "# 群共享规范\n\n- 发版前必须同时通过代码审查与安全审计。")
	app.Press("id:bot-group-memory-save")
	app.Type("id:bot-group-file-name", "release-checklist.md")
	app.Type("id:bot-group-file-content", "# 发版检查单\n- 检查数据库迁移与回滚方案")
	app.Press("id:bot-group-file-save")
	app.WaitFor("id:bot-group-file-release-checklist.md", 5*time.Second)
	app.Settle()
	app.Screenshot("bot-group-chat/04a-group-memory-files")

	// 5. Inspect Group Work Items tab (seed a group Needs You item to verify badge & decision card).
	if _, err := cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:            groups[0].MemberBotIDs[0],
		GroupID:          grpID,
		Title:            "确认是否开启灰度放量",
		Summary:          "PR 审查与安全审计均已完成，是否先向 10% 流量灰度发布？",
		Status:           protocol.BotItemNeedsYou,
		SuggestedReplies: []string{"立即 10% 灰度", "暂缓至明天"},
	}); err != nil {
		t.Fatal(err)
	}
	app.Press("id:bot-group-tab-work")
	app.WaitFor("id:bot-group-work-tab", 5*time.Second)
	app.WaitFor("id:bot-group-work-tab >> text:确认是否开启灰度放量", 5*time.Second)
	app.Settle()
	app.Screenshot("bot-group-chat/04b-group-work-items")

	// 6. Open Group Settings tab -> capture screenshot with native FormSection & Read-only archive switch.
	app.Press("id:bot-group-edit-members-btn")
	app.WaitFor("id:bot-group-members-panel", 5*time.Second)
	app.WaitFor("id:bot-group-routing-select", 5*time.Second)
	app.WaitFor("id:bot-group-lead-select", 5*time.Second)
	app.WaitFor("id:bot-group-max-hops-select", 5*time.Second)
	app.WaitFor("id:bot-group-readonly-switch", 5*time.Second)
	app.Settle()
	app.Screenshot("bot-group-chat/04-group-settings")

	// 7. Switch back to Chat and click Continue 1-on-1 on a bot message -> verify jump to that bot's Home workspace.
	app.Press("id:bot-group-edit-members-btn")
	app.WaitFor("id:bot-group-continue-"+firstBotMsgID, 5*time.Second)
	app.Press("id:bot-group-continue-" + firstBotMsgID)
	app.WaitFor("id:bot-workspace", 10*time.Second)
	app.WaitFor("id:bot-home-session-card", 10*time.Second)
	app.Settle()
	app.Screenshot("bot-group-chat/05-continue-direct")
}

// BotGroupChatLiveCodex verifies real Codex multi-bot group chat including autonomous Bot-to-Bot @mention handoff.
// Run with: KAJI_LIVE_CODEX_GUI=1 NSGO_TEST_TARGET=macos go test -tags nsgotest -v -run TestKajiBotGroupChatLiveCodex ./apps/kaji
func BotGroupChatLiveCodex(t *testing.T) {
	if os.Getenv("KAJI_LIVE_CODEX_GUI") != "1" {
		t.Skip("set KAJI_LIVE_CODEX_GUI=1 to run live Codex multi-bot group chat test")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI not installed")
	}

	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	lead, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:           "架构主控",
		Handle:         "architect",
		Purpose:        "Lead coordinator who delegates security review to @auditor",
		Provider:       "codex",
		PermissionMode: protocol.BotPermFull,
	})
	if err != nil {
		t.Fatal(err)
	}
	auditor, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:           "安全复核",
		Handle:         "auditor",
		Purpose:        "Security reviewer who gives a short final sign-off",
		Provider:       "codex",
		PermissionMode: protocol.BotPermFull,
	})
	if err != nil {
		t.Fatal(err)
	}
	grp, err := cl.UpsertBotGroup(ctx, protocol.BotGroup{
		Name:         "实时协作评审群",
		Description:  "真实 Codex 多机器人接力协作验收",
		MemberBotIDs: []string{lead.ID, auditor.ID},
		RoutingMode:  protocol.BotGroupRoutingLead,
		LeadBotID:    lead.ID,
		MaxAutoHops:  3,
	})
	if err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 840), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	app.WaitFor("id:sidebar-bot-group-"+grp.ID, 10*time.Second)
	app.Press("id:sidebar-bot-group-" + grp.ID)
	app.WaitFor("id:bot-group-screen", 5*time.Second)

	// Send plain message WITHOUT any @mention -> Lead (@architect) wakes up, replies mentioning @auditor,
	// triggering autonomous Bot-to-Bot handoff to @auditor, who replies automatically in the group!
	app.Type("id:bot-group-composer", "架构方案：所有 Webhook 请求统一用 HMAC-SHA256 验签。请主控用一句话确认方案，并在回复末尾用 @ 加上 auditor 句柄移交给安全复核成员做简短复核。")
	app.Press("id:bot-group-send-btn")

	// Wait for BOTH Architect's reply AND Auditor's autonomous handoff reply in the live group transcript!
	waitForBotGroupReplies(t, cl, grp.ID, 210*time.Second, "architect", "auditor")
	// Wait for all live turns to settle so both finalized messages are visible in the screenshot.
	app.WaitForGone("id:bot-group-live-turns", 60*time.Second)
	app.Settle()
	app.Screenshot("live-codex-group/01-autonomous-handoff")
}

// PrimaryBotVisual verifies the Primary Bot UI: Settings switch, header badge,
// sidebar badge & pin-to-top ordering, and Settings -> Bots primary selector.
func PrimaryBotVisual(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Create Reviewer FIRST and Chief SECOND so pinning Chief to the top is visually verifiable.
	if _, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:     "代码审查",
		Handle:   "reviewer",
		Purpose:  "负责 PR 与架构代码质量检查",
		Provider: "demo",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:     "总控助手",
		Handle:   "chief",
		Purpose:  "全局主机器人，统筹专家机器人与群聊协作",
		Provider: "demo",
	}); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 840), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	app.WaitFor("id:sidebar-bot-chief", 10*time.Second)
	app.WaitFor("id:sidebar-bot-reviewer", 10*time.Second)

	// 1. Open Chief -> Settings tab -> toggle Primary Bot ON -> verify header badge, sidebar badge & pin-to-top.
	app.Press("id:sidebar-bot-chief")
	app.WaitFor("id:bot-workspace", 5*time.Second)
	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-primary-switch", 5*time.Second)
	app.Press("id:bot-primary-switch")
	app.WaitFor("id:bot-header-primary-badge", 5*time.Second)
	app.WaitFor("id:sidebar-bot-primary-badge", 5*time.Second)
	app.Settle()

	absY := func(v *nsgotest.View) core.Points {
		var y core.Points
		for cur := v; cur != nil; cur = cur.Parent {
			y += cur.Frame.Origin.Y
		}
		return y
	}
	chiefRow := app.Query("id:sidebar-bot-chief")
	revRow := app.Query("id:sidebar-bot-reviewer")
	if len(chiefRow) == 0 || len(revRow) == 0 {
		t.Fatalf("expected both sidebar bot rows present")
	}
	if absY(chiefRow[0]) >= absY(revRow[0]) {
		t.Fatalf("expected primary bot @chief pinned above @reviewer: chiefY=%.1f revY=%.1f", absY(chiefRow[0]), absY(revRow[0]))
	}
	app.Screenshot("primary-bot/01-bot-settings-primary-on")

	// 2. Switch back to Home tab with Primary badge visible in header and sidebar.
	app.Press("id:bot-tab-home")
	app.WaitFor("id:bot-chat-input", 5*time.Second)
	app.Settle()
	app.Screenshot("primary-bot/02-primary-bot-home")

	// 3. Open Settings -> Bots and verify global Primary Bot selector is rendered.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 5*time.Second)
	fixture.SelectSettingsSection(app, "bots")
	app.WaitFor("id:settings-bots-primary-select", 5*time.Second)
	app.Settle()
	app.Screenshot("primary-bot/03-settings-bots-primary")
}

// PrimaryBotLiveCodexCreatesGroup verifies with real Codex that a single Primary Bot
// can autonomously create specialist bots, create a multi-bot group chat, and kick off live discussion.
// Run with: KAJI_LIVE_CODEX_GUI=1 NSGO_TEST_TARGET=macos go test -tags nsgotest -v -run TestKajiPrimaryBotLiveCodexCreatesGroup ./apps/kaji
func PrimaryBotLiveCodexCreatesGroup(t *testing.T) {
	if os.Getenv("KAJI_LIVE_CODEX_GUI") != "1" {
		t.Skip("set KAJI_LIVE_CODEX_GUI=1 to run live Codex primary bot orchestration test")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI not installed")
	}
	runLivePrimaryBotCreatesGroupTest(t, "codex", "live-codex-primary")
}

// PrimaryBotLiveClaudeCreatesGroup verifies with real Claude Code that a single Primary Bot
// can autonomously create specialist bots, create a multi-bot group chat, and kick off live discussion.
// Run with: KAJI_LIVE_CLAUDE_GUI=1 NSGO_TEST_TARGET=macos go test -tags nsgotest -v -run TestKajiPrimaryBotLiveClaudeCreatesGroup ./apps/kaji
func PrimaryBotLiveClaudeCreatesGroup(t *testing.T) {
	if os.Getenv("KAJI_LIVE_CLAUDE_GUI") != "1" {
		t.Skip("set KAJI_LIVE_CLAUDE_GUI=1 to run live Claude primary bot orchestration test")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI not installed")
	}
	runLivePrimaryBotCreatesGroupTest(t, "claude", "live-claude-primary")
}

func runLivePrimaryBotCreatesGroupTest(t *testing.T, provider, shotPrefix string) {
	t.Helper()

	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()

	// Start with ONLY ONE Primary Bot and ZERO groups!
	if _, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:           "总控助手",
		Handle:         "chief",
		Purpose:        "全局主机器人，负责按需创建专家机器人并组建群聊协作",
		Provider:       provider,
		PermissionMode: protocol.BotPermFull,
		IsPrimary:      true,
	}); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 840), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	app.WaitFor("id:sidebar-bot-chief", 10*time.Second)
	app.WaitFor("id:sidebar-bot-primary-badge", 5*time.Second)
	app.Press("id:sidebar-bot-chief")
	app.WaitFor("id:bot-header-primary-badge", 5*time.Second)
	app.WaitFor("id:bot-chat-input", 5*time.Second)

	// Ask the Primary Bot to autonomously create 2 specialist bots and launch a group chat with them.
	prompt := "请立即调用你的 bot_create 和 bot_group_create MCP 工具完成两件事：1) 新建两个专家机器人：一个叫「代码审查」（handle 设为 code-review，职责是 Go 代码质量审查），一个叫「安全审计」（handle 设为 sec-audit，职责是鉴权与安全审计），provider 都用 " + provider + "；2) 创建一个名为「发版评审群」的群聊，members 包含 @code-review 和 @sec-audit，routingMode 设为 all，并传入 initialMessage 让两位专家各自用一句简短中文给出 Webhook 验签的关键建议。完成后用一句中文汇总你创建的机器人和群聊名称。"
	app.Type("id:bot-chat-input", prompt)
	app.Press("id:bot-chat-send-btn")

	// Confirm the Primary Bot autonomously created both specialists AND the group chat!
	app.WaitFor("id:sidebar-bot-code-review", 120*time.Second)
	app.WaitFor("id:sidebar-bot-sec-audit", 120*time.Second)

	var createdGroup protocol.BotGroup
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		groups, err := cl.ListBotGroups(ctx)
		if err == nil && len(groups) > 0 {
			createdGroup = groups[0]
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if createdGroup.ID == "" {
		t.Fatalf("expected Primary Bot (%s) to autonomously create a group chat, found 0 groups", provider)
	}
	app.WaitFor("id:sidebar-bot-group-"+createdGroup.ID, 10*time.Second)
	// Wait for the Primary Bot's own turn to finish so its final Chinese summary is visible in the screenshot.
	app.WaitForGone("id:bot-home-stop-btn", 60*time.Second)
	app.Settle()
	app.Screenshot(shotPrefix + "/01-primary-bot-created-group")

	// Click into the autonomously created group chat and verify BOTH specialists' live replies appear!
	app.Press("id:sidebar-bot-group-" + createdGroup.ID)
	app.WaitFor("id:bot-group-screen", 5*time.Second)
	waitForBotGroupReplies(t, cl, createdGroup.ID, 240*time.Second, "code-review", "sec-audit")
	app.WaitForGone("id:bot-group-live-turns", 60*time.Second)
	app.Settle()
	app.Screenshot(shotPrefix + "/02-autonomous-group-discussion")
}

// waitForBotGroupReplies waits until every bot handle has posted a non-empty reply in the group. A text match on the transcript is not enough: the bots' names also appear in the owner's own message and in the live-turn placeholders.
func waitForBotGroupReplies(t *testing.T, cl *client.Client, groupID string, timeout time.Duration, handles ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	for {
		msgs, err := cl.ListBotGroupMessages(ctx, groupID, 200)
		missing := slices.DeleteFunc(slices.Clone(handles), func(h string) bool {
			return slices.ContainsFunc(msgs, func(m protocol.BotGroupMessage) bool {
				return m.SenderType == "bot" && m.SenderHandle == h && strings.TrimSpace(m.Content) != ""
			})
		})
		if err == nil && len(missing) == 0 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("no reply in group %s from %v (last error %v)", groupID, missing, err)
		case <-time.After(500 * time.Millisecond):
		}
	}
}
