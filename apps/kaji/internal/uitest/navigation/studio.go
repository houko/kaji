//go:build !js

package navigation

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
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
	order.Room = "lounge"
	if _, err := cl.StudioOrder(ctx, order); err == nil {
		t.Fatal("assigned work to the lounge")
	}
	order.Room = "engineering"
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
	order.Room = "security"
	order.Brief = "review the calendar"
	order.Seats = 3
	audit, err := cl.StudioOrder(ctx, order)
	if err != nil || audit.WorkspaceID != item.WorkspaceID {
		t.Fatal("security review lost the product", err)
	}
	wait(audit.ID)
	if result.Studio.Phase != "review" || len(result.Studio.Hires) != 3 || result.Studio.Hires[0].Role != "Security Engineer" {
		t.Fatalf("wrong security plan: %+v %+v", result, result.Studio)
	}
	order.ContinueFrom = audit.ID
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

// StudioFloors exercises the two product slots against a real local demo host.
func waitStudioReady(app *nsgotest.App) {
	// Native waits do not tick the game clock. Advance the opening fade before interacting with the floor.
	if !fixture.Headless() {
		for range 24 {
			if !app.Exists("id:studio-loading") {
				break
			}
			app.Advance(time.Second / 3)
		}
	}
	app.WaitForGone("id:studio-loading", 5*time.Second)
}

func StudioPractice(t *testing.T) {
	for _, practice := range []bool{false, true} {
		name := "before"
		if practice {
			name = "after"
		}
		t.Run(name, func(t *testing.T) {
			opts := server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", StudioPractice: practice}
			d, err := server.Start(opts)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.Close() })
			host := fixture.DialTestDaemon(t, d)
			options := []nsgotest.Option{nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil), fixture.FocusingViews()}
			if fixture.Headless() {
				options = append(options, nsgotest.NoGPU())
			}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return shell.RootWithOptions(cx, state.BootOptions{LocalHomeDir: opts.HomeDir, DaemonURL: d.WSURL(), LaunchStudio: true, SkipFirstRun: true})
			}, options...)
			app.WaitFor("id:studio-map", 10*time.Second)
			waitStudioReady(app)
			if practice {
				app.WaitUntil(55*time.Second, func() bool {
					op, err := host.StudioOperations(t.Context())
					return err == nil && op.Practice && len(op.Knowledge) == len(protocol.StudioCycle) && len(op.Minutes) == 0
				})
				fixture.ExpireToasts(app)
				// The panel names the hour the company opens the practice office.
				op, err := host.StudioOperations(studioRequest(t))
				if err != nil {
					t.Fatal(err)
				}
				p := op.Profile
				p.PracticeHour = 14
				if _, err := host.SetStudioProfile(studioRequest(t), p); err != nil {
					t.Fatal(err)
				}
			}
			app.Press("id:studio-company")
			app.WaitFor("id:studio-ops-open", 8*time.Second)
			app.Press("id:studio-ops-open")
			app.WaitFor("id:studio-ops-panel", 6*time.Second)
			if app.Exists("id:studio-ops-practice") != practice {
				t.Fatal("unexpected practice mode")
			}
			if practice {
				app.WaitFor("id:studio-ops-panel >> text:/Daily rehearsal · 14:00/", 4*time.Second)
			}
			app.Advance(500 * time.Millisecond)
			app.Screenshot("practice-" + name)
			if !practice {
				return
			}
			for _, paused := range []bool{true, false} {
				app.Press("id:studio-ops-practice")
				app.WaitUntil(6*time.Second, func() bool {
					op, err := host.StudioOperations(t.Context())
					return err == nil && op.Limits.PracticePaused == paused && op.Limits.DailyTurns == 40
				})
				app.WaitFor("id:studio-ops-practice", 6*time.Second)
			}
		})
	}
}

func StudioCycle(t *testing.T)   { studioCycle(t, false, false) }
func StudioManaged(t *testing.T) { studioCycle(t, true, false) }

func StudioStrategy(t *testing.T) { studioCycle(t, true, true) }

