//go:build !js

package mobile

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileWork gives work to people on a phone: Compose keeps what was typed while its recipient changes and opens the order the host took, Team lists the company by department and leads to a person, a bot and a group, a bot's permission is answered on its page, and somebody new is hired. The same pages then show in Japanese on the narrowest phone in light colors.
func MobileWork(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir(), Name: "harbor"}); err != nil {
		t.Fatal(err)
	}
	ken, err := cl.Employ(ctx, protocol.StudioEmployee{Name: "Ken", Skill: "Session handling", Room: "engineering", Look: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Employ(ctx, protocol.StudioEmployee{Name: "Luna", Skill: "Calendar design", Room: "design", Look: 2}); err != nil {
		t.Fatal(err)
	}
	var bots []string
	for _, name := range []string{"Reviewer", "Watcher"} {
		b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: name, Handle: strings.ToLower(name), Purpose: name + " of the harbor", Provider: "demo"})
		if err != nil {
			t.Fatal(err)
		}
		bots = append(bots, b.ID)
	}
	group, err := cl.UpsertBotGroup(ctx, protocol.BotGroup{Name: "Release room", MemberBotIDs: bots})
	if err != nil {
		t.Fatal(err)
	}
	start := func(size core.Size, storage nsgotest.Option) *nsgotest.App {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(core.IdiomPhone), storage)
		app.WaitFor("id:tab-bar", 8*time.Second)
		// Nothing can be started before the phone has reached its host.
		app.WaitUntil(8*time.Second, func() bool { return !app.Find("id:compose-key").Props.Disabled })
		return app
	}
	person := "id:team-person-" + ken.ID

	// 1. The text stays while the recipient changes, and the practice folder takes an order without a check.
	app := start(core.Size{Width: 390, Height: 844}, fixture.EnglishStorage(nil))
	app.Press("id:compose-key")
	app.Type("id:home-dispatch-input", "Plan the calendar")
	app.WaitFor("id:compose-to-staff-"+ken.ID, 5*time.Second)
	app.Press("id:compose-to-staff-" + ken.ID)
	// Ken has no bot to lead with, so his department gets the order.
	app.WaitFor("id:home-dispatch-send >> text:Give to 1F · Interactive demos", 3*time.Second)
	if got := app.Find("id:home-dispatch-input").Text; got != "Plan the calendar" {
		t.Fatalf("the text after another recipient: %q", got)
	}
	app.Settle()
	app.Screenshot("work/compose")
	app.Press("id:compose-options")
	app.WaitFor("id:studio-order-form", 3*time.Second)
	app.Settle()
	app.Screenshot("work/compose-options")
	app.Back()
	app.WaitForGone("id:studio-order-form", 3*time.Second)
	app.Press("id:home-project")
	app.Press("id:studio-practice")
	app.WaitForGone("id:studio-practice", 3*time.Second)
	app.Press("id:compose-find")
	app.Type("id:compose-find-field", "Lu")
	app.WaitForGone("id:compose-found-staff-"+ken.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("work/compose-find")
	app.Press("id:compose-find-field-close")
	app.WaitUntil(6*time.Second, func() bool { return app.Enabled("id:home-dispatch-send") })
	app.Press("id:home-dispatch-send")
	app.WaitFor("id:studio-order", 10*time.Second)
	app.WaitForGone("id:home-dispatch-input", 3*time.Second)
	app.WaitFor("id:studio-accept", 20*time.Second)
	app.Settle()
	app.Screenshot("work/order")
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:tab-bar", 4*time.Second)

	// 2. Team has everyone in their department, and its tiles lead to the orders, the groups and the operations.
	fixture.PressMobileTab(app, "tab-team")
	app.WaitFor(person, 6*time.Second)
	for _, id := range append([]string{"team-orders", "team-groups", "team-operations"}, "bots-hub-row-reviewer", "bots-hub-row-watcher") {
		app.WaitFor("id:"+id, 5*time.Second)
	}
	app.Settle()
	app.Screenshot("work/team")
	app.Press("id:team-orders")
	app.WaitFor("id:studio-history", 5*time.Second)
	app.Settle()
	app.Screenshot("work/orders")
	app.Back()
	app.Press("id:team-operations")
	app.WaitFor("id:studio-ops-3", 6*time.Second)
	app.Settle()
	app.Screenshot("work/operations")
	app.Back()
	app.Press("id:team-groups")
	app.Press("id:bots-hub-group-" + group.ID)
	app.WaitFor("id:bot-group-composer", 5*time.Second)
	app.Settle()
	app.Screenshot("work/group")
	app.Back()
	app.WaitFor("id:team-groups-page", 3*time.Second)
	app.Back()
	app.Press("id:team-search")
	app.Type("id:team-search-field", "review")
	app.WaitForGone(person, 3*time.Second)
	app.Press("id:team-search-field-close")
	app.WaitFor(person, 3*time.Second)

	// 3. A bot without a conversation has a page of its own, which answers what it asks.
	app.Press("id:bots-hub-row-reviewer")
	app.WaitFor("id:bot-chat-input", 5*time.Second)
	app.Type("id:bot-chat-input", "Run shell verification with permission")
	app.Press("id:bot-chat-send-btn")
	app.WaitFor("id:bot-home-perm-card", 15*time.Second)
	app.Advance(time.Second)
	app.Settle()
	app.Screenshot("work/bot")
	app.Press("id:bot-home-perm-allow")
	app.WaitUntil(10*time.Second, func() bool { app.Advance(200 * time.Millisecond); return !app.Exists("id:bot-home-perm-card") })
	app.Press("id:bot-about")
	app.WaitFor("id:contact-name", 5*time.Second)
	if got := app.Find("id:contact-name").Text; got != "Reviewer" {
		t.Fatalf("the page is about %q", got)
	}
	app.Settle()
	app.Screenshot("work/bot-contact")
	app.Resize(320, 640)
	app.Settle()
	app.Screenshot("work/bot-contact-320")
	app.Resize(390, 844)
	app.Press("id:contact-memory")
	app.WaitFor("id:bot-memory-tab", 5*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:tab-bar", 4*time.Second)

	// 4. Somebody new joins, and moves to another department on their page.
	app.Press("id:bots-add-open")
	app.Press("id:team-hire")
	app.Type("id:studio-name", "Rio")
	app.Type("id:studio-skill", "Releases")
	app.Press("id:team-look-4")
	app.Settle()
	app.Screenshot("work/hire")
	app.Press("id:studio-save-employee")
	app.WaitForGone("id:team-hire-page", 6*time.Second)
	var rio string
	app.WaitUntil(6*time.Second, func() bool {
		staff, err := cl.StudioStaff(ctx)
		for _, e := range staff {
			if e.Name == "Rio" && e.Look == 4 {
				rio = e.ID
			}
		}
		return err == nil && rio != ""
	})
	app.Press("id:team-person-" + rio)
	app.WaitFor("id:contact-name", 5*time.Second)
	if got := app.Find("id:contact-name").Text; got != "Rio" {
		t.Fatalf("the page is about %q", got)
	}
	app.Press("id:studio-ctrl-move")
	app.WaitFor("id:studio-ctrl-move-room-launch", 3*time.Second)
	app.Press("id:studio-ctrl-move-room-launch")
	app.Press("id:studio-ctrl-move-apply")
	app.WaitUntil(6*time.Second, func() bool {
		staff, err := cl.StudioStaff(ctx)
		for _, e := range staff {
			if e.ID == rio && e.Room == "launch" {
				return err == nil
			}
		}
		return false
	})

	// 5. The narrowest phone, in the longest language and light colors: every target holds a finger inside the page.
	ja := start(core.Size{Width: 320, Height: 640}, fixture.EnglishStorage(map[string]string{"kaji.language": `{"version":0,"value":"ja"}`, "kaji.appearance": `{"version":0,"value":"light"}`}))
	fits := func(ids ...string) {
		t.Helper()
		ja.Settle()
		for _, id := range ids {
			f := ja.Find("id:" + id).WindowFrame()
			if f.Size.Width < 44 || f.Size.Height < 44 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > 321 {
				t.Fatalf("%s does not hold a finger inside the page: %v", id, f)
			}
		}
	}
	fixture.PressMobileTab(ja, "tab-team")
	ja.WaitFor(person, 6*time.Second)
	// The bots come with an answer of their own, after the staff.
	ja.WaitFor("id:bots-hub-row-watcher", 6*time.Second)
	fits("team-search", "bots-add-open", "team-orders", "team-groups", "team-operations", "team-person-"+ken.ID)
	ja.Screenshot("work/ja-team")
	ja.Press("id:bots-hub-row-watcher")
	ja.Press("id:bot-about")
	ja.WaitFor("id:phone-contact-body", 5*time.Second)
	fits("btn-mobile-back", "contact-new-task", "contact-items", "contact-memory", "contact-access")
	ja.Screenshot("work/ja-contact")
	ja.Press("id:contact-new-task")
	ja.WaitFor("id:home-dispatch-input", 4*time.Second)
	fits("compose-close", "compose-find", "home-project", "compose-options", "compose-mic", "home-dispatch-send")
	ja.Screenshot("work/ja-compose")
	ja.Press("id:compose-to-staff-" + ken.ID)
	ja.Press("id:compose-options")
	ja.WaitFor("id:studio-order-form", 3*time.Second)
	fits("studio-department", "studio-lead")
	ja.Screenshot("work/ja-options")
}
