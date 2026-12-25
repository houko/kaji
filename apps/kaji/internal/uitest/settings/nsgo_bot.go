//go:build !js

package settings

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/providers/nsgobottest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NSGoBotSetup: an NSGo Bot is added from the catalog, which opens its connection. Saving the address and the access code shows the bot's model without the code ever coming back to the app, and a chat shows what the bot does on its computer.
func NSGoBotSetup(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", t.TempDir())
	bot := nsgobottest.Start(t, func(b *nsgobottest.Bot, turn, _ string) {
		b.Run(turn, "s1", "List the photos", "42 photos")
		b.Say(turn, "s2", "There are 42 photos in the album.")
		b.Finish(turn, "")
	})
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
	fixture.OpenSettingsSection(app, "providers")
	app.WaitFor("id:provider-status-kaji", 5*time.Second)
	if app.Exists("id:provider-detail-nsgo-bot") {
		t.Fatal("NSGo Bot is listed before anybody added it")
	}
	app.Press("id:acp-catalog-open")
	app.WaitFor("id:acp-catalog-filter", 3*time.Second)
	app.Type("id:acp-catalog-filter", "nsgo")
	app.WaitFor("id:acp-catalog-add-nsgo-bot", 5*time.Second)
	app.Settle()
	app.Screenshot("nsgo-bot/catalog")
	app.Press("id:acp-catalog-add-nsgo-bot")
	app.WaitFor("id:provider-detail-dialog >> id:nsgo-bot-address", 5*time.Second)
	if app.Exists("id:provider-check-update-btn") {
		t.Fatal("the bot offers to check its CLI for updates")
	}
	app.Type("id:nsgo-bot-address", bot.Host)
	if app.Enabled("id:nsgo-bot-save") {
		t.Fatal("a connection without an access code can be saved")
	}
	app.Settle()
	app.Screenshot("nsgo-bot/setup")
	app.Type("id:nsgo-bot-access", bot.Access())
	app.Press("id:nsgo-bot-save")
	app.WaitFor("id:provider-model-studio-large", 10*time.Second)
	if app.Exists("id:provider-detail-dialog >> text:studio-large") {
		t.Fatal("the settings show the ID of the bot's model, which says nothing")
	}
	if got := app.Find("id:nsgo-bot-access").Text; got != "" {
		t.Fatal("the access code stays in the form after it was saved")
	}
	app.Settle()
	app.Screenshot("nsgo-bot/connected")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), "fingerprint") {
		t.Fatal("the daemon sent the access code back to a client")
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Photos"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: protocol.NSGoBotProviderID}, Prompt: "How many photos are there?"}); err != nil {
		t.Fatal(err)
	}
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
	app.Press("id:btn-settings-back")
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("text:There are 42 photos in the album.", 15*time.Second)
	app.Settle()
	app.Screenshot("nsgo-bot/chat")
	if got := bot.Prompts(); len(got) != 1 || got[0] != "How many photos are there?" {
		t.Fatalf("the bot got %q, want only the user's message", got)
	}
}
