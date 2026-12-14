//go:build !js

package navigation

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm/kaji/packages/protocol"
)

func StudioTeam(t *testing.T) {
	app, cl, repo := startHomeTestApp(t, 1280, 840, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	app.WaitFor("id:home-surface", 5*time.Second)
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Ada", Provider: "demo", Model: "kaji-fast"})
	if err != nil {
		t.Fatal(err)
	}
	projects, err := cl.ListProjects(ctx)
	if err != nil || len(projects) != 1 {
		t.Fatal("missing project", err)
	}
	order := protocol.StudioOrder{BotID: b.ID, Room: "engineering", Brief: "Build a tiny calendar", ProjectID: projects[0].ID, Seats: 4}
	if _, err := cl.StudioOrder(ctx, order); err == nil {
		t.Fatal("accepted excessive seats")
	}
	order.Seats = 2
	item, err := cl.StudioOrder(ctx, order)
	if err != nil {
		t.Fatal(err)
	}
	var result protocol.BotItem
	wait := func(id string) {
		app.WaitUntil(16*time.Second, func() bool {
			items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{BotID: b.ID})
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range items {
				if it.ID == id && it.Status != protocol.BotItemInProgress {
					result = it
					return true
				}
			}
			return false
		})
	}
	wait(item.ID)
	if result.Studio.Phase != "review" || result.Summary == "" || len(result.Studio.Hires) != 2 {
		t.Fatalf("team failed: %+v %+v", result, result.Studio)
	}
	leader, err := cl.GetAgent(ctx, item.AgentID)
	if err != nil || leader.Cwd == repo || leader.WorkspaceID != item.WorkspaceID {
		t.Fatal("lead is not in a product worktree", leader.Cwd, err)
	}
	for _, h := range result.Studio.Hires {
		child, err := cl.GetAgent(ctx, h.AgentID)
		if err != nil || child.ParentAgentID != leader.ID || child.Cwd != leader.Cwd || h.Report == "" || child.LastAssistantText == "" {
			t.Fatalf("missing worker output: %+v %v", h, err)
		}
	}
	order.ContinueFrom = item.ID
	order.Room = "launch"
	order.Brief = "test the calendar"
	order.Seats = 1
	next, err := cl.StudioOrder(ctx, order)
	if err != nil || next.WorkspaceID != item.WorkspaceID {
		t.Fatal("lost product", err)
	}
	wait(next.ID)
	if result.Studio.Phase != "review" || len(result.Studio.Hires) != 1 || result.Studio.Hires[0].Role != "QA" {
		t.Fatalf("wrong follow-up plan: %+v %+v", result, result.Studio)
	}
}

