//go:build !js

package main

import (
	"context"
	"os"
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

	// Seed a second bot so group collaboration can include multiple bots.
	triage, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:     "Bug Triage",
		Handle:   "triage",
		Purpose:  "Triage bugs",
		Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}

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

	// 2. Open New Bot modal and create a bot from one of the 24 built-in templates.
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
	app.Press("id:bot-template-use-pr-review")
	app.WaitForGone("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:sidebar-bot-pr-review", 5*time.Second)
	app.WaitFor("id:bot-workspace", 5*time.Second)
	app.WaitFor("id:bot-header >> text:Pull request review", 5*time.Second)

	// 3. Create a Needs You item with suggested replies on the PR Review bot and click a suggested reply chip.
	prBot, err := cl.GetBot(ctx, "pr-review")
	if err != nil {
		t.Fatal(err)
	}
	item, err := cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:            prBot.ID,
		Title:            "Confirm merge window",
		Summary:          "Ready to merge after CI passes?",
		Status:           protocol.BotItemNeedsYou,
		SuggestedReplies: []string{"Approve merge", "Hold until Monday"},
	})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:bot-item-"+item.ID, 5*time.Second)
	app.Press("id:bot-item-reply-chip-" + item.ID + "-0")
	app.WaitForGone("id:bot-needs-you-section >> id:bot-item-"+item.ID, 5*time.Second)

	// 4. Seed a planned item, run Look Around, and verify the surfaced suggestion renders.
	if _, err := cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:   prBot.ID,
		Title:   "Audit timeout retries",
		Summary: "Verify exponential backoff limits",
		Status:  protocol.BotItemPlanned,
	}); err != nil {
		t.Fatal(err)
	}
	app.Press("id:bot-look-around-btn")
	app.WaitFor("id:bot-suggestions-section >> text:Accept", 10*time.Second)

	// 5. Switch to Memory & Soul tab, save memory, verify Undo restores it.
	app.Press("id:bot-tab-memory")
	app.WaitFor("id:bot-memory-tab", 5*time.Second)
	app.Type("id:bot-memory-editor", "# Memory\n- Always verify rollback scripts\n")
	app.Press("id:bot-memory-save-btn")
	app.WaitFor("id:bot-memory-undo-btn", 5*time.Second)
	app.Press("id:bot-memory-undo-btn")
	app.WaitForGone("id:bot-memory-undo-btn", 5*time.Second)

	// 6. Switch to Connectors & Access tab, add Who Can Ask rule, click Keep only me.
	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-access-tab", 5*time.Second)
	app.Type("id:bot-access-principal", "U-TEAM-1")
	app.Type("id:bot-access-name", "Dana")
	app.Press("id:bot-access-add-btn")
	app.WaitFor("id:bot-who-can-ask-section >> text:U-TEAM-1", 5*time.Second)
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
	app.Type("id:bot-group-composer", "Hey @triage please check the flaky test")
	app.Press("id:bot-group-send-btn")
	app.WaitFor("id:bot-group-screen >> text:Hey @triage please check the flaky test", 5*time.Second)

	// 8. Disable Bots in Settings -> Bots: hides sidebar section without deleting bot folder on disk.
	app.Press("id:nav-settings")
	app.WaitFor("id:settings-nav-bots", 5*time.Second)
	app.Press("id:settings-nav-bots")
	app.WaitFor("id:settings-bots-enabled-switch", 5*time.Second)
	app.Press("id:settings-bots-enabled-switch")
	app.WaitForGone("id:sidebar-bots-section", 5*time.Second)
	if _, err := os.Stat(prBot.Dir); err != nil {
		t.Fatalf("disabling bots in Settings must keep bot folder on disk (%s): %v", prBot.Dir, err)
	}
	// Toggle back on and confirm sidebar Bots section returns.
	app.Press("id:settings-bots-enabled-switch")
	app.WaitFor("id:sidebar-bots-section", 5*time.Second)
}
