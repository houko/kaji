//go:build !js

package acceptance

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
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

// acceptBotsWait polls the daemon until cond holds, failing the test after timeout.
func acceptBotsWait(t *testing.T, app *nsgotest.App, what string, cond func(ctx context.Context) bool) {
	t.Helper()
	ok := fixture.Poll(10*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		done := cond(ctx)
		cancel()
		if done {
			return true
		}
		app.Advance(100 * time.Millisecond)
		app.Settle()
		return false
	})
	if !ok {
		t.Fatalf("daemon never reached: %s", what)
	}
}

func acceptBot(t *testing.T, cl *client.Client, handle string) protocol.Bot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := cl.GetBot(ctx, handle)
	if err != nil {
		t.Fatalf("get bot %s: %v", handle, err)
	}
	return b
}

func acceptBotItems(t *testing.T, cl *client.Client, botID string) []protocol.BotItem {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{BotID: botID, IncludeClosed: true})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// AcceptBots walks every Bots surface end to end against a real daemon running the demo provider: the empty hub, the New Bot dialog (scratch, templates, import), the bot workspace header and its four tabs, group chat with mentions and replies, and Settings > Bots.
func AcceptBots(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	// ---- Empty hub ----
	app.WaitFor("id:sidebar-bots-section", 10*time.Second)
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "Bots")
	app.Key("enter")
	app.WaitFor("id:screen-bots", 5*time.Second)
	app.WaitFor("id:bots-empty-state", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/01-empty-hub")

	app.Press("id:bots-empty-import-btn")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:bot-import-dir", 5*time.Second)
	app.Key("Escape")
	app.WaitForGone("id:new-bot-dialog", 5*time.Second)

	// ---- New bot: scratch ----
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.Press("id:new-bot-tab-scratch")
	app.WaitFor("id:new-bot-name", 5*time.Second)
	// An empty name must not create anything.
	app.Press("id:new-bot-create-submit")
	app.Settle()
	app.WaitFor("id:new-bot-dialog", time.Second)
	// The provider picker shows once the daemon's providers have loaded.
	app.WaitFor("id:new-bot-provider", 5*time.Second)
	app.Press("id:new-bot-provider")
	app.Press("role:option >> text:/Demo/")
	app.Type("id:new-bot-name", "Release Captain")
	app.Type("id:new-bot-handle", "captain")
	app.Type("id:new-bot-purpose", "Coordinates release trains and sign-offs")
	app.Settle()
	app.Screenshot("accept-bots/02-new-bot-scratch")
	app.Press("id:new-bot-create-submit")
	app.WaitForGone("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:sidebar-bot-captain", 5*time.Second)
	app.WaitFor("id:bot-header >> text:Release Captain", 5*time.Second)
	captain := acceptBot(t, cl, "captain")
	if captain.Provider != "demo" {
		t.Fatalf("scratch bot provider = %q, want demo", captain.Provider)
	}
	if captain.Purpose != "Coordinates release trains and sign-offs" {
		t.Fatalf("scratch bot purpose = %q", captain.Purpose)
	}

	// ---- New bot: templates with category filter ----
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.Press("id:new-bot-tab-templates")
	app.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
	app.Press("id:bot-template-cat-releases")
	app.WaitForGone("id:bot-template-card-pr-review", 5*time.Second)
	app.WaitFor("id:bot-template-card-release-notes", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/03-new-bot-templates-releases")
	app.Press("id:bot-template-cat-coding")
	app.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
	// Run every bot turn on the local demo provider, never a real agent CLI.
	app.Press("id:new-bot-provider")
	app.Press("role:option >> text:/Demo/")
	app.Press("id:bot-template-use-pr-review")
	app.WaitForGone("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:sidebar-bot-pr-review", 5*time.Second)
	prBot := acceptBot(t, cl, "pr-review")
	if prBot.Provider != "demo" {
		t.Fatalf("template bot provider = %q, want demo", prBot.Provider)
	}

	// ---- New bot: import, re-scanning a second folder before applying ----
	importA := t.TempDir()
	_ = os.WriteFile(filepath.Join(importA, "SOUL.md"), []byte("# Alpha Helper\nAlpha soul.\n"), 0o644)
	importB := filepath.Join(t.TempDir(), "beta-helper")
	_ = os.MkdirAll(importB, 0o755)
	_ = os.WriteFile(filepath.Join(importB, "SOUL.md"), []byte("# Beta Helper\nKeep release checklists crisp.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(importB, ".env"), []byte("API_TOKEN=secret-do-not-import\n"), 0o600)
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.Press("id:new-bot-tab-import")
	app.WaitFor("id:bot-import-dir", 5*time.Second)
	app.Type("id:bot-import-dir", importA)
	app.Press("id:bot-import-scan-btn")
	app.WaitFor("id:bot-import-preview", 5*time.Second)
	app.Clear("id:bot-import-dir")
	app.Type("id:bot-import-dir", importB)
	app.Press("id:bot-import-scan-btn")
	app.WaitFor("id:bot-import-preview >> text:/beta/i", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/04-new-bot-import-preview")
	app.Press("id:new-bot-provider")
	app.Press("role:option >> text:/Demo/")
	app.Press("id:bot-import-apply-btn")
	app.WaitForGone("id:new-bot-dialog", 5*time.Second)
	acceptBotsWait(t, app, "imported bot comes from the second scanned folder", func(ctx context.Context) bool {
		bots, err := cl.ListBots(ctx)
		if err != nil {
			return false
		}
		for _, b := range bots {
			if strings.Contains(strings.ToLower(b.Name+b.Handle), "beta") {
				return b.Provider == "demo"
			}
		}
		return false
	})

	// ---- Bot home: header, pause/resume, look around, chat, worker ----
	app.Press("id:sidebar-bot-pr-review")
	app.WaitFor("id:bot-workspace", 5*time.Second)
	app.WaitFor("id:bot-header-provider-badge", 5*time.Second)
	app.Press("id:bot-pause-toggle-btn")
	app.WaitFor("id:bot-paused-badge", 5*time.Second)
	app.WaitFor("id:bot-pause-toggle-btn >> text:Resume", 5*time.Second)
	acceptBotsWait(t, app, "bot paused", func(ctx context.Context) bool {
		b, err := cl.GetBot(ctx, "pr-review")
		return err == nil && b.Paused
	})
	app.Settle()
	app.Screenshot("accept-bots/05-bot-home-paused")
	app.Press("id:bot-pause-toggle-btn")
	app.WaitForGone("id:bot-paused-badge", 5*time.Second)

	// Look Around turns planned items into suggestions.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, title := range []string{"Audit retry limits", "Refresh CODEOWNERS"} {
		if _, err := cl.UpsertBotItem(ctx, protocol.BotItem{BotID: prBot.ID, Title: title, Status: protocol.BotItemPlanned}); err != nil {
			t.Fatal(err)
		}
	}
	app.Press("id:bot-look-around-btn")
	// While the read-only LLM pass runs (tens of seconds) the busy button names what it is doing instead of showing a bare spinner.
	app.WaitFor("id:bot-look-around-btn >> role:progressbar", 5*time.Second)
	app.WaitFor("id:bot-look-around-btn >> text:Looking around…", 5*time.Second)
	app.WaitFor("id:bot-suggestions-section >> text:Accept >> nth=0", 60*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/05b-bot-home-looking-around")
	// One bot's scan must not mark another bot's Look Around busy.
	app.Press("id:sidebar-bot-captain")
	app.WaitFor("id:bot-header >> text:Release Captain", 5*time.Second)
	if app.Exists("id:bot-look-around-btn >> role:progressbar") {
		t.Fatal("Look Around of @pr-review shows as busy on @captain")
	}
	app.Press("id:sidebar-bot-pr-review")
	app.WaitFor("id:bot-header >> text:Pull request review", 5*time.Second)
	app.WaitUntil(60*time.Second, func() bool { return !app.Exists("id:bot-look-around-btn >> role:progressbar") })
	sugs, err := cl.ListBotSuggestions(ctx, prBot.ID, false)
	if err != nil || len(sugs) == 0 {
		t.Fatalf("look around produced no suggestions: %v", err)
	}
	app.Settle()
	app.Screenshot("accept-bots/06-bot-home-suggestions")
	app.Press("id:bot-suggestion-accept-" + sugs[0].ID)
	app.WaitForGone("id:bot-suggestion-"+sugs[0].ID, 5*time.Second)
	if len(sugs) > 1 {
		app.Press("id:bot-suggestion-dismiss-" + sugs[1].ID)
		app.WaitForGone("id:bot-suggestion-"+sugs[1].ID, 5*time.Second)
	}
	acceptBotsWait(t, app, "accepted suggestion moves its item in progress", func(ctx context.Context) bool {
		return slices.ContainsFunc(acceptBotItems(t, cl, prBot.ID), func(it protocol.BotItem) bool { return it.Status == protocol.BotItemInProgress })
	})
	// Pausing, scanning and accepting touched @pr-review, and accepting refreshed the list from the daemon (most recently updated first); the sidebar still lists bots in creation order.
	// The refresh lands asynchronously: wait until the app holds the daemon's list in the daemon's order.
	listed := func(bots []protocol.Bot) string {
		var b strings.Builder
		for _, bot := range bots {
			b.WriteString(bot.ID + "@" + bot.UpdatedAt.String() + " ")
		}
		return b.String()
	}
	daemonBots := func() string {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bots, err := cl.ListBots(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return listed(bots)
	}
	var appBots atomic.Value
	app.WaitUntil(10*time.Second, func() bool {
		app.Post(func() { appBots.Store(listed(st.Bots.Bots.GetUntracked())) })
		app.Settle()
		got, _ := appBots.Load().(string)
		return got == daemonBots()
	})
	if !strings.HasPrefix(daemonBots(), prBot.ID+"@") {
		t.Fatalf("the daemon does not list the most recently updated bot first: %s", daemonBots())
	}
	sidebarY := func(handle string) core.Points { return app.Find("id:sidebar-bot-" + handle).Frame.Origin.Y }
	if !(sidebarY("captain") < sidebarY("pr-review") && sidebarY("pr-review") < sidebarY("beta-helper")) {
		t.Fatalf("sidebar bots not in creation order: captain=%.0f pr-review=%.0f beta-helper=%.0f", sidebarY("captain"), sidebarY("pr-review"), sidebarY("beta-helper"))
	}

	app.Type("id:bot-chat-input", "Summarize open PRs")
	app.Press("id:bot-chat-send-btn")
	app.WaitFor("id:bot-home-session-card", 10*time.Second)
	app.WaitFor("id:bot-chat-new-btn", 10*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/07-bot-home-chat")

	app.Press("id:bot-worker-toggle-btn")
	app.WaitFor("id:bot-worker-panel", 5*time.Second)
	// The panel's submit is not a second "Delegate worker" next to the toggle that opened it.
	if n := len(app.Query("id:bot-home-tab >> text:Delegate worker")); n != 1 {
		t.Fatalf("%d \"Delegate worker\" labels with the worker panel open, want 1", n)
	}
	app.WaitFor("id:bot-worker-spawn-btn >> text:Start", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/08-bot-home-worker-panel")
	app.Press("id:bot-worker-toggle-btn")
	app.WaitForGone("id:bot-worker-panel", 5*time.Second)
	app.Press("id:bot-worker-toggle-btn")
	app.Type("id:bot-worker-prompt", "List flaky tests")
	app.Press("id:bot-worker-spawn-btn")
	app.WaitForGone("id:bot-worker-panel", 5*time.Second)
	app.WaitFor("id:bot-active-workers", 10*time.Second)

	// ---- Items tab ----
	app.Press("id:bot-tab-items")
	app.WaitFor("id:bot-items-tab", 5*time.Second)
	app.Type("id:bot-item-new-title", "Draft rollout plan")
	app.Press("id:bot-item-new-status")
	app.Press("role:option >> text:Planned")
	app.Press("id:bot-item-create-btn")
	var planned protocol.BotItem
	acceptBotsWait(t, app, "new planned item", func(ctx context.Context) bool {
		for _, it := range acceptBotItems(t, cl, prBot.ID) {
			if it.Title == "Draft rollout plan" {
				planned = it
				return it.Status == protocol.BotItemPlanned
			}
		}
		return false
	})
	app.WaitFor("id:bot-item-"+planned.ID, 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/09-bot-items")
	app.Press("id:bot-item-close-" + planned.ID)
	acceptBotsWait(t, app, "item closed", func(ctx context.Context) bool {
		for _, it := range acceptBotItems(t, cl, prBot.ID) {
			if it.ID == planned.ID {
				return it.Status == protocol.BotItemClosed
			}
		}
		return false
	})
	app.WaitForGone("id:bot-item-close-"+planned.ID, 5*time.Second)
	app.Press("id:bot-item-delete-" + planned.ID)
	app.WaitForGone("id:bot-item-"+planned.ID, 5*time.Second)
	acceptBotsWait(t, app, "item deleted", func(ctx context.Context) bool {
		return !slices.ContainsFunc(acceptBotItems(t, cl, prBot.ID), func(it protocol.BotItem) bool { return it.ID == planned.ID })
	})

	// ---- Memory & soul tab ----
	app.Press("id:bot-tab-memory")
	app.WaitFor("id:bot-memory-tab", 5*time.Second)
	app.Type("id:bot-memory-editor", "# Memory\n- Prefer small PRs\n")
	app.Press("id:bot-memory-save-btn")
	acceptBotsWait(t, app, "memory saved", func(ctx context.Context) bool {
		m, err := cl.GetBotMemory(ctx, prBot.ID)
		return err == nil && strings.Contains(m.Memory, "Prefer small PRs")
	})
	app.ScrollIntoView("id:bot-topic-slug")
	app.Type("id:bot-topic-slug", "release-policy")
	app.Type("id:bot-topic-content", "No Friday deploys.")
	// The topic's Save sits in the bottom-right corner, under Look Around's toast that never times out by itself under -target.
	fixture.ExpireToasts(app)
	app.Press("id:bot-topic-save-btn")
	app.WaitFor("id:bot-topic-delete-release-policy", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/10-bot-memory")
	app.Press("id:bot-topic-delete-release-policy")
	app.WaitForGone("id:bot-topic-delete-release-policy", 5*time.Second)

	// ---- Settings & access tab ----
	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-access-tab", 5*time.Second)
	app.Clear("id:bot-edit-name")
	app.Type("id:bot-edit-name", "PR Gatekeeper")
	app.Clear("id:bot-edit-purpose")
	app.Type("id:bot-edit-purpose", "Reviews every PR before merge")
	// Another bot changing while the profile is being edited must not wipe the unsaved drafts.
	paused := true
	if _, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: captain.ID, Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	// The captain sidebar row gains its pause icon (a second view in its trailing group) once the change event lands.
	app.WaitUntil(5*time.Second, func() bool {
		row := app.Find("id:sidebar-bot-captain")
		return len(row.Children) == 2 && len(row.Children[1].Children) > 0
	})
	if got := app.Find("id:bot-edit-name").Text; got != "PR Gatekeeper" {
		t.Fatalf("unsaved name draft reset to %q after another bot changed", got)
	}
	app.Press("id:bot-edit-profile-save")
	acceptBotsWait(t, app, "profile saved", func(ctx context.Context) bool {
		b, err := cl.GetBot(ctx, "pr-review")
		return err == nil && b.Name == "PR Gatekeeper" && b.Purpose == "Reviews every PR before merge"
	})
	app.WaitFor("id:bot-header >> text:PR Gatekeeper", 5*time.Second)
	app.Press("id:bot-connector-kind")
	app.Press("role:option >> text:Telegram")
	app.WaitFor("id:bot-connector-token", 5*time.Second)
	if !app.Find("id:bot-connector-add-btn").Props.Disabled {
		t.Fatal("a Telegram connector can be added without a token")
	}
	app.Screenshot("accept-bots/11-bot-telegram")
	app.Press("id:bot-connector-kind")
	app.Press("role:option >> text:Feishu")
	app.WaitFor("id:bot-connector-app-needs", 5*time.Second)
	app.Type("id:bot-connector-token", "secret")
	if !app.Find("id:bot-connector-add-btn").Props.Disabled {
		t.Fatal("a Feishu connector can be added without the ID of its app")
	}
	app.Type("id:bot-connector-app", "cli_1")
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:bot-connector-add-btn").Props.Disabled })
	app.Screenshot("accept-bots/11b-bot-feishu")
	app.Clear("id:bot-connector-app")
	app.Clear("id:bot-connector-token")
	app.Press("id:bot-connector-kind")
	app.Press("role:option >> text:Webhook")
	app.WaitForGone("id:bot-connector-token", 5*time.Second)
	app.Press("id:bot-connector-add-btn")
	var hook protocol.BotConnector
	// The pr-review template already brings a GitHub connector, so find the webhook one by kind.
	findHook := func(ctx context.Context) (protocol.BotConnector, bool) {
		cs, err := cl.ListBotConnectors(ctx, prBot.ID)
		if err != nil {
			return protocol.BotConnector{}, false
		}
		i := slices.IndexFunc(cs, func(c protocol.BotConnector) bool { return c.Kind == protocol.BotConnectorWebhook })
		if i < 0 {
			return protocol.BotConnector{}, false
		}
		return cs[i], true
	}
	acceptBotsWait(t, app, "webhook connector added", func(ctx context.Context) bool {
		var ok bool
		hook, ok = findHook(ctx)
		return ok
	})
	app.WaitFor("id:bot-connector-rotate-"+hook.ID, 5*time.Second)
	app.Press("id:bot-connector-enabled-" + hook.ID)
	if app.Find("id:bot-connector-enabled-"+hook.ID).Props.Checked == hook.Enabled {
		t.Fatal("connector switch did not move on the press")
	}
	acceptBotsWait(t, app, "webhook connector enabled toggled", func(ctx context.Context) bool {
		c, ok := findHook(ctx)
		return ok && c.Enabled != hook.Enabled
	})
	app.Type("id:bot-access-principal", "U-TEAM-1")
	app.Press("id:bot-access-add-btn")
	app.WaitFor("id:bot-who-can-ask-section >> text:/U-TEAM-1/", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/11-bot-access")
	app.Press("id:bot-connector-delete-" + hook.ID)
	app.WaitForGone("id:bot-connector-row-"+hook.ID, 5*time.Second)
	app.Press("id:bot-keep-only-me-btn")
	app.WaitFor("id:bot-who-can-ask-empty", 5*time.Second)

	// ---- Group chat ----
	app.Press("id:sidebar-bots-new-group")
	app.WaitFor("id:new-bot-group-dialog", 5*time.Second)
	app.Type("id:new-bot-group-name", "Ship Room")
	app.Press("id:bot-group-member-captain")
	app.Press("id:bot-group-member-pr-review")
	app.Settle()
	app.Screenshot("accept-bots/12-new-group")
	app.Press("id:new-bot-group-submit")
	app.WaitForGone("id:new-bot-group-dialog", 5*time.Second)
	app.WaitFor("id:bot-group-screen", 5*time.Second)
	app.Press("id:bot-group-mention-captain")
	app.Type("id:bot-group-composer", "please draft the release notes")
	fixture.ExpireToasts(app)
	app.Press("id:bot-group-send-btn")
	app.WaitFor("id:bot-group-messages >> text:/please draft the release notes/ >> nth=0", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/13-group-chat")
	groups, err := cl.ListBotGroups(ctx)
	if err != nil || len(groups) != 1 || len(groups[0].MemberBotIDs) != 2 {
		t.Fatalf("group not persisted with both members: %+v %v", groups, err)
	}
	group := groups[0]

	// Group tabs.
	app.Press("id:bot-group-tab-work")
	app.WaitFor("id:bot-group-work-tab", 5*time.Second)
	app.Press("id:bot-group-tab-memory")
	app.WaitFor("id:bot-group-memory-tab", 5*time.Second)
	app.Type("id:bot-group-memory-editor", "Release train every Tuesday.")
	app.Press("id:bot-group-memory-save")
	acceptBotsWait(t, app, "group memory saved", func(ctx context.Context) bool {
		m, err := cl.GetBotGroupMemory(ctx, group.ID)
		return err == nil && strings.Contains(m.SharedMemory, "Release train every Tuesday.")
	})
	app.Settle()
	app.Screenshot("accept-bots/13b-group-memory")
	app.Press("id:bot-group-tab-settings")
	app.WaitFor("id:bot-group-members-panel", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/13c-group-settings")
	app.Press("id:bot-group-tab-chat")
	app.WaitFor("id:bot-group-composer", 5*time.Second)

	// Clearing the chat asks first; Cancel keeps the history.
	app.Press("id:bot-group-clear-btn")
	app.WaitFor("id:bot-group-confirm-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/13d-group-clear-confirm")
	app.Press("id:bot-group-confirm-dialog >> text:Cancel")
	app.WaitForGone("id:bot-group-confirm-dialog", 5*time.Second)
	app.WaitFor("id:bot-group-messages >> text:/please draft the release notes/ >> nth=0", 5*time.Second)
	app.Press("id:bot-group-clear-btn")
	app.Press("id:bot-group-confirm-btn")
	acceptBotsWait(t, app, "group history cleared", func(ctx context.Context) bool {
		msgs, err := cl.ListBotGroupMessages(ctx, group.ID, 50)
		return err == nil && !slices.ContainsFunc(msgs, func(m protocol.BotGroupMessage) bool {
			return strings.Contains(m.Content, "please draft the release notes")
		})
	})
	// Clearing stops and archives the member sessions first, which can take longer than the UI wait under load.
	app.WaitForGone("id:bot-group-messages >> text:/please draft the release notes/", 5*time.Second)

	// Deleting the group asks first.
	app.Press("id:bot-group-delete-btn")
	app.WaitFor("id:bot-group-confirm-dialog >> text:Delete Ship Room?", 5*time.Second)
	app.Press("id:bot-group-confirm-btn")
	acceptBotsWait(t, app, "group deleted", func(ctx context.Context) bool {
		gs, err := cl.ListBotGroups(ctx)
		return err == nil && len(gs) == 0
	})
	// Deleting stops and archives the member sessions first, as clearing does.
	app.WaitForGone("id:sidebar-bot-group-"+group.ID, 5*time.Second)

	// ---- Settings > Bots ----
	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "bots")
	app.WaitFor("id:settings-bots-enabled-switch", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/14-settings-bots")

	// ---- Delete bot from header ----
	fixture.LeaveSettings(app)
	app.Press("id:sidebar-bot-captain")
	app.WaitFor("id:bot-header >> text:Release Captain", 5*time.Second)
	app.Press("id:bot-delete-btn")
	app.WaitFor("id:bot-delete-dialog >> text:Delete Release Captain?", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-bots/15-delete-bot-confirm")
	app.Key("Escape")
	app.WaitForGone("id:bot-delete-dialog", 5*time.Second)
	acceptBot(t, cl, "captain")
	app.Press("id:bot-delete-btn")
	app.Press("id:bot-delete-confirm")
	app.WaitForGone("id:sidebar-bot-captain", 5*time.Second)
	acceptBotsWait(t, app, "bot deleted", func(ctx context.Context) bool {
		_, err := cl.GetBot(ctx, "captain")
		return err != nil
	})
	if _, err := os.Stat(captain.Dir); err != nil {
		t.Fatalf("deleting a bot must keep its folder (%s): %v", captain.Dir, err)
	}
}