func StudioGame(t *testing.T) {
	// The native suite renders the Kiln meshes. Exercise the same camera,
	// picking, movement and orders without software-rasterizing every frame in CI.
	opts := []nsgotest.Option{fixture.FocusingViews()}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app, d := fixture.StartTestApp(t, 1440, 960, opts...)
	cl := fixture.DialTestDaemon(t, d)
	app.WaitFor("id:nav-studio", 6*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-floor", 5*time.Second)
	app.Advance(1200 * time.Millisecond)
	app.Screenshot("studio/product")
	floor := app.Find("id:studio-floor").WindowFrame()
	if floor.Size.Width < 430 || floor.Size.Height < 200 {
		t.Fatal("playfield collapsed", floor)
	}
	app.Press("id:studio-room-engineering")
	app.Advance(400 * time.Millisecond)
	app.PressAt("id:studio-floor", core.Point{X: floor.Size.Width * .55, Y: floor.Size.Height * .46})
	app.Advance(1500 * time.Millisecond)
	app.Screenshot("studio/approach")
	app.WaitFor("id:studio-surface >> text:/What should we build/", 4*time.Second)
	app.Press("id:studio-seats")
	app.Press("id:studio-limit-2")
	app.Type("id:studio-brief", "Build a tiny calendar")
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:studio-assign") })
	app.Press("id:studio-assign")
	app.WaitFor("id:studio-npc-2", 15*time.Second)
	app.WaitFor("id:studio-accept", 15*time.Second)
	app.Press("id:studio-close")
	app.Advance(300 * time.Millisecond)
	app.Screenshot("studio/team")
	app.Press("id:studio-interact")
	app.Press("id:studio-npc-1")
	app.WaitFor("id:studio-surface >> text:/Proposed flow/", 5*time.Second)
	app.Advance(2 * time.Second)
	app.Screenshot("studio/engineering")
	app.Press("id:studio-accept")
	app.WaitFor("id:studio-surface >> text:/150 XP/", 5*time.Second)
	app.WaitForGone("id:studio-accept", 5*time.Second)
	app.Press("id:studio-room-launch")
	app.Press("id:studio-interact")
	app.WaitFor("id:studio-surface >> text:/What must work/", 4*time.Second)
	app.Advance(300 * time.Millisecond)
	app.Screenshot("studio/launch")
	app.Press("id:studio-room-engineering")
	app.Press("id:studio-interact")
	app.WaitFor("id:studio-npc-2", 4*time.Second)
	app.Press("id:studio-room-launch")
	app.Press("id:studio-interact")
	app.Press("id:studio-lead")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := cl.ListBots(ctx)
	if err != nil || len(list) != 1 {
		t.Fatal("no employee", err)
	}
	app.Press("id:studio-bot-" + list[0].ID)
	app.Press("id:studio-bot-chat")
	app.WaitForGone("id:studio-surface", 3*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-interact", 5*time.Second)
	app.Press("id:studio-interact")
	app.WaitFor("id:studio-npc-2", 5*time.Second)
	app.Press("id:studio-npc-2")
	app.Press("id:studio-talk")
	app.WaitFor("id:agent-conversation", 6*time.Second)
	app.WaitFor("id:agent-conversation >> text:/Test cases/", 6*time.Second)
}

// Campus starts with the same empty game preferences as a new installation.
// Every destination has a reachable operational panel and a return route.
func Campus(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1440, 960, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	host := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if _, err := host.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Skyport tests", InitialAgent: &protocol.AgentConfig{Provider: "demo"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := host.CreateBot(ctx, protocol.BotCreateRequest{Name: "River", Provider: "demo"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:campus-map", 10*time.Second)
	if app.Exists("id:campus-desk") {
		t.Fatal("first launch covered by tools")
	}
	for _, r := range []struct{ room, desk string }{
		{"plaza", "home-surface"}, {"archive", "screen-projects"}, {"guild", "screen-bots"}, {"atelier", "workspace-surface"}, {"observatory", "screen-fleet"}, {"mill", "automations-surface"}, {"relay", "screen-settings"},
	} {
		app.Press("id:travel-" + r.room)
		app.Advance(300 * time.Millisecond)
		app.Screenshot("campus/" + r.room)
		if r.room == "plaza" {
			floor := app.Find("id:campus-floor").WindowFrame()
			app.PressAt("id:campus-floor", core.Point{X: floor.Size.Width * .55, Y: floor.Size.Height * .46})
			app.Advance(1500 * time.Millisecond)
		} else {
			app.Press("id:campus-talk")
		}
		app.WaitFor("id:campus-dialogue", 4*time.Second)
		app.Press("id:campus-action-0")
		app.WaitFor("id:"+r.desk, 8*time.Second)
		app.WaitFor("id:campus-ribbon", 3*time.Second)
		app.Advance(300 * time.Millisecond)
		app.Screenshot("campus/" + r.room + "-journal")
		switch r.room {
		case "atelier":
			for _, k := range shellkit.WorkspacePanes {
				app.Press("id:station-" + string(k))
				target := "pane-" + string(k)
				if k == state.PaneDesign {
					target = "design-brief"
				}
				app.WaitFor("id:"+target, 5*time.Second)
			}
		case "mill":
			app.Press("id:order-mill-1")
			app.WaitFor("id:campus-ribbon >> text:Workflows  ·  0", 3*time.Second)
			app.Press("id:order-mill-0")
			app.WaitFor("id:campus-ribbon >> text:Schedules  ·  0", 3*time.Second)
		case "relay":
			for _, sec := range state.SettingsSections {
				fixture.SelectSettingsSection(app, sec.ID)
				app.WaitFor("id:settings-page-"+sec.ID, 4*time.Second)
				app.WaitFor("id:campus-ribbon", 2*time.Second)
			}
		case "observatory":
			app.Press("id:order-observatory-1")
			app.WaitFor("id:resource-ledger", 3*time.Second)
			app.Press("id:usage-tab-resources")
			app.WaitFor("id:resource-ledger >> text:/Resources/", 3*time.Second)
			app.Key("Escape")
			app.WaitForGone("id:screen-usage", 3*time.Second)
		}
		app.Press("id:campus-explore")
		app.WaitFor("id:campus-map", 6*time.Second)
	}
	app.Press("id:travel-product")
	app.WaitFor("id:studio-floor", 5*time.Second)
	app.Press("id:campus-leave-studio")
	app.WaitFor("id:campus-map", 6*time.Second)
	app.WaitFor("id:campus >> text:Skyport explorer", 5*time.Second)
}

func CampusLandscape(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 844, 390, nsgotest.Idiom(core.IdiomPhone))
	// Native desktop targets keep their real idiom. Check their wide view,
	// then resize to the compact console. Headless runs a landscape phone.
	switch nsgotest.Target() {
	case "macos", "windows", "linux":
		app.WaitFor("id:campus-desk", 6*time.Second)
		app.Resize(390, 844)
	}
	app.WaitFor("id:tabbar", 6*time.Second)
	app.Press("id:campus-radio")
	app.WaitFor("id:studio-terminal", 5*time.Second)
	if app.Exists("id:campus-gpu") || app.Exists("id:studio-gpu") {
		t.Fatal("landscape console mounted the game")
	}
	app.Screenshot("campus/landscape")
	app.Press("id:campus-radio")
	app.WaitFor("id:home-surface", 3*time.Second)
}
