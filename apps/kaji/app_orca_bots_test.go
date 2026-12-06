//go:build !js

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
)

func TestKajiOrcaBotsEndToEndUI(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := dialTestDaemon(t, d)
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
		return RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil))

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
	app.WaitFor("id:bot-home-session-card", 5*time.Second)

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
	app.ScrollIntoView("id:bot-skill-slug")
	app.Type("id:bot-skill-slug", "rollback-check")
	app.Type("id:bot-skill-content", "Verify database migrations have down scripts.")
	app.Key("Return")
	app.WaitFor("id:bot-skill-delete-rollback-check", 5*time.Second)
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
	app.WaitFor("id:bot-group-messages >> text:Hey @triage please check the flaky test", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/06-bot-group")

	// 8. Settings -> Bots: capture Settings, disable Bots (hides sidebar without deleting folder), then re-enable.
	app.Press("id:nav-settings")
	app.WaitFor("id:settings-nav-bots", 5*time.Second)
	app.Press("id:settings-nav-bots")
	app.WaitFor("id:settings-bots-enabled-switch", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/07-settings-bots")
	app.Press("id:settings-bots-enabled-switch")
	app.WaitForGone("id:sidebar-bots-section", 5*time.Second)
	if _, err := os.Stat(prBot.Dir); err != nil {
		t.Fatalf("disabling bots in Settings must keep bot folder on disk (%s): %v", prBot.Dir, err)
	}
	app.Press("id:settings-bots-enabled-switch")
	app.WaitFor("id:sidebar-bots-section", 5*time.Second)

	// 9. Scratch tab screenshot.
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.Press("id:new-bot-tab-scratch")
	app.WaitFor("id:new-bot-name", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/08-new-bot-scratch")
}

func TestKajiOrcaBotsChineseDarkVisual(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := dialTestDaemon(t, d)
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
		return RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))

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
	app.Settle()
	app.Screenshot("orca-bots/zh-dark-05-access")

	app.Press("id:nav-settings")
	app.WaitFor("id:settings-nav-bots", 5*time.Second)
	app.Press("id:settings-nav-bots")
	app.WaitFor("id:settings-bots-enabled-switch", 5*time.Second)
	app.Settle()
	app.Screenshot("orca-bots/zh-dark-06-settings")
}

func TestKajiOrcaBotsJapaneseAndMobileVisual(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := dialTestDaemon(t, d)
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
		return RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"ja"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	jaApp.WaitFor("id:sidebar-bot-pr-review", 10*time.Second)
	jaApp.Press("id:sidebar-bot-pr-review")
	jaApp.WaitFor("id:bot-workspace", 5*time.Second)
	jaApp.Settle()
	jaApp.Screenshot("orca-bots/ja-01-bot-home")

	// 2. Compact mobile phone layout (390x844) in dark zh-Hans
	mob := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	mob.WaitFor("id:tab-spaces", 10*time.Second)
	mob.Press("id:tab-spaces")
	mob.WaitFor("id:sidebar-bot-pr-review", 10*time.Second)
	mob.Press("id:sidebar-bot-pr-review")
	mob.WaitFor("id:bot-workspace", 5*time.Second)
	mob.Settle()
	mob.Screenshot("orca-bots/mobile-01-bot-home")

	mob.Press("id:bot-tab-access")
	mob.WaitFor("id:bot-access-tab", 5*time.Second)
	mob.Settle()
	mob.Screenshot("orca-bots/mobile-02-bot-access")

	mob.Press("id:tab-more")
	mob.WaitFor("id:more-bots", 5*time.Second)
	mob.Settle()
	mob.Screenshot("orca-bots/mobile-03-more")
}