func studioCycle(t *testing.T, managed, strategy bool) {
	opts := []nsgotest.Option{fixture.FocusingViews()}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app, d := fixture.StartTestApp(t, 1280, 800, opts...)
	host := fixture.DialTestDaemon(t, d)
	app.WaitFor("id:nav-studio", 6*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-map", 6*time.Second)
	waitStudioReady(app)

	app.Press("id:studio-map")
	app.Press("id:studio-room-product")
	app.WaitFor("id:studio-brief", 4*time.Second)
	app.Type("id:studio-brief", "Plan the game launch calendar")
	app.WaitUntil(8*time.Second, func() bool { return app.Enabled("id:studio-assign") })
	if managed && !strategy {
		app.Press("id:studio-seats")
		app.Press("id:studio-limit-1")
	}
	app.Press("id:studio-cycle")
	app.Press("id:studio-recruit-heads")
	if managed {
		app.Press("id:studio-managed")
		if strategy {
			app.Type("id:studio-objective", "Make the launch process repeatable")
		} else {
			app.Type("id:studio-cycle-turns", "80")
			app.Type("id:studio-repairs", "2")
			app.Type("id:studio-turn-minutes", "45")
			app.Type("id:studio-check-minutes", "15")
			if !app.Exists("id:studio-auto-release") || !app.Exists("id:studio-auto-rounds") || !app.Exists("id:studio-watch-hours") || !app.Exists("id:studio-head-models") {
				t.Fatal("pre-approval controls missing")
			}
		}
		app.Advance(500 * time.Millisecond)
		if strategy {
			app.Screenshot("objective")
		} else {
			app.Screenshot("manager")
		}
	}
	app.Press("id:studio-cycle-confirm")
	if managed {
		var releaseID string
		app.WaitUntil(40*time.Second, func() bool {
			list, err := host.ListBotItems(t.Context(), protocol.BotItemListRequest{IncludeClosed: true})
			if err != nil || len(list) != len(protocol.StudioCycle) {
				return false
			}
			for _, it := range list {
				if m := it.Studio; m != nil && m.Stage == protocol.StudioReleaseStage && m.Phase == "review" && m.ManagerID != "" {
					if !strategy && (m.MaxTurns != 80 || m.Repairs != 2 || m.TurnMinutes != 45 || m.CheckMinutes != 15 || m.TurnsUsed() == 0) {
						t.Fatalf("form settings not applied: %d turns, %d repairs, %d/%d minutes", m.MaxTurns, m.Repairs, m.TurnMinutes, m.CheckMinutes)
					}
					releaseID = it.ID
					return true
				}
			}
			return false
		})
		app.Press("id:studio-close")
		app.Press("id:studio-company")
		app.WaitFor("id:studio-reports", 6*time.Second)
		app.Press("id:studio-reports")
		app.WaitFor("id:studio-report-detail", 6*time.Second)
		if strategy {
			app.Press("id:studio-report-job-" + releaseID)
			app.WaitFor("id:studio-accept", 6*time.Second)
			app.Press("id:studio-accept")
			var financeID string
			app.WaitUntil(40*time.Second, func() bool {
				list, err := host.ListBotItems(t.Context(), protocol.BotItemListRequest{IncludeClosed: true})
				if err != nil || len(list) != len(protocol.StudioCycle) {
					return false
				}
				for _, it := range list {
					if m := it.Studio; m != nil && m.Stage == protocol.StudioFinanceStage && it.Status == protocol.BotItemNeedsYou {
						if m.Strategy == nil || m.Strategy.Action != "propose" {
							t.Fatalf("missing proposal %s", m.DecisionReason)
						}
						financeID = it.ID
						return true
					}
				}
				return false
			})
			app.Press("id:studio-close")
			app.Press("id:studio-company")
			app.WaitFor("id:studio-reports", 6*time.Second)
			if app.Exists("id:studio-report-detail") {
				app.Press("id:studio-reports-refresh")
			} else {
				app.Press("id:studio-reports")
			}
			app.WaitFor("id:studio-report-job-"+financeID, 6*time.Second)
			app.Press("id:studio-report-job-" + financeID)
			app.WaitFor("id:studio-strategy", 6*time.Second)
			app.Press("id:studio-strategy")
			app.WaitFor("id:studio-fund-next", 6*time.Second)
			app.Advance(500 * time.Millisecond)
			app.Screenshot("strategy")
			app.Press("id:studio-strategy-back")
			app.Press("id:studio-strategy")
			app.Press("id:studio-fund-next")
			app.WaitUntil(15*time.Second, func() bool {
				list, err := host.ListBotItems(t.Context(), protocol.BotItemListRequest{IncludeClosed: true})
				if err != nil || len(list) != 2*len(protocol.StudioCycle) {
					return false
				}
				for _, it := range list {
					if m := it.Studio; m != nil && m.Mandate != nil && m.Mandate.Round == 2 && m.Stage == 0 && m.Previous == financeID && m.StartedAt != nil {
						return true
					}
				}
				return false
			})
			return
		}
		app.Advance(500 * time.Millisecond)
		app.Screenshot("reports")
		app.Press("id:studio-reports")
		app.Press("id:studio-ops-open")
		app.WaitFor("id:studio-ops-item-0", 6*time.Second)
		app.Press("id:studio-ops-3")
		app.Type("id:studio-ops-monthly", "60")
		app.Type("id:studio-ops-daily", "1000")
		app.Type("id:studio-ops-room-product", "12")
		app.Press("id:studio-ops-save")
		app.WaitUntil(6*time.Second, func() bool {
			op, err := host.StudioOperations(t.Context())
			return err == nil && op.Limits.MonthlyUSD == 60 && op.Limits.DailyTurns == 1000 && op.Limits.Departments["product"] == 12 && op.Limits.Revision == 1
		})
		app.WaitFor("id:studio-ops-notice", 5*time.Second)
		app.WaitFor("id:studio-ops-panel", 6*time.Second)
		app.Advance(500 * time.Millisecond)
		app.Screenshot("operations")
		app.Press("id:studio-ops-2")
		app.WaitFor("id:studio-ops-search", 5*time.Second)
		app.Type("id:studio-ops-search", "calendar")
		app.Advance(300 * time.Millisecond)
		app.Screenshot("knowledge")
		app.Press("id:studio-ops-open")
		app.Press("id:studio-reports")
		control := "id:studio-takeover-" + releaseID
		app.WaitFor(control, 5*time.Second)
		app.Press(control)
		app.Press("id:studio-takeover-cancel")
		app.Press(control)
		app.Advance(300 * time.Millisecond)
		app.Screenshot("takeover")
		app.Press("id:studio-takeover-confirm")
		app.WaitForGone(control, 6*time.Second)
		app.WaitUntil(6*time.Second, func() bool {
			items, err := host.ListBotItems(t.Context(), protocol.BotItemListRequest{IncludeClosed: true})
			if err != nil || len(items) != len(protocol.StudioCycle) {
				return false
			}
			for _, it := range items {
				m := it.Studio
				if m == nil || m.OwnerReview != (m.Stage >= protocol.StudioReleaseStage) || m.OwnerReview && m.AutoResume {
					return false
				}
			}
			return true
		})
		app.Press("id:studio-report-job-" + releaseID)
		app.WaitFor("id:studio-accept", 5*time.Second)
		app.Press("id:studio-accept")
		app.WaitUntil(20*time.Second, func() bool {
			items, err := host.ListBotItems(t.Context(), protocol.BotItemListRequest{IncludeClosed: true})
			if err != nil {
				return false
			}
			for _, it := range items {
				if m := it.Studio; m != nil && m.Stage == protocol.StudioOperationsStage {
					return m.OwnerReview && m.Phase == "review" && m.Decision == "" && it.Status == protocol.BotItemNeedsYou
				}
			}
			return false
		})
		return
	}
	app.WaitFor("id:studio-accept", 20*time.Second)
	app.Press("id:studio-accept")
	app.WaitUntil(20*time.Second, func() bool {
		list, err := host.ListBotItems(t.Context(), protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(list) != len(protocol.StudioCycle) {
			return false
		}
		for _, it := range list {
			if it.Studio != nil && it.Studio.Stage == 1 && it.Studio.Level == 1 && it.Studio.Phase == "review" {
				return true
			}
		}
		return false
	})
	// One cycle fills exactly one page of the wall. A held commission adds the row that pages it.
	list, err := host.ListBotItems(t.Context(), protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil || len(list) == 0 {
		t.Fatal(err)
	}
	if _, err := host.StudioOrder(t.Context(), protocol.StudioOrder{Enqueue: true, Hold: true, Room: "product", Brief: "Archive the playtest notes", Seats: 1, BotID: list[0].BotID}); err != nil {
		t.Fatal(err)
	}
	app.Press("id:studio-close")
	app.Press("id:studio-live")
	app.Press("id:studio-wall-5")
	app.WaitFor("id:studio-wall-next", 4*time.Second)
	app.Press("id:studio-wall-next")
	app.Press("id:studio-wall-prev")
}

func StudioFloors(t *testing.T) {
	opts := []nsgotest.Option{fixture.FocusingViews()}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app, d := fixture.StartTestApp(t, 1100, 760, opts...)
	host := fixture.DialTestDaemon(t, d)
	app.WaitFor("id:nav-studio", 6*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-map", 6*time.Second)
	waitStudioReady(app)
	app.Press("id:studio-live")
	app.WaitFor("id:studio-live-data", 4*time.Second)
	if app.Exists("id:campus-leave-studio") {
		t.Fatal("campus navigation overlaps the live board")
	}
	for _, id := range []string{"studio-wall-1", "studio-wall-2", "studio-wall-3", "studio-wall-0"} {
		app.Press("id:" + id)
	}
	app.Press("id:studio-wall-assign")
	app.WaitFor("id:studio-brief", 4*time.Second)
	app.Press("id:studio-close")
	app.Press("id:studio-live")
	app.Press("id:studio-live-close")
	app.WaitForGone("id:studio-live-board", 4*time.Second)
	app.Press("id:studio-collapse")
	app.WaitFor("id:studio-hud-expand", 4*time.Second)
	app.Press("id:studio-hud-expand")
	app.Press("id:studio-hud-keys")
	app.WaitFor("id:studio-key-guide", 3*time.Second)
	app.Press("id:studio-hud-keys")
	app.WaitForGone("id:studio-key-guide", 3*time.Second)
	app.Press("id:studio-pin-design")
	app.WaitFor("id:studio-kiln", 4*time.Second)
	app.Press("id:studio-close")
	app.Press("id:studio-alerts")
	app.WaitFor("id:studio-dialog", 4*time.Second)
	app.Press("id:studio-close")
	app.Press("id:studio-map")
	app.Press("id:studio-room-design")
	app.WaitFor("id:studio-brief", 4*time.Second)
	app.Press("id:studio-close")
	app.Press("id:studio-hud-assign")
	app.WaitFor("id:studio-kiln", 4*time.Second)
	app.WaitFor("id:studio-brief", 4*time.Second)
	app.Press("id:studio-close")
	roundTrip := func() {
		t.Helper()
		floor := "1F"
		for _, target := range []string{"2F · Product planning", "3F · Engineering", "4F · Art production", "5F · QA & publishing", "1F · Headquarters"} {
			ride := "id:studio-ride"
			if target[0] > '2' {
				ride += "-" + target[:1]
			}
			app.Press("id:studio-map")
			app.Press("id:studio-room-lobby")
			app.Press("id:studio-call-lift")
			app.WaitFor("id:studio-lift-picker >> text:/"+floor+"/", 3*time.Second)
			// Native WaitUntil settles UI transitions without ticking the game's manual frame clock.
			if !fixture.Headless() {
				for range 12 {
					app.Advance(time.Second)
					if app.Enabled(ride) {
						break
					}
				}
			}
			app.WaitUntil(12*time.Second, func() bool { return app.Enabled(ride) })
			app.Press(ride)
			if !fixture.Headless() {
				app.Advance(3 * time.Second)
			}
			app.WaitForGone("id:studio-lift-picker", 9*time.Second)

			app.WaitFor("id:studio-company >> text:/^"+target+"$/", 4*time.Second)
			floor = target[:2]
		}
	}
	app.Press("id:studio-company")
	app.WaitFor("id:studio-surface >> text:/Lv.1.*0 XP/", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:studio-elevator") })
	app.Press("id:studio-close")
	roundTrip()
	commission := func(room, brief string) {
		t.Helper()
		app.Press("id:studio-map")
		app.Press("id:studio-room-" + room)
		app.WaitFor("id:studio-brief", 4*time.Second)
		app.Type("id:studio-brief", brief)
		app.WaitUntil(8*time.Second, func() bool { return app.Enabled("id:studio-assign") })
		app.Press("id:studio-assign")
		app.WaitFor("id:studio-accept", 20*time.Second)
		app.Press("id:studio-accept")
		app.WaitForGone("id:studio-accept", 5*time.Second)
	}
	commission("product", "Scope the calendar")
	commission("engineering", "Build the calendar")
	swap := func() {
		t.Helper()
		app.Press("id:studio-company")
		app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:studio-elevator") })
		app.Press("id:studio-elevator")
		app.WaitForGone("id:studio-dialog", 3*time.Second)
	}
	swap()
	app.WaitFor("id:studio-company >> text:/^2F · Product planning$/", 4*time.Second)
	commission("design", "Sketch the notebook")
	swap()
	app.Press("id:studio-interact")
	app.WaitFor("id:studio-dialog >> text:/^Build the calendar$/", 4*time.Second)
	roundTrip()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	items, err := host.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		t.Fatal(err)
	}
	floors := map[string]string{}
	for _, it := range items {
		if it.Studio != nil {
			if it.Studio.Upper != (it.Studio.Room == "design") {
				t.Fatalf("wrong storey for %s", it.Studio.Room)
			}
			floors[it.Studio.Room] = it.WorkspaceID
		}
	}
	if floors["product"] == "" || floors["product"] != floors["engineering"] || floors["design"] == "" || floors["design"] == floors["product"] {
		t.Fatalf("wrong workspaces: %v", floors)
	}
}

// StudioCompany exercises an unseeded office against a local daemon and the practice provider.
// Start each RPC deadline at the call site. Native rendering and screenshots may take longer than a request.
func studioRequest(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func StudioCompany(t *testing.T) {
	opts := []nsgotest.Option{fixture.FocusingViews()}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app, d := fixture.StartTestApp(t, 1440, 960, opts...)
	cl := fixture.DialTestDaemon(t, d)
	app.WaitFor("id:nav-studio", 6*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-company", 5*time.Second)
	if !fixture.Headless() {
		app.Advance(2 * time.Second)
		app.Key("-")
		app.Advance(1800 * time.Millisecond)
		app.Screenshot("company/empty")
		app.Key("=")
		app.Advance(1500 * time.Millisecond)
	}
	app.Press("id:studio-company")
	app.Press("id:studio-people")
	app.Press("id:studio-recruit")
	app.WaitFor("id:studio-name", 4*time.Second)
	app.Type("id:studio-name", "Ari")
	app.Type("id:studio-skill", "Interaction design")
	app.Press("id:studio-home")
	app.WaitFor("id:studio-home-design", 4*time.Second)
	app.Press("id:studio-home-design")
	app.Press("id:studio-look")
	app.WaitUntil(4*time.Second, func() bool { return app.Enabled("id:studio-save-employee") })
	app.Screenshot("company/hire")
	app.Press("id:studio-save-employee")
	app.WaitFor("id:studio-roster >> text:/Ari/", 8*time.Second)
	people, err := cl.StudioStaff(studioRequest(t))
	if err != nil || len(people) != 1 || people[0].Name != "Ari" || people[0].Skill != "Interaction design" || people[0].Room != "design" || people[0].Look != 1 {
		t.Fatal(people, err)
	}
	person := "id:studio-person-" + people[0].ID
	app.Press(person)
	app.WaitFor("id:studio-shift", 5*time.Second)
	app.Press("id:studio-shift")
	app.WaitFor("id:studio-roster >> text:/Off duty/", 6*time.Second)
	app.Press(person)
	app.WaitFor("id:studio-shift", 5*time.Second)
	app.Press("id:studio-shift")
	app.WaitFor("id:studio-roster", 6*time.Second)
	app.Press("id:studio-map")
	app.Press("id:studio-room-product")
	app.Type("id:studio-brief", "Plan and build a calendar")
	app.Type("id:studio-criteria", "Show the selected month and highlight today")
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:studio-deliver") })
	app.Press("id:studio-deliver")
	app.WaitFor("id:studio-view-handoffs", 20*time.Second)
	app.Press("id:studio-view-handoffs")
	app.WaitFor("id:studio-step-7", 35*time.Second)
	app.Press("id:studio-summary")
	app.WaitFor("id:studio-accept", 20*time.Second)
	app.Screenshot("company/review")
	app.Press("id:studio-return")
	app.WaitFor("id:studio-feedback", 5*time.Second)
	if app.Enabled("id:studio-resubmit") {
		t.Fatal("empty feedback can be sent")
	}
	app.Type("id:studio-feedback", "Highlight today with a blue circle")
	app.Screenshot("company/feedback")
	app.Press("id:studio-resubmit")
	app.WaitFor("id:studio-previous", 10*time.Second)
	app.WaitFor("id:studio-accept", 30*time.Second)
	app.Screenshot("company/revised")
	reviews, err := cl.ListBotItems(studioRequest(t), protocol.BotItemListRequest{})
	if err != nil || len(reviews) != 1 || reviews[0].Studio.Feedback != "Highlight today with a blue circle" || reviews[0].Studio.Criteria != "Show the selected month and highlight today" {
		t.Fatalf("invalid revision: %v %v", reviews, err)
	}
	app.Press("id:studio-accept")
	app.WaitForGone("id:studio-accept", 5*time.Second)
	app.WaitFor("id:studio-trophy", 5*time.Second)
	app.Press("id:studio-company")
	app.Press("id:studio-finish")
	app.Press("id:studio-furniture")
	app.Screenshot("company/management")
	app.Press("id:studio-today")
	app.WaitFor("id:studio-item-"+reviews[0].ID, 5*time.Second)
	app.Press("id:studio-item-" + reviews[0].ID)
	app.Press("id:studio-previous")
	if app.Exists("id:studio-accept") || app.Exists("id:studio-return") {
		t.Fatal("returned delivery still actionable")
	}
	app.Press("id:studio-company")
	app.Press("id:studio-people")
	app.WaitFor(person, 4*time.Second)
	app.Press(person)
	app.WaitFor("id:studio-save-employee", 4*time.Second)
	if !fixture.Headless() {
		app.Advance(7 * time.Second)
	}
	app.Screenshot("company/file")
	app.Press("id:studio-map")
	app.Press("id:studio-room-lobby")
	app.Press("id:studio-close")
	app.Key("-")
	if !fixture.Headless() {
		app.Advance(7 * time.Second)
	}
	app.Screenshot("company/delivered")
	people, err = cl.StudioStaff(studioRequest(t))
	if err != nil || len(people) != 4 {
		t.Fatal(people, err)
	}
}

// StudioAtrium checks the full floor and both cast rigs without starting an assignment.
func StudioAtrium(t *testing.T) {
	if !screens.StudioFixture() {
		t.Skip("needs -tags kajistudiofixture")
	}
	opts := []nsgotest.Option{fixture.FocusingViews(), fixture.EnglishStorage(map[string]string{"kaji.language": `{"version":0,"value":"zh-Hans"}`})}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app, d := fixture.StartTestApp(t, 1440, 960, opts...)
	cl := fixture.DialTestDaemon(t, d)
	app.WaitFor("id:nav-studio", 15*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-floor", 15*time.Second)
	app.Advance(850 * time.Millisecond)
	app.Key("-")
	app.Advance(1800 * time.Millisecond)
	app.Screenshot("atrium/overview")
	app.Advance(400 * time.Millisecond)
	app.Screenshot("atrium/overview-staff")
	app.Press("id:studio-company")
	app.WaitFor("id:studio-new-work", 10*time.Second)
	app.Press("id:studio-new-work")
	app.Type("id:studio-brief", "整理下周产品发布清单")
	app.Type("id:studio-criteria", "列出负责人、交付日期和未决问题")
	app.Press("id:studio-save-plan")
	app.WaitFor("id:studio-plans >> text:/整理下周产品发布清单/", 8*time.Second)
	app.Advance(time.Second)
	app.Screenshot("atrium/plans")
	app.Press("id:studio-plans >> text:/继续编辑/")
	app.WaitFor("id:studio-assign", 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{}); err != nil || len(list) > 0 {
		t.Fatal("opening a brief dispatched work", err)
	}
}

func StudioPinch(t *testing.T) {
	opts := []nsgotest.Option{nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop)}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return studio.View(cx, func() studio.Floor {
			return studio.Floor{Office: true, Room: "lobby"}
		}, func(int) {}, func(string) {})
	}, opts...)
	app.WaitFor("id:studio-floor", 5*time.Second)
	app.Advance(time.Second)
	app.Screenshot("studio/pinch-start")
	app.Pinch("id:studio-floor", 1, 1.2, 1.5)
	app.Advance(time.Second)
	app.Screenshot("studio/pinch-in")
	app.Pinch("id:studio-floor", 1, .8, 2.0/3)
	app.Advance(time.Second)
	app.Screenshot("studio/pinch-out")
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
	// The opening overlay covers the HUD until the scene has loaded and faded in, so a press on the camera button would land on it.
	waitStudioReady(app)
	app.Screenshot("studio/product")
	app.Press("id:studio-camera")
	app.WaitFor("id:studio-surface >> text:/Overhead/", 3*time.Second)
	app.Key("v")
	// The game loop reads the key on its next step, and under -target only Advance moves the clock that steps it.
	app.Advance(100 * time.Millisecond)
	app.WaitFor("id:studio-surface >> text:/First person/", 3*time.Second)
	app.Press("id:studio-interact")
	app.WaitFor("id:studio-lobby >> text:/Security/", 4*time.Second)
	app.Advance(300 * time.Millisecond)
	app.Screenshot("studio/lobby")
	// The unobscured canvas must still receive the first click while browsing the sidebar.
	exposed := app.Find("id:studio-floor").WindowFrame().Size
	app.PressAt("id:studio-floor", core.Point{X: exposed.Width * .32, Y: exposed.Height * .17})
	app.WaitForGone("id:studio-dialog", 3*time.Second)
	app.Press("id:studio-interact")
	app.WaitFor("id:studio-lobby", 3*time.Second)
	app.Press("id:studio-go-data")
	app.WaitFor("id:studio-surface >> text:/Reconcile project costs/", 4*time.Second)
	app.Press("id:studio-close")
	floor := app.Find("id:studio-floor").WindowFrame()
	if floor.Size.Width < 430 || floor.Size.Height < 200 {
		t.Fatal("playfield collapsed", floor)
	}
	visit := func(room string) {
		app.Press("id:studio-map")
		app.Press("id:studio-room-" + room)
		app.WaitFor("id:studio-dialog", 3*time.Second)
	}
	visit("engineering")
	app.WaitFor("id:studio-surface >> text:/Build a playable demo/", 4*time.Second)
	app.Press("id:studio-close")
	// The CEO walks along the corridors to the room before talking to its lead.
	app.Advance(700 * time.Millisecond)
	app.Screenshot("studio/hall")
	app.Advance(4800 * time.Millisecond)
	// Click the engineering lead at the back-left desk of the bench. Target the torso in the default follow camera.
	app.PressAt("id:studio-floor", core.Point{X: floor.Size.Width/2 - floor.Size.Height*.208, Y: floor.Size.Height * .515})
	app.Advance(1500 * time.Millisecond)
	app.Screenshot("studio/approach")
	app.WaitFor("id:studio-surface >> text:/Build a playable demo/", 4*time.Second)
	app.Press("id:studio-seats")
	app.Press("id:studio-limit-2")
	app.Type("id:studio-brief", "Build a tiny calendar")
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:studio-assign") })
	app.Press("id:studio-assign")
	app.WaitFor("id:studio-npc-2", 15*time.Second)
	app.WaitFor("id:studio-accept", 15*time.Second)
	rosterCtx, stopRead := context.WithTimeout(context.Background(), 5*time.Second)
	staff, readErr := cl.StudioStaff(rosterCtx)
	stopRead()
	if readErr != nil || len(staff) != 3 {
		t.Fatalf("first assignment roster: %v (%v)", staff, readErr)
	}
	faces := map[int]string{}
	for _, employee := range staff {
		if employee.Seat == 0 && (employee.Name != "Ken" || employee.Look != protocol.DefaultStudioLeadLook("engineering", "Ken")) {
			t.Fatalf("lead no longer matches preview: %+v", employee)
		}
		if other := faces[employee.Look%6]; other != "" {
			t.Fatalf("auto-hired team shares a face: %s and %s", other, employee.Name)
		}
		faces[employee.Look%6] = employee.Name
	}
	app.Press("id:studio-npc-0")
	app.Advance(1200 * time.Millisecond)
	app.Screenshot("studio/lead-review")
	app.Press("id:studio-close")
	// Let the lead walk to the executive desk before checking the rest of the team.
	app.Advance(2500 * time.Millisecond)
	app.Screenshot("studio/team")
	// The overview includes the staffed reception, lounge and current team.
	app.Key("-")
	app.Advance(1500 * time.Millisecond)
	app.Screenshot("studio/overview")
	app.Key("=")
	app.Advance(1500 * time.Millisecond)
	app.Press("id:studio-interact")
	app.Press("id:studio-npc-1")
	app.WaitFor("id:studio-surface >> text:/Proposed flow/", 5*time.Second)
	app.Advance(2 * time.Second)
	app.Screenshot("studio/engineering")
	app.Press("id:studio-accept")
	app.WaitForGone("id:studio-accept", 5*time.Second)
	app.Press("id:studio-company")
	app.WaitFor("id:studio-surface >> text:/150 XP/", 5*time.Second)
	app.Screenshot("studio/company")
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:studio-elevator") })
	app.Press("id:studio-decor")
	app.Press("id:studio-decor")
	app.Press("id:studio-people")
	app.WaitFor("id:studio-roster", 5*time.Second)
	app.Press("id:studio-board")
	app.WaitFor("id:studio-history", 5*time.Second)
	app.Press("id:studio-alerts")
	app.WaitFor("id:studio-inbox", 5*time.Second)
	visit("launch")
	app.WaitFor("id:studio-surface >> text:/What must work/", 4*time.Second)
	app.Advance(300 * time.Millisecond)
	app.Screenshot("studio/launch")
	for _, room := range []string{"design", "data", "marketing", "support", "ops", "security", "meeting"} {
		visit(room)
		app.WaitFor("id:studio-brief", 4*time.Second)
		app.Advance(300 * time.Millisecond)
		app.Screenshot("studio/" + room)
	}
	visit("lounge")
	app.WaitFor("id:studio-lounge", 4*time.Second)
	if app.Exists("id:studio-lounge >> text:/Resting/") {
		t.Fatal("an employee at their desk cannot also be resting")
	}
	if app.Exists("id:studio-brief") || app.Exists("id:studio-assign") {
		t.Fatal("the lounge takes no assignments")
	}
	app.Advance(300 * time.Millisecond)
	app.Screenshot("studio/lounge")
	visit("engineering")
	app.WaitFor("id:studio-npc-2", 4*time.Second)
	app.Press("id:studio-npc-2")
	app.Press("id:studio-shift")
	app.WaitFor("id:studio-dialog >> text:/Off duty/", 4*time.Second)
	app.Press("id:studio-shift")
	app.WaitForGone("id:studio-dialog >> text:/Off duty/", 4*time.Second)
	visit("launch")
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
	// The office loads its scene again on the way back, under the opening overlay.
	waitStudioReady(app)
	app.Press("id:studio-interact")
	app.WaitFor("id:studio-npc-2", 5*time.Second)
	app.Press("id:studio-npc-2")
	app.Press("id:studio-talk")
	app.WaitFor("id:agent-conversation", 6*time.Second)
	app.WaitFor("id:agent-conversation >> text:/Test cases/", 6*time.Second)
}

// StudioDecisions checks the cross-product inbox and the three independent detail views.
func StudioDecisions(t *testing.T) {
	if !screens.StudioFixture() {
		t.Skip("needs -tags kajistudiofixture")
	}
	opts := []nsgotest.Option{fixture.FocusingViews()}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app, _ := fixture.StartTestApp(t, 1440, 960, opts...)
	app.WaitFor("id:nav-studio", 6*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-floor", 6*time.Second)
	app.Press("id:studio-map")
	app.Press("id:studio-room-lobby")
	app.Press("id:studio-close")
	app.Key("-")
	app.Advance(5700 * time.Millisecond)
	app.Screenshot("decisions/overview")
	app.Press("id:studio-company")
	app.WaitFor("id:studio-pending-fixture-security", 5*time.Second)
	app.Screenshot("decisions/company")
	app.Press("id:studio-pending-fixture-security")
	app.WaitFor("id:studio-dialog >> text:/Workspace unavailable/", 4*time.Second)
	if app.Exists("id:studio-accept") {
		t.Fatal("stopped assignments cannot be accepted")
	}
	app.Press("id:studio-retry")
	app.WaitFor("id:studio-brief", 4*time.Second)
	app.WaitUntil(4*time.Second, func() bool { return app.Find("id:studio-brief").Text == "Fixture security" })
	app.Screenshot("decisions/stopped")
	app.Press("id:studio-alerts")
	app.Press("id:studio-pending-fixture-launch")
	app.WaitFor("id:studio-accept", 4*time.Second)
	if app.Exists("id:studio-brief") {
		t.Fatal("security retry draft leaked into launch")
	}
	app.Press("id:studio-npc-1")
	app.WaitFor("id:studio-back-dept", 4*time.Second)
	if app.Exists("id:studio-brief") {
		t.Fatal("employee view exposes unrelated assignment controls")
	}
	app.Press("id:studio-back-dept")
	app.Press("id:studio-compose")
	app.WaitFor("id:studio-brief", 4*time.Second)
	app.Press("id:studio-alerts")
	app.Press("id:studio-pending-fixture-security")
	app.Press("id:studio-compose")
	app.WaitUntil(4*time.Second, func() bool { return app.Find("id:studio-brief").Text == "Fixture security" })
}

// StudioOffice photographs the busy office floor for review. It needs the screenshot fixture (-tags kajistudiofixture), which fills every room with a fake assignment in a different phase and rests four bots in the lounge.
func StudioOffice(t *testing.T) {
	if !screens.StudioFixture() {
		t.Skip("needs -tags kajistudiofixture")
	}
	opts := []nsgotest.Option{fixture.FocusingViews()}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app, _ := fixture.StartTestApp(t, 1440, 960, opts...)
	app.WaitFor("id:nav-studio", 6*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-floor", 5*time.Second)
	app.Advance(1200 * time.Millisecond)
	// Walk room to room along the corridors, photographing each phase.
	visit := func(room string) {
		t.Helper()
		app.Press("id:studio-map")
		app.Press("id:studio-room-" + room)
		app.Press("id:studio-close")
		app.Advance(6 * time.Second)
	}
	visit("lobby")
	app.Screenshot("office/lobby")
	// Use the keyboard to alternate between the overview and the normal follow camera.
	app.Key("-")
	app.Advance(1500 * time.Millisecond)
	app.Screenshot("office/overview")
	app.Press("id:studio-company")
	app.WaitFor("id:studio-inbox", 3*time.Second)
	app.Screenshot("office/company")
	app.Press("id:studio-close")
	app.Press("id:studio-board")
	app.WaitFor("id:studio-history", 3*time.Second)
	app.Screenshot("office/board")
	app.Press("id:studio-close")
	// Holding E turns the view a quarter turn at a time (officeplan.go officeSpin, 1.6 rad/s), so the walls facing the camera come down; the last turn brings it back north.
	turn := func() {
		t.Helper()
		app.KeyDown("e")
		app.Advance(982 * time.Millisecond) // a quarter turn: pi/2 at 1.6 rad/s
		app.KeyUp("e")
		app.Advance(800 * time.Millisecond)
	}
	for _, deg := range []string{"90", "180", "270"} {
		turn()
		app.Screenshot("office/overview-" + deg)
	}
	turn()
	app.Key("=")
	app.Advance(1500 * time.Millisecond)
	visit("engineering")
	app.Screenshot("office/engineering")
	// Half a glance later (pose.go typingGlance) the active typist's head has moved from the screen to the keys.
	app.Advance(1390 * time.Millisecond)
	app.Screenshot("office/engineering-typing")
	// Seen from the windows the room's back wall and boards are cut away.
	turn()
	turn()
	app.Screenshot("office/engineering-turned")
	turn()
	turn()
	for _, room := range []string{"design", "product", "data", "launch", "marketing", "ops", "meeting", "lounge"} {
		visit(room)
		app.Screenshot("office/" + room)
	}
	// Halfway along a long trip the CEO is in a corridor.
	app.Press("id:studio-map")
	app.Press("id:studio-room-security")
	app.Press("id:studio-close")
	app.Advance(1200 * time.Millisecond)
	app.Screenshot("office/walk")
	app.Advance(5 * time.Second)
	app.Screenshot("office/security")
	visit("support")
	app.Screenshot("office/support")
	app.Press("id:studio-interact")
	app.WaitFor("id:studio-npc-3", 4*time.Second)
	app.Press("id:studio-npc-3")
	app.Advance(2 * time.Second)
	app.Screenshot("office/closeup")
	app.Advance(460 * time.Millisecond)
	app.Screenshot("office/portrait-3")
	for _, seat := range []string{"0", "1", "2"} {
		app.Press("id:studio-npc-" + seat)
		app.Advance(1300 * time.Millisecond)
		app.Screenshot("office/portrait-" + seat)
	}
}

// Returning from settings used to retain the outgoing page over the inbox and automatically open the first task.
func JournalReturn(t *testing.T) {
	app, cl, repo := startHomeTestApp(t, 1280, 855, map[string]string{"kaji.home.pinTasks": `{"version":0,"value":false}`})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Star Gate", InitialAgent: &protocol.AgentConfig{Provider: "demo"}, InitialPrompt: "Look around"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:home-surface", 8*time.Second)
	// Finish the same demo turn as the modal flow before leaving Home. A pending question navigates to its agent.
	app.WaitFor("id:home-section-ready >> id:home-select-"+ws.Workspace.ID, 15*time.Second)
	fixture.OpenSettingsSection(app, state.SettingsDaemon)
	app.Settle()
	app.Press("id:btn-settings-back")
	app.WaitFor("id:home-surface", 5*time.Second)
	app.Advance(45 * time.Millisecond)
	if app.Exists("id:screen-settings") || app.Exists("id:home-detail") || app.Exists("id:left-sidebar") {
		t.Fatal("another page obscures the task list")
	}
	app.WaitFor("id:journal-guide-art", 3*time.Second)
	if app.Exists("id:campus-gpu") {
		t.Fatal("direct journal launch started the map renderer")
	}
	app.Screenshot("campus/return-transition")
	app.Hover("id:gear-guide")
	app.Advance(350 * time.Millisecond)
	app.Settle()
	app.Screenshot("campus/return-home")
	if !fixture.Headless() {
		// Sample Mira's light tunic in the middle of the left pane, away from the quest and dialogue. An opaque hover layer used to cover the entire character.
		frame := app.Capture()
		w, h := frame.Bounds().Dx(), frame.Bounds().Dy()
		bright, samples := 0, 0
		for y := h * 2 / 5; y < h*3/5; y += 4 {
			for x := w / 10; x < w*18/100; x += 4 {
				r, g, b, _ := frame.At(x, y).RGBA()
				if r > 0xb000 && g > 0xa000 && b > 0x9000 {
					bright++
				}
				samples++
			}
		}
		if bright*20 < samples {
			t.Fatal("hover obscured the guide")
		}
	}
	app.Press("id:btn-toggle-sidebar")
	app.WaitFor("id:left-sidebar", 3*time.Second)
	app.Press("id:btn-toggle-sidebar")
	app.WaitForGone("id:left-sidebar", 3*time.Second)
	app.Press("id:home-select-" + ws.Workspace.ID)
	app.WaitFor("id:home-detail-close", 5*time.Second)
	app.Press("id:home-detail-close")
	app.WaitForGone("id:home-detail", 3*time.Second)
	app.Press("id:campus-explore")
	app.WaitFor("id:campus-floor", 5*time.Second)
	app.WaitForGone("id:journal-guide-art", 3*time.Second)
}

// Campus starts with the same empty game preferences as a new installation.
// Every destination has a reachable operational panel and a return route.
func Campus(t *testing.T) {
	// Seed the project before the initial snapshot. The tour must not race project discovery when it reaches the archive.
	app, host, repo := startHomeTestApp(t, 1440, 960, map[string]string{"kaji.campus.startInTools": `{"version":0,"value":false}`, "kaji.home.pinTasks": `{"version":0,"value":false}`})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if _, err := host.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Skyport tests", InitialAgent: &protocol.AgentConfig{Provider: "demo"}}); err != nil {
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
		app.Press("id:sky-compass")
		app.Press("id:travel-" + r.room)
		app.Advance(300 * time.Millisecond)
		app.Screenshot("campus/" + r.room)
		if r.room == "plaza" {
			floor := app.Find("id:campus-floor").WindowFrame()
			app.PressAt("id:campus-floor", core.Point{X: floor.Size.Width * .55, Y: floor.Size.Height * .46})
			// 750 ms after the tap the dialogue has opened while the camera is still wide: the CEO faces Mira, Ken and Luna standing full length with their capes hanging, which checks the skinned rigs' rest pose, scale and cape layers on the real renderer. plaza-talk below is the close-up.
			app.Advance(750 * time.Millisecond)
			app.Screenshot("campus/plaza-greet")
			app.Advance(750 * time.Millisecond)
		} else {
			app.Press("id:campus-talk")
		}
		app.WaitFor("id:campus-dialogue", 4*time.Second)
		if r.room == "plaza" {
			app.Advance(450 * time.Millisecond)
			app.Screenshot("campus/plaza-talk")
		}
		app.Press("id:campus-dismiss")
		app.Press("id:campus-journal")
		app.WaitFor("id:"+r.desk, 8*time.Second)
		app.WaitFor("id:campus-ribbon", 3*time.Second)
		app.Advance(300 * time.Millisecond)
		app.Screenshot("campus/" + r.room + "-journal")
		switch r.room {
		case "plaza":
			app.Press("id:plaza-letter")
			app.WaitFor("id:home-dispatch-bar", 4*time.Second)
		case "archive":
			app.WaitFor("id:archive-shelf", 3*time.Second)
			if app.Exists("id:projects-shared-paths") {
				t.Fatal("travel opened the project editor before choosing a project")
			}
			app.Press("id:archive-shelf >> role:button")
			app.WaitFor("id:projects-shared-paths", 3*time.Second)
			app.Press("id:archive-return")
			app.WaitFor("id:archive-shelf", 3*time.Second)
		case "guild":
			app.WaitFor("id:guild-party >> id:bots-hub-row-river", 3*time.Second)
		case "atelier":
			for _, k := range shellkit.WorkspacePanes {
				app.Press("id:station-" + string(k))
				target := "pane-" + string(k)
				if k == state.PaneDesign {
					target = "design-brief"
				}
				app.WaitFor("id:"+target, 5*time.Second)
				app.Advance(300 * time.Millisecond)
				app.Screenshot("campus/pane-" + string(k))
				switch k {
				case state.PaneDiff, state.PaneGit, state.PaneEditor, state.PaneTerminal:
					id := "id:equipment-" + string(k)
					app.WaitFor(id, 3*time.Second)
					if app.Exists(id + "-actions") {
						t.Fatal("unopened equipment obscured the station", k)
					}
					app.Press(id)
					app.WaitFor(id+"-actions", 3*time.Second)
					app.Press(id)
					app.WaitForGone(id+"-actions", 3*time.Second)
				case state.PaneScripts:
					app.Press("id:script-env")
					app.WaitFor("id:ws-env-key-input", 3*time.Second)
					app.Press("id:script-secrets")
					app.WaitFor("id:ws-secrets", 3*time.Second)
					app.WaitForGone("id:ws-env-key-input", 3*time.Second)
					app.Press("id:script-runbook")
				}
				if k == state.PaneBrowser {
					app.WaitFor("id:browser-compass", 3*time.Second)
					for _, id := range []string{"left-sidebar", "desktop-explorer-panel", "workspace-documents", "ws-header", "browser-navigation"} {
						if app.Exists("id:" + id) {
							t.Fatal("a parked tool covered the scene", id)
						}
					}
					for _, pair := range [][2]string{{"atelier-files", "desktop-explorer-panel"}, {"atelier-tasks", "left-sidebar"}, {"atelier-details", "workspace-documents"}} {
						app.Press("id:" + pair[0])
						app.WaitFor("id:"+pair[1], 4*time.Second)
						app.Press("id:" + pair[0])
						app.WaitForGone("id:"+pair[1], 4*time.Second)
					}
					app.WaitFor("id:browser-compass", 3*time.Second)
				}
			}
		case "mill":
			app.WaitFor("id:mill-dial >> id:schedules-new-btn", 3*time.Second)
			app.Press("id:automations-tab-workflows")
			app.WaitFor("id:campus-ribbon >> text:Workflows  ·  0", 3*time.Second)
			app.Press("id:automations-tab-schedules")
			app.WaitFor("id:campus-ribbon >> text:Schedules  ·  0", 3*time.Second)
		case "relay":
			app.WaitFor("id:relay-chart", 3*time.Second)
			if app.Exists("id:settings-detail-host") {
				t.Fatal("the relay opened a form on arrival")
			}
			app.Press("id:settings-nav-appearance")
			app.WaitFor("id:settings-page-appearance", 4*time.Second)
			app.Press("id:relay-return")
			app.WaitFor("id:relay-chart", 3*time.Second)
			fixture.SelectSettingsSection(app, state.SettingsProviders)
			app.WaitFor("id:settings-page-providers", 4*time.Second)
			app.Press("id:provider-detail-demo")
			app.WaitFor("id:provider-detail-dialog", 3*time.Second)
			app.Press("id:provider-detail-close")
			app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
			app.Press("id:relay-return")
			app.WaitFor("id:relay-chart", 3*time.Second)
			for _, sec := range state.SettingsSections {
				fixture.SelectSettingsSection(app, sec.ID)
				app.WaitFor("id:settings-page-"+sec.ID, 4*time.Second)
				app.WaitFor("id:campus-ribbon", 2*time.Second)
				app.Advance(300 * time.Millisecond)
				app.Screenshot("campus/setting-" + sec.ID)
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
	app.Press("id:sky-compass")
	app.Press("id:travel-product")
	app.WaitFor("id:studio-floor", 5*time.Second)
	if app.Exists("id:campus-leave-studio") {
		t.Fatal("campus shortcut visible in office")
	}
	// The floor map button sits under the opening overlay until the scene has loaded and faded in.
	waitStudioReady(app)
	app.Press("id:studio-map")
	app.WaitFor("id:studio-room-design", 5*time.Second)
	app.Press("id:studio-close")
	app.Key("mod+,")
	app.WaitFor("id:screen-settings", 5*time.Second)
	app.Press("id:campus-explore")
	app.WaitFor("id:campus-map", 6*time.Second)
	app.Press("id:sky-compass")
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

// CampusQuest commissions and accepts a team without mounting the desktop tools.
func CampusQuest(t *testing.T) {
	app, daemon := fixture.StartTestApp(t, 1440, 960, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	host := fixture.DialTestDaemon(t, daemon)
	app.WaitFor("id:campus-map", 8*time.Second)
	app.Advance(800 * time.Millisecond)
	app.Screenshot("quest/gate")
	app.Press("id:sky-jump")
	app.Advance(320 * time.Millisecond)
	app.Screenshot("quest/jump")
	app.Advance(650 * time.Millisecond)
	floor := app.Find("id:campus-floor").WindowFrame()
	app.PressAt("id:campus-floor", core.Point{X: floor.Size.Width * .729, Y: floor.Size.Height * .565})
	app.Advance(1600 * time.Millisecond)
	app.WaitFor("id:campus >> text:/seven lost stars   1/", 4*time.Second)
	app.Press("id:sky-compass")
	app.Screenshot("quest/atlas")
	app.Press("id:atlas-close")
	for _, id := range []string{"plaza", "archive", "guild", "atelier"} {
		app.Press("id:campus-talk")
		app.Advance(520 * time.Millisecond)
		app.Screenshot("quest/" + id)
		app.Press("id:campus-action-0")
		if app.Exists("id:campus-desk") {
			t.Fatal("commission escaped to tools", id)
		}
	}
	app.Type("id:quest-brief", "Plan the moon festival")
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:quest-seal") })
	app.Press("id:quest-seal")
	app.WaitFor("id:campus-talk", 15*time.Second)
	app.Press("id:campus-talk")
	app.WaitFor("id:campus-action-0 >> text:/Accept milestone/", 18*time.Second)
	app.Advance(540 * time.Millisecond)
	app.Screenshot("quest/review")
	app.Press("id:campus-action-0")
	app.WaitFor("id:campus-action-0 >> text:/Festival lights/", 8*time.Second)
	app.Press("id:campus-action-0")
	app.WaitFor("id:campus >> text:/150 XP/", 4*time.Second)
	app.Advance(450 * time.Millisecond)
	app.Screenshot("quest/festival")
	if app.Exists("id:campus-desk") {
		t.Fatal("reward escaped to tools")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	items, err := host.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil || len(items) != 1 || items[0].Status != protocol.BotItemClosed || items[0].Studio == nil || len(items[0].Studio.Hires) != 2 {
		t.Fatal("missing accepted two-person crew", err)
	}
	// A second client commissions the host while the desktop is exploring.
	// Its review should surface in-world without changing districts.
	_, err = host.StudioOrder(ctx, protocol.StudioOrder{BotID: items[0].BotID, Room: "product", Seats: 1, Brief: "A delivery from the terminal"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:sky-report", 18*time.Second)
	app.WaitFor("id:campus-map", 2*time.Second)
	app.Press("id:sky-report")
	app.WaitFor("id:campus-action-0 >> text:/125 XP/", 4*time.Second)
	app.Press("id:campus-action-0")
	app.WaitFor("id:campus-action-0 >> text:/Festival lights/", 8*time.Second)
	app.Press("id:campus-dismiss")
	app.WaitFor("id:campus >> text:/275 XP/", 5*time.Second)
	app.WaitForGone("id:sky-report", 3*time.Second)
}

// CampusStars clicks the seven visible beacons in the starting camera of
// each district. The award requires approaching them on foot, not visiting.
func CampusStars(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1440, 960, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:campus-map", 8*time.Second)
	for i, d := range []struct {
		room string
		x, y core.Points
	}{
		{"plaza", .729, .56}, {"archive", .221, .549}, {"guild", .862, .591}, {"atelier", .201, .607},
		{"observatory", .623, .525}, {"mill", .335, .52}, {"relay", .776, .584},
	} {
		app.Press("id:sky-compass")
		app.Press("id:travel-" + d.room)
		app.Advance(200 * time.Millisecond)
		floor := app.Find("id:campus-floor").WindowFrame()
		app.PressAt("id:campus-floor", core.Point{X: floor.Size.Width * d.x, Y: floor.Size.Height * d.y})
		app.Advance(1700 * time.Millisecond)
		if i == 6 {
			app.WaitFor("id:campus >> text:/Pip joined/", 3*time.Second)
		} else {
			app.WaitFor("id:campus >> text:/seven lost stars   "+strconv.Itoa(i+1)+"/", 3*time.Second)
		}
	}
	app.Screenshot("quest/spirit")
	app.Press("id:sky-compass")
	app.Press("id:travel-plaza")
	app.WaitFor("id:campus >> text:/Pip joined/", 3*time.Second)
}

// CampusEquipment checks navigation from the world, the quick slots and the compact radio against one host. Looking through equipment must never run work.
func CampusEquipment(t *testing.T) {
	app, daemon := fixture.StartTestApp(t, 1440, 960, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	host := fixture.DialTestDaemon(t, daemon)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if _, err := host.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Moonlight workshop", InitialAgent: &protocol.AgentConfig{Provider: "demo"}}); err != nil {
		t.Fatal(err)
	}
	wait := func(id string) { t.Helper(); app.WaitFor("id:"+id, 8*time.Second) }
	press := func(id string) { t.Helper(); wait(id); app.Press("id:" + id) }
	shot := func(name string) { app.Advance(450 * time.Millisecond); app.Screenshot("equipment/" + name) }
	closeMenu := func() { press("gear-close"); app.WaitForGone("id:gear-inventory", 4*time.Second) }
	press("sky-pack")
	for _, id := range []string{"plaza", "archive", "guild", "product", "atelier", "observatory", "mill", "relay"} {
		wait("gear-" + id)
	}
	press("gear-quest")
	wait("campus-dialogue")
	press("campus-dismiss")
	press("sky-pack")
	press("equip-archive")
	shot("routes")
	press("gear-page-1")
	for _, k := range shellkit.WorkspacePanes {
		wait("gear-pane-" + string(k))
	}
	press("equip-pane-chat")
	shot("tools")
	press("gear-page-2")
	for _, sec := range state.SettingsSections {
		if !app.Exists("id:gear-setting-" + sec.ID) {
			t.Fatal("missing section", sec.ID)
		}
	}
	press("equip-setting-general")
	if app.Enabled("id:equip-setting-appearance") {
		t.Fatal("fourth slot replaced equipment")
	}
	shot("settings")
	closeMenu()
	shot("quick")
	press("slot-setting-general")
	wait("settings-page-general")
	shot("general")
	press("gear-desk")
	press("gear-setting-appearance")
	wait("settings-page-appearance")
	shot("appearance")
	press("campus-explore")
	press("slot-pane-chat")
	wait("pane-chat")
	shot("chat")
	press("campus-explore")
	press("slot-archive")
	wait("screen-projects")
	shot("archive")
	press("campus-explore")
	app.Resize(390, 844)
	wait("field-radio")
	shot("radio")
	press("radio-pack")
	shot("pack-phone")
	press("equip-setting-general")
	closeMenu()
	app.WaitForGone("id:slot-setting-general", 3*time.Second)
	press("radio-tools")
	wait("tab-bar")
	shot("channels")
	fixture.PressMobileTab(app, 3)
	wait("more-surface")
	shot("links")
	press("gear-radio")
	press("gear-page-0")
	press("equip-guild")
	press("gear-page-2")
	press("gear-setting-bots")
	press("settings-bots-enabled-switch")
	app.WaitForGone("id:tab-bots", 5*time.Second)
	press("gear-radio")
	press("gear-page-0")
	if app.Enabled("id:gear-guild") || !app.Enabled("id:equip-guild") {
		t.Fatal("a disabled guild must still allow removing the pin")
	}
	press("equip-guild")
	closeMenu()
	if app.Exists("id:campus-floor") || app.Exists("id:studio-gpu") {
		t.Fatal("phone mounted a local world")
	}
	items, err := host.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil || len(items) != 0 {
		t.Fatal("navigation commissioned a team", err)
	}
}

// StudioReactions captures the same seat and framing across the six rigs and work phases.
func StudioReactions(t *testing.T) {
	if fixture.Headless() {
		t.Skip("requires the native 3D renderer")
	}
	var set func(string, int)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phase := core.NewSignal(cx, "building")
		look := core.NewSignal(cx, 14)
		set = func(value string, outfit int) { cx.Post(func() { phase.Set(value); look.Set(outfit) }) }
		return studio.View(cx, func() studio.Floor {
			c := studio.Crew{Room: "meeting", Phase: phase.Get(), Active: -1}
			if c.Phase == "talking" {
				c.Active = 1
			}
			c.Names[1], c.Employees[1], c.Looks[1] = "Ari", "employee-ari", look.Get()
			crews := &[12]studio.Crew{c}
			return studio.Floor{Room: c.Room, Names: c.Names, Active: c.Active, Selected: 1, Closeup: true, Menu: true, Office: true, Crews: crews}
		}, func(int) {}, func(string) {})
	}, nsgotest.Size(1220, 920), fixture.FocusingViews())
	app.WaitFor("id:studio-floor", 6*time.Second)
	// Match the 3.34 s blink cycle for seat 1 and let the camera settle before each series.
	for i, name := range []string{"ken", "mira", "luna", "scout", "pilot", "maker"} {
		look := []int{14, 13, 15, 16, 17, 18}[i]
		set("building", look)
		wait := 1270 * time.Millisecond
		if i > 0 {
			wait += 210 * time.Millisecond
		}
		app.Advance(wait)
		prefix := "reactions-" + name + "/"
		app.Screenshot(prefix + "building")
		app.Advance(248 * time.Millisecond)
		app.Screenshot(prefix + "blink")
		// Each blink falls at a different point in the speech cadence. Sample an open vowel before the next pause.
		vowel := []time.Duration{420, 360, 460, 130, 440, 380}[i] * time.Millisecond
		for j, phase := range []string{"talking", "stopped", "review", "idle"} {
			set(phase, look)
			app.Advance([...]time.Duration{vowel, 806*time.Millisecond - vowel, 403 * time.Millisecond, 403 * time.Millisecond}[j])
			app.Screenshot(prefix + phase)
		}
	}
}

// StudioSmallCompany: a three-floor software company with two specialists per room shows only its own floors, in the lift and in the tower, names its rooms as a software company and offers no more seats than a room has desks. A company that closes a floor while the CEO stands on it moves the view to the top floor left.
func StudioSmallCompany(t *testing.T) {
	opts := []nsgotest.Option{fixture.FocusingViews(), nsgotest.Size(1100, 760)}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	d := fixture.StartTestDaemon(t)
	host := fixture.DialTestDaemon(t, d)
	p := protocol.DefaultStudioProfile()
	p.Kind, p.Floors, p.Hires, p.Seats = protocol.StudioKindSoftware, 3, 2, 2
	p, err := host.SetStudioProfile(studioRequest(t), p)
	if err != nil {
		t.Fatal(err)
	}
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, opts...)
	app.WaitFor("id:nav-studio", 6*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-map", 6*time.Second)
	waitStudioReady(app)

	app.Press("id:studio-map")
	app.WaitFor("id:studio-room-product >> text:/Demo center/", 4*time.Second)
	app.Press("id:studio-room-lobby")
	app.WaitFor("id:studio-call-lift >> text:/1–3F/", 4*time.Second)
	app.Press("id:studio-close")

	app.Press("id:studio-company")
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:studio-elevator") })
	app.WaitFor("id:studio-elevator-3 >> text:/^3F · /", 3*time.Second)
	for _, gone := range []string{"id:studio-elevator-4", "id:studio-elevator-5"} {
		if app.Exists(gone) {
			t.Fatalf("a three-floor company offers %s", gone)
		}
	}
	app.Press("id:studio-elevator")
	app.WaitForGone("id:studio-dialog", 3*time.Second)
	app.WaitFor("id:studio-company >> text:/^2F · /", 4*time.Second)
	app.Press("id:studio-map")
	app.WaitFor("id:studio-room-product >> text:/Product management/", 4*time.Second)
	app.Press("id:studio-room-product")
	app.WaitFor("id:studio-brief", 4*time.Second)
	app.WaitFor("id:studio-seats >> text:/· 2$/", 3*time.Second)
	app.Press("id:studio-seats")
	app.WaitFor("id:studio-limit-2", 3*time.Second)
	if app.Exists("id:studio-limit-3") {
		t.Fatal("the seat picker offers more seats than a room has desks")
	}
	app.Press("id:studio-limit-1")
	app.WaitFor("id:studio-seats >> text:/· 1$/", 3*time.Second)
	app.Press("id:studio-close")

	app.Press("id:studio-live")
	app.WaitFor("id:studio-live-data", 4*time.Second)
	app.Press("id:studio-live-close")
	app.WaitForGone("id:studio-live-board", 4*time.Second)

	p.Floors = 1
	if _, err := host.SetStudioProfile(studioRequest(t), p); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:studio-company >> text:/^1F · /", 5*time.Second)
	app.Press("id:studio-map")
	app.Press("id:studio-room-lobby")
	app.WaitFor("id:studio-lobby", 3*time.Second)
	if app.Exists("id:studio-call-lift") {
		t.Fatal("a one-floor company still offers the lift")
	}
}

// Beach checks the round trip without changing the active district or starting a task.
func Beach(t *testing.T) {
	app, daemon := fixture.StartTestApp(t, 1440, 960, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:campus-map", 10*time.Second)
	app.Press("id:sky-compass")
	app.WaitFor("id:sky-atlas", 4*time.Second)
	app.Settle()
	app.Screenshot("beach/atlas")
	app.WaitFor("id:travel-beach", 2*time.Second)
	app.Press("id:travel-beach")
	app.WaitFor("id:beach-scene", 5*time.Second)
	app.WaitForGone("id:campus-floor", 3*time.Second)
	app.Advance(300 * time.Millisecond)
	app.Screenshot("beach/cove")
	app.Pan("id:beach-scene", core.Point{X: -20}, core.Point{X: -210, Y: -45})
	app.Advance(250 * time.Millisecond)
	app.Screenshot("beach/look")
	app.Press("id:beach-time")
	app.WaitFor("id:beach-time >> text:Daylight", 3*time.Second)
	app.Press("id:beach-east")
	app.Advance(3 * time.Second)
	app.Screenshot("beach/sunset")
	app.WaitFor("id:beach-scene >> text:Beach huts", 3*time.Second)
	app.Press("id:beach-east")
	app.Advance(5 * time.Second)
	app.WaitFor("id:beach-scene >> text:West pier", 3*time.Second)
	app.Screenshot("beach/pier")
	app.Press("id:beach-map")
	app.WaitFor("id:sky-atlas", 3*time.Second)
	app.Press("id:atlas-close")
	app.WaitFor("id:campus-map", 5*time.Second)
	app.WaitFor("id:campus-floor", 5*time.Second)
	app.Resize(390, 844)
	app.WaitFor("id:field-radio", 5*time.Second)
	app.Settle()
	app.Screenshot("beach/radio")
	app.Press("id:radio-beach")
	app.WaitFor("id:beach-waterfront", 3*time.Second)
	app.Settle()
	app.Screenshot("beach/phone")
	app.Back()
	app.WaitFor("id:field-radio", 5*time.Second)
	host := fixture.DialTestDaemon(t, daemon)
	if spaces, err := host.ListWorkspaces(t.Context(), true); err != nil || len(spaces) != 0 {
		t.Fatalf("beach trip created workspaces: %d, err=%v", len(spaces), err)
	}
}

// FieldConsole checks the compact launcher independently of the desktop atlas.
func FieldConsole(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 390, 844, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:field-radio", 6*time.Second)
	for _, size := range []core.Size{{Width: 390, Height: 844}, {Width: 372, Height: 791}, {Width: 320, Height: 640}} {
		if size.Width != 390 {
			app.Resize(size.Width, size.Height)
		}
		app.Settle()
		app.Screenshot("field/console-" + strconv.Itoa(int(size.Width)))
		for _, id := range []string{"radio-city", "radio-beach", "radio-pack", "radio-tools", "radio-transmission", "radio-choice-0", "radio-choice-1", "radio-choice-2", "radio-gate", "radio-log", "radio-studio"} {
			f := app.Find("id:" + id).WindowFrame()
			if f.Size.Width <= 0 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > size.Width+1 {
				t.Fatalf("%s clipped at %v: %v", id, size, f)
			}
		}
		city := app.Find("id:radio-city").WindowFrame()
		beach := app.Find("id:radio-beach").WindowFrame()
		guide := app.Find("id:radio-transmission").WindowFrame()
		if city.Size.Height < 96 || beach.Size.Height < 96 || city.Origin.X+city.Size.Width > beach.Origin.X || city.Origin.Y+city.Size.Height > guide.Origin.Y || guide.Size.Height > 200 {
			t.Fatalf("expected two scene covers above a compact guide at %v, got %v %v %v", size, city, beach, guide)
		}
	}
}

// City visits both sides of the boulevard and returns without starting a task.
func City(t *testing.T) {
	app, daemon := fixture.StartTestApp(t, 1440, 960, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	waitFrame := func() {
		// GPU callbacks on a target need the simulation clock to advance, not just a settled layout.
		app.Advance(350 * time.Millisecond)
		if !fixture.Headless() {
			for i := 0; i < 20 && app.Exists("id:city-loading"); i++ {
				app.Advance(100 * time.Millisecond)
			}
			app.WaitForGone("id:city-loading", 5*time.Second)
			app.Advance(150 * time.Millisecond)
		}
	}
	app.WaitFor("id:campus-map", 10*time.Second)
	app.Press("id:sky-compass")
	app.WaitFor("id:sky-atlas", 4*time.Second)
	app.Settle()
	for _, id := range []string{"travel-city", "travel-beach"} {
		size := app.Find("id:" + id).WindowFrame().Size
		if size.Width < 480 || size.Height < 240 {
			t.Fatalf("%s has no full-size destination cover: %v", id, size)
		}
	}
	app.Screenshot("city/atlas")
	app.Press("id:travel-city")
	app.WaitFor("id:city-street", 5*time.Second)
	app.WaitForGone("id:campus-floor", 3*time.Second)
	waitFrame()
	app.Screenshot("city/day")
	app.Press("id:city-enter")
	app.Advance(2250 * time.Millisecond)
	app.WaitFor("id:city-game", 3*time.Second)
	app.Settle()
	app.Screenshot("city/cafe")
	var recipe []string
	for _, txt := range app.Texts() {
		if strings.Contains(txt, "→") {
			recipe = strings.Split(txt, "  →  ")
			break
		}
	}
	if len(recipe) != 3 {
		t.Fatalf("missing café order: %v", recipe)
	}
	for _, name := range recipe {
		key, ok := map[string]string{"Espresso": "0", "Milk": "1", "Ice": "2"}[name]
		if !ok {
			t.Fatalf("unexpected ingredient %q", name)
		}
		app.Press("id:city-key-" + key)
	}
	app.WaitFor("text:Stamp collected", 2*time.Second)
	app.Press("id:city-repeat")
	app.WaitForGone("text:Stamp collected", 2*time.Second)
	app.Back()
	app.WaitFor("id:city-tram >> text:Tram stops  1 / 6", 2*time.Second)
	app.Press("id:city-time")
	waitFrame()
	app.Screenshot("city/night")
	app.Pan("id:city-scene", core.Point{}, core.Point{X: -840})
	app.Advance(350 * time.Millisecond)
	app.Screenshot("city/look")
	app.Press("id:city-tram")
	app.Press("id:city-stop-4")
	app.PressAt("id:city-street", core.Point{X: 720, Y: 460})
	app.Advance(2500 * time.Millisecond)
	app.WaitFor("id:city-game >> text:Vinyl Club", 3*time.Second)
	app.Press("id:city-close")
	app.Press("id:city-tram")
	app.Press("id:city-stop-1")
	app.Press("id:city-next")
	app.Advance(2100 * time.Millisecond)
	app.WaitFor("id:city-enter >> text:Pixel Arcade · Enter", 3*time.Second)
	for _, i := range []int{0, 2, 3, 4, 5} {
		app.Press("id:city-tram")
		app.Press("id:city-stop-" + strconv.Itoa(i))
		app.Press("id:city-enter")
		app.Advance(2250 * time.Millisecond)
		app.WaitFor("id:city-game", 2*time.Second)
		app.Screenshot("city/room" + strconv.Itoa(i))
		app.Press("id:city-key-0")
		app.Press("id:city-close")
	}
	app.Press("id:city-back")
	app.WaitFor("id:sky-atlas", 4*time.Second)
	app.Resize(804, 780)
	app.Settle()
	app.Screenshot("city/atlas-small")
	for _, room := range []string{"plaza", "archive", "guild", "product", "atelier", "observatory", "mill", "relay"} {
		target := app.Find("id:travel-" + room).WindowFrame()
		if target.Size.Width < 220 || target.Size.Height < 44 {
			t.Fatalf("narrow atlas target %s: %v", room, target)
		}
	}
	app.Press("id:atlas-close")
	app.Resize(390, 844)
	app.WaitFor("id:field-radio", 5*time.Second)
	app.Settle()
	app.Screenshot("city/radio")
	app.Press("id:radio-city")
	app.WaitFor("id:city-street", 4*time.Second)
	app.WaitFor("id:city-tram >> text:Tram stops  1 / 6", 3*time.Second)
	waitFrame()
	app.Screenshot("city/phone")
	app.Press("id:city-tram")
	app.Press("id:city-stop-5")
	app.Press("id:city-enter")
	app.Advance(2250 * time.Millisecond)
	app.WaitFor("id:city-game", 2*time.Second)
	app.Settle()
	app.Screenshot("city/sky")
	app.Back()
	app.WaitFor("id:city-street", 3*time.Second)
	app.Back()
	app.WaitFor("id:field-radio", 5*time.Second)
	host := fixture.DialTestDaemon(t, daemon)
	if spaces, err := host.ListWorkspaces(t.Context(), true); err != nil || len(spaces) != 0 {
		t.Fatalf("city trip created workspaces: %d, err=%v", len(spaces), err)
	}
}

func CampusWalk(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1440, 960, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:campus-map", 10*time.Second)
	app.Advance(time.Second)
	app.Screenshot("promenade/gate")
	app.Pan("id:campus-floor", core.Point{}, core.Point{X: 152})
	app.Advance(300 * time.Millisecond)
	app.Screenshot("promenade/east")
	app.Press("id:walk-east")
	app.Advance(1100 * time.Millisecond)
	app.Screenshot("promenade/bridge")
	app.Advance(2 * time.Second)
	app.WaitFor("id:walk-west >> text:Star Gate", 4*time.Second)
	app.Screenshot("promenade/guild")
	app.Press("id:campus-talk")
	app.WaitFor("id:campus-dialogue", 4*time.Second)
	app.Press("id:campus-dismiss")
	app.Press("id:walk-west")
	app.Advance(3 * time.Second)
	app.WaitFor("id:walk-east >> text:Guild garden", 4*time.Second)
	app.Press("id:sky-compass")
	app.Press("id:travel-observatory")
	app.WaitFor("id:walk-west >> text:Atelier", 4*time.Second)
	if app.Exists("id:walk-east") {
		t.Fatal("east link beyond observatory")
	}
	app.Press("id:sky-compass")
	app.Press("id:travel-relay")
	app.WaitFor("id:walk-east >> text:Clock tower", 4*time.Second)
	if app.Exists("id:walk-west") {
		t.Fatal("west link beyond signal house")
	}
	app.Resize(600, 640)
	app.WaitFor("id:walk-east", 5*time.Second)
	app.Advance(300 * time.Millisecond)
	app.Screenshot("promenade/compact")
	app.Press("id:walk-east")
	app.Advance(3 * time.Second)
	app.WaitFor("id:walk-west", 5*time.Second)
}

func CampusGate(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1440, 960, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:campus-map", 12*time.Second)
	app.Advance(time.Second)
	app.Screenshot("ground/plaza")
	app.Pan("id:campus-floor", core.Point{}, core.Point{X: 152})
	app.Advance(300 * time.Millisecond)
	app.Screenshot("ground/east")
	app.Press("id:sky-compass")
	app.Press("id:travel-product")
	app.WaitFor("id:studio-floor", 15*time.Second)
	app.Advance(time.Second)
	waitStudioReady(app)
	app.Screenshot("ground/office")
	app.Press("id:studio-exit")
	for range 24 {
		app.Advance(400 * time.Millisecond)
		if app.Exists("id:walk-city") {
			break
		}
	}
	app.WaitFor("id:walk-city", 5*time.Second)
	app.Advance(time.Second)
	app.Screenshot("ground/gate")
	app.Press("id:walk-city")
	app.Advance(3 * time.Second)
	app.WaitFor("id:city-tram", 8*time.Second)
	app.Advance(700 * time.Millisecond)
	app.Screenshot("ground/avenue")
	app.KeyDown("s")
	app.Advance(300 * time.Millisecond)
	app.KeyUp("s")
	app.WaitFor("id:walk-studio", 8*time.Second)
	app.Advance(time.Second)
	app.Screenshot("ground/return")
	app.Press("id:walk-studio")
	app.Advance(3 * time.Second)
	app.WaitFor("id:studio-floor", 15*time.Second)
}
