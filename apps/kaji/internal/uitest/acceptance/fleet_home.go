//go:build !js

package acceptance

import (
	"context"
	"os"
	"path/filepath"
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

// acceptFleetEnv is a daemon with one git project, an SDK client to it and the app on top.
type acceptFleetEnv struct {
	t    *testing.T
	ctx  context.Context
	app  *nsgotest.App
	cl   *client.Client
	repo string
	proj protocol.Project
}

func startAcceptFleetEnv(t *testing.T, width, height core.Points) *acceptFleetEnv {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	t.Cleanup(cancel)
	cl := fixture.DialTestDaemon(t, d)
	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "accept-fleet-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	fixture.RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Payments service\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "payments"})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(width, height), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	return &acceptFleetEnv{t: t, ctx: ctx, app: app, cl: cl, repo: repo, proj: proj}
}

func (e *acceptFleetEnv) workspace(id string) protocol.Workspace {
	e.t.Helper()
	list, err := e.cl.ListWorkspaces(e.ctx, true)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, w := range list {
		if w.ID == id {
			return w
		}
	}
	e.t.Fatalf("workspace %s not found", id)
	return protocol.Workspace{}
}

func (e *acceptFleetEnv) shot(name string) {
	fixture.ExpireToasts(e.app)
	e.app.HoverOut()
	e.app.Settle()
	e.app.Screenshot("accept-fleet-home/" + name)
}

// AcceptFleetHome walks the Session Fleet (lanes, KPI counters, the board's cards, settings and auto-run, workspace cards), Projects (edit, save, archived, remove), the Usage dialog and Home's triage actions (filter, collapse, snooze, wake, done, dispatch chips) against a real daemon with the demo agent.
func AcceptFleetHome(t *testing.T) {
	e := startAcceptFleetEnv(t, 1440, 900)
	app, cl, ctx := e.app, e.cl, e.ctx
	demo := &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}

	// A finished workspace (In review by its session) and one with no session yet (To do).
	checkout, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: e.proj.ID, Cwd: e.repo, Title: "Checkout flow", InitialSession: demo, InitialPrompt: "Tidy the checkout handler"})
	if err != nil || checkout.Session == nil {
		t.Fatalf("create checkout: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, checkout.Session.ID, 15000); err != nil {
		t.Fatal(err)
	}
	search, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: e.proj.ID, Cwd: e.repo, Title: "Search index"})
	if err != nil {
		t.Fatal(err)
	}
	checkoutID, searchID := checkout.Workspace.ID, search.Workspace.ID
	app.WaitFor("id:ws-row-"+checkoutID, 5*time.Second)
	app.WaitFor("id:ws-row-"+searchID, 5*time.Second)

	// 1. Fleet's lanes list both workspaces with their columns; the KPI strip counts the one in review.
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 5*time.Second)
	app.WaitFor("id:fleet-lanes-list >> id:fleet-lane-"+checkoutID, 5*time.Second)
	app.WaitFor("id:fleet-lane-"+searchID, 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:fleet-kpi-review >> text:1") })
	app.WaitFor("id:fleet-lane-"+searchID+" >> text:Todo", 3*time.Second)
	e.shot("01-fleet-lanes")

	// A lane shown while its session works leaves In Progress once the session stops.
	long, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: e.proj.ID, Cwd: e.repo, Title: "Long task", InitialSession: demo, InitialPrompt: "hello, hang forever"})
	if err != nil || long.Session == nil {
		t.Fatalf("create long task: %v", err)
	}
	longLane := "id:fleet-lane-" + long.Workspace.ID
	app.WaitFor(longLane+" >> text:In Progress", 8*time.Second)
	if err := cl.AbortSession(ctx, long.Session.ID); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(8*time.Second, func() bool {
		return fixture.SessionAttention(t, cl, long.Session.ID).Status != protocol.SessionStatusRunning
	})
	app.WaitUntil(5*time.Second, func() bool { return app.Exists(longLane) && !app.Exists(longLane+" >> text:In Progress") })
	if _, err := cl.ArchiveWorkspace(ctx, long.Workspace.ID, false, false); err != nil {
		t.Fatal(err)
	}
	app.WaitForGone(longLane, 5*time.Second)

	// Done on a lane moves it on the daemon, and its status badge follows.
	app.Press("id:fleet-lane-" + searchID + " >> role:button >> text:Done")
	app.WaitUntil(5*time.Second, func() bool { return e.workspace(searchID).BoardStatus == protocol.BoardDone })
	// The badge reads Done, and the Done button, which would move it to where it already is, is gone.
	app.WaitForGone("id:fleet-lane-"+searchID+" >> role:button >> text:Done", 3*time.Second)
	app.WaitFor("id:fleet-lane-"+searchID+" >> text:Done", 3*time.Second)
	if app.Exists("id:fleet-lane-" + searchID + " >> text:Todo") {
		t.Fatal("the lane's badge still reads To do after Done moved it")
	}
	app.WaitUntil(3*time.Second, func() bool { return app.Exists("id:fleet-kpi-done >> text:1") })
	e.shot("02-fleet-lane-done")

	// A KPI counter opens Home narrowed to its section; the chip clears the filter.
	app.Press("id:fleet-kpi-review")
	app.WaitFor("id:home-surface", 3*time.Second)
	app.WaitFor("id:home-filter >> text:Ready", 3*time.Second)
	app.WaitFor("id:home-section-ready", 3*time.Second)
	if app.Exists("id:home-section-needs") {
		t.Fatal("Home filtered to Ready still lists Needs you")
	}
	e.shot("03-home-filtered-ready")
	app.Press("id:home-filter-clear")
	app.WaitForGone("id:home-filter", 3*time.Second)
	app.WaitFor("id:home-section-needs", 3*time.Second)

	// 2. The board: a card is added, edited from its menu and deleted.
	app.Press("id:nav-fleet")
	app.Press("id:fleet-tab-kanban")
	app.WaitFor("id:board-header", 5*time.Second)
	app.WaitFor("id:board-add-card", 5*time.Second)
	boards, err := cl.ListBoards(ctx, e.proj.ID)
	if err != nil || len(boards) != 1 {
		t.Fatalf("default board: %+v %v", boards, err)
	}
	board := boards[0]
	cardNamed := func(title string) (protocol.BoardCard, bool) {
		res, err := cl.ListBoardCards(ctx, board.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Cards {
			if c.Title == title {
				return c, true
			}
		}
		return protocol.BoardCard{}, false
	}
	// The workspaces not started from a card sit in their columns.
	app.WaitFor("id:kanban-col-in_review >> id:kanban-card-"+checkoutID, 5*time.Second)
	app.WaitFor("id:kanban-col-done >> id:kanban-card-"+searchID, 5*time.Second)
	// All four column headers line up, To do's Add card button included.
	todoH := app.Find("id:kanban-col-header-todo").WindowFrame()
	for _, st := range []string{"in_progress", "in_review", "done"} {
		if h := app.Find("id:kanban-col-header-" + st).WindowFrame(); h.Size.Height != todoH.Size.Height || h.Origin.Y != todoH.Origin.Y {
			t.Fatalf("column header %s %+v does not line up with To do's %+v", st, h, todoH)
		}
	}

	app.Press("id:board-add-card")
	app.WaitFor("id:board-card-form", 3*time.Second)
	if app.Enabled("id:board-card-save") {
		t.Fatal("Save is enabled on a card without a title")
	}
	app.Type("id:board-card-title", "Rate limit the API")
	app.Type("id:board-card-prompt", "Add a rate limiter to the public API")
	e.shot("04-board-card-form")
	app.Press("id:board-card-save")
	var card protocol.BoardCard
	app.WaitUntil(5*time.Second, func() bool {
		var ok bool
		card, ok = cardNamed("Rate limit the API")
		return ok
	})
	app.WaitFor("id:kanban-col-todo >> id:board-card-"+card.ID, 5*time.Second)
	app.WaitForGone("id:board-card-form", 3*time.Second)

	app.Press("id:board-card-menu-" + card.ID)
	app.Press("id:board-card-edit-" + card.ID)
	app.WaitFor("id:board-card-form", 3*time.Second)
	app.Clear("id:board-card-title")
	app.Type("id:board-card-title", "Rate limit the public API")
	app.Press("id:board-card-save")
	app.WaitUntil(5*time.Second, func() bool { _, ok := cardNamed("Rate limit the public API"); return ok })
	app.WaitFor("id:board-card-"+card.ID+" >> text:Rate limit the public API", 3*time.Second)

	app.Press("id:board-card-menu-" + card.ID)
	app.Press("id:board-card-delete-" + card.ID)
	app.WaitForGone("id:board-card-"+card.ID, 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { _, ok := cardNamed("Rate limit the public API"); return !ok })

	// Board settings rename the board and pick its session; auto-run switches on.
	app.Press("id:board-settings")
	app.WaitFor("id:board-settings-panel", 3*time.Second)
	app.Clear("id:board-name")
	app.Type("id:board-name", "Sprint 12")
	app.Press("id:board-provider")
	app.Press("text:Kaji Demo Agent")
	e.shot("05-board-settings")
	app.Press("id:board-settings-save")
	app.WaitForGone("id:board-settings-panel", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		list, _ := cl.ListBoards(ctx, e.proj.ID)
		return len(list) == 1 && list[0].Name == "Sprint 12" && list[0].Provider == "demo"
	})
	app.Press("id:board-autorun")
	// The switch moves on the press, so a second press before the daemon's answer turns it back off.
	if !app.Find("id:board-autorun").Props.Checked {
		t.Fatal("auto-run switch did not move on the press")
	}
	app.WaitUntil(5*time.Second, func() bool {
		list, _ := cl.ListBoards(ctx, e.proj.ID)
		return len(list) == 1 && list[0].AutoRun.Enabled
	})
	// Hours around the present one pause it, and the header says until when.
	now := time.Now()
	until := now.Add(2 * time.Hour)
	app.Press("id:board-settings")
	app.WaitFor("id:board-settings-panel", 3*time.Second)
	app.Type("id:board-pause", "at night")
	if !app.Find("id:board-settings-save").Props.Disabled {
		t.Fatal("pause hours that are none can be saved")
	}
	app.Clear("id:board-pause")
	app.Type("id:board-pause", now.Add(-time.Hour).Format("15:04")+"-"+until.Format("15:04"))
	e.shot("05-board-pause")
	app.Press("id:board-settings-save")
	app.WaitUntil(5*time.Second, func() bool {
		list, _ := cl.ListBoards(ctx, e.proj.ID)
		return len(list) == 1 && list[0].AutoRun.Enabled && list[0].AutoRun.PausedUntil != nil
	})
	app.WaitFor("id:board-paused", 5*time.Second)
	if text := app.Find("id:board-paused").Text(); !strings.Contains(text, until.Format("15:04")) {
		t.Fatalf("the board says it is %q", text)
	}
	app.Press("id:board-autorun")
	app.WaitUntil(5*time.Second, func() bool {
		list, _ := cl.ListBoards(ctx, e.proj.ID)
		return len(list) == 1 && !list[0].AutoRun.Enabled
	})
	app.WaitForGone("id:board-paused", 5*time.Second)

	// A started card lands in review; Send back with a message runs it again, then Accept finishes it.
	if _, err := cl.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: board.ID, Title: "Health check", Prompt: "Add a /healthz endpoint"}); err != nil {
		t.Fatal(err)
	}
	hc, _ := cardNamed("Health check")
	app.WaitFor("id:kanban-col-todo >> id:board-card-"+hc.ID, 5*time.Second)
	app.Press("id:board-card-start-" + hc.ID)
	app.WaitUntil(30*time.Second, func() bool { c, _ := cardNamed(hc.Title); return c.Status == protocol.BoardInReview })
	app.WaitFor("id:kanban-col-in_review >> id:board-card-send-back-"+hc.ID, 5*time.Second)
	app.Press("id:board-card-send-back-" + hc.ID)
	app.WaitFor("id:board-card-send-back-input-"+hc.ID, 3*time.Second)
	app.Type("id:board-card-send-back-input-"+hc.ID, "Also report the build version")
	e.shot("06-board-send-back")
	app.Press("id:board-card-send-back-submit-" + hc.ID)
	app.WaitForGone("id:board-card-send-back-input-"+hc.ID, 3*time.Second)
	app.WaitUntil(30*time.Second, func() bool {
		c, _ := cardNamed(hc.Title)
		return c.Status == protocol.BoardInReview && strings.Contains(c.LastMessage, "build version")
	})
	app.WaitFor("id:board-card-accept-"+hc.ID, 5*time.Second)
	app.Press("id:board-card-accept-" + hc.ID)
	app.WaitUntil(5*time.Second, func() bool { c, _ := cardNamed(hc.Title); return c.Status == protocol.BoardDone })
	app.WaitFor("id:kanban-col-done >> id:board-card-"+hc.ID, 5*time.Second)

	// A workspace card's arrows move it back a column.
	app.Press("id:kanban-card-" + searchID + " >> label:Move left")
	app.WaitUntil(5*time.Second, func() bool { return e.workspace(searchID).BoardStatus == protocol.BoardInReview })
	app.WaitFor("id:kanban-col-in_review >> id:kanban-card-"+searchID, 5*time.Second)
	e.shot("07-board-columns")

	// 3. Clean up opens Projects on its Cleanup tab.
	app.Press("id:fleet-open-cleanup")
	app.WaitFor("id:screen-projects", 3*time.Second)
	app.WaitFor("id:fleet-cleanup", 3*time.Second)

	e.shot("08-projects-cleanup")

	// Projects: the name saves to the daemon.
	app.Press("id:projects-tab-projects")
	nameInput := "id:screen-projects >> role:textbox >> nth=0"
	app.WaitUntil(3*time.Second, func() bool { return app.Exists(nameInput) && app.Find(nameInput).Text == "payments" })
	app.Clear(nameInput)
	app.Type(nameInput, "payments-api")
	app.Press("id:screen-projects >> role:button >> text:Save")
	app.WaitUntil(5*time.Second, func() bool {
		list, _ := cl.ListProjects(ctx)
		return len(list) == 1 && list[0].Name == "payments-api"
	})
	app.WaitFor("text:Project saved", 3*time.Second)
	e.shot("09-projects-saved")

	// Archived lists an archived workspace, and Restore brings it back.
	if _, err := cl.ArchiveWorkspace(ctx, searchID, false, false); err != nil {
		t.Fatal(err)
	}
	app.Press("id:projects-tab-archived")
	app.WaitFor("id:projects-archived-"+searchID, 5*time.Second)
	e.shot("10-projects-archived")
	app.Press("id:projects-archived-restore-" + searchID)
	app.WaitUntil(5*time.Second, func() bool { return !e.workspace(searchID).Archived })
	app.WaitForGone("id:projects-archived-"+searchID, 3*time.Second)

	// 4. Usage opens over the current screen, switches tabs and closes with Escape.
	app.Press("id:sidebar-usage-summary")
	app.WaitFor("id:usage-modal >> id:screen-usage", 5*time.Second)
	app.Press("id:usage-refresh-btn")
	e.shot("11-usage-quotas")
	app.Press("id:usage-tab-resources")
	app.WaitFor("id:usage-resources", 5*time.Second)
	app.Press("id:usage-refresh-btn")
	e.shot("12-usage-resources")
	app.Press("id:usage-tab-quotas")
	app.Key("escape")
	app.WaitForGone("id:usage-modal", 3*time.Second)
	app.WaitFor("id:screen-projects", 3*time.Second)

	// 5. Home: sections collapse and open; a row snoozes from its alarm menu, wakes, and Done leaves its checkout available.
	app.Press("id:nav-home")
	app.WaitFor("id:home-surface", 3*time.Second)
	row := "id:home-row-" + checkoutID
	app.WaitFor("id:home-section-ready >> "+row, 5*time.Second)
	app.Press("id:home-section-toggle-ready")
	app.WaitForGone(row, 3*time.Second)
	app.Press("id:home-section-toggle-ready")
	app.WaitFor(row, 3*time.Second)

	app.Press("id:home-select-" + checkoutID)
	app.WaitFor("id:home-detail >> id:home-detail-title", 3*time.Second)
	if got := app.Find("id:home-detail-title").Text; got != "Checkout flow" {
		t.Fatalf("detail pane shows %q", got)
	}
	e.shot("13-home-detail")

	app.Hover(row)
	app.Press("id:home-snooze-" + checkoutID)
	app.WaitFor("id:ws-snooze-tomorrow-"+checkoutID, 3*time.Second)
	app.Settle()
	app.Screenshot("accept-fleet-home/14-home-snooze-menu")
	app.Press("id:ws-snooze-tomorrow-" + checkoutID)
	app.WaitUntil(5*time.Second, func() bool { return e.workspace(checkoutID).IsSnoozed(time.Now()) })
	app.WaitFor("id:home-section-snoozed", 3*time.Second)
	if !app.Exists("id:home-section-snoozed >> " + row) {
		app.Press("id:home-section-toggle-snoozed")
	}
	app.WaitFor("id:home-section-snoozed >> "+row, 3*time.Second)
	e.shot("15-home-snoozed")
	app.Hover(row)
	app.Press("id:home-snooze-" + checkoutID)
	app.WaitFor("id:ws-wake-"+checkoutID, 3*time.Second)
	app.Press("id:ws-wake-" + checkoutID)
	app.WaitUntil(5*time.Second, func() bool { return e.workspace(checkoutID).SnoozedUntil == nil })
	// The pointer on the list holds its rows in place; leaving it lets the woken row return to Ready.
	app.HoverOut()
	app.WaitFor("id:home-section-ready >> "+row, 3*time.Second)

	app.Hover(row)
	app.Press("id:home-done-" + checkoutID)
	if e.workspace(checkoutID).Archived {
		t.Fatal("Done archived the checkout")
	}
	app.HoverOut()
	app.WaitForGone(row, 3*time.Second)

	// The dispatch bar's chips: session count and worktree.
	app.Press("id:home-count")
	app.Press("id:home-count-3")
	app.WaitFor("id:home-count-face >> text:×3", 3*time.Second)
	wt := app.Find("id:home-worktree").Props.Checked
	app.Press("id:home-worktree")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:home-worktree").Props.Checked != wt })
	e.shot("16-home-dispatch-chips")

	// ×2 dispatches an arena: Fleet compares its lanes, each opens, and adopting one archives the other.
	app.Press("id:home-count")
	app.Press("id:home-count-2")
	app.Press("id:home-config")
	app.Press("id:home-provider-demo")
	app.WaitFor("id:home-config-face >> text:/Kaji Demo Agent/", 3*time.Second)
	app.Type("id:home-dispatch", "Write CHANGES.md describing the payments API")
	app.Focus("id:home-dispatch-input")
	app.Key("mod+shift+enter")
	var lanes []protocol.Workspace
	app.WaitUntil(15*time.Second, func() bool {
		lanes = lanes[:0]
		list, _ := cl.ListWorkspaces(ctx, false)
		for _, w := range list {
			if w.ArenaGroupID != "" {
				lanes = append(lanes, w)
			}
		}
		return len(lanes) == 2
	})
	for _, l := range lanes {
		sessions, _ := cl.ListSessions(ctx, l.ID, false)
		for _, a := range sessions {
			if _, err := cl.WaitForFinish(ctx, a.ID, 20000); err != nil {
				t.Fatal(err)
			}
		}
	}
	app.Press("id:nav-fleet")
	app.Press("id:fleet-tab-lanes")
	app.WaitFor("id:fleet-arena-section >> id:arena-group-"+lanes[0].ArenaGroupID, 5*time.Second)
	app.WaitFor("id:arena-lane-"+lanes[0].ID, 3*time.Second)
	app.WaitFor("id:arena-lane-"+lanes[1].ID, 3*time.Second)
	app.WaitFor("id:arena-group-"+lanes[0].ArenaGroupID+" >> text:2 lanes", 3*time.Second)
	app.WaitFor("id:arena-diff-"+lanes[0].ID+" >> text:Clean", 3*time.Second)
	// The lanes' badges follow their sessions finishing instead of keeping the In Progress they rendered with.
	for _, l := range lanes {
		app.WaitUntil(5*time.Second, func() bool { return !app.Exists("id:fleet-lane-" + l.ID + " >> text:In Progress") })
	}
	app.WaitUntil(3*time.Second, func() bool { return app.Exists("id:fleet-kpi-running >> text:0") })
	e.shot("17-fleet-arena")
	app.Press("id:arena-open-" + lanes[0].ID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.Press("id:nav-fleet")
	app.WaitFor("id:arena-adopt-"+lanes[0].ID, 3*time.Second)
	// The demo agent changes no file, and a lane without a commit has nothing to adopt.
	fixture.RunGitT(t, lanes[0].Cwd, "commit", "--allow-empty", "-m", "Describe the payments API")
	app.Press("id:arena-adopt-" + lanes[0].ID)
	app.WaitUntil(15*time.Second, func() bool { return e.workspace(lanes[1].ID).Archived })
	app.WaitForGone("id:arena-lane-"+lanes[1].ID, 5*time.Second)

	// 6. Remove project drops it from the daemon.
	app.Press("id:nav-home")
	app.Press("id:home-project")
	app.Press("id:home-project-manage")
	app.WaitFor("id:screen-projects", 3*time.Second)
	app.Press("id:screen-projects >> role:button >> text:Remove project")
	app.WaitUntil(5*time.Second, func() bool { list, _ := cl.ListProjects(ctx); return len(list) == 0 })
}
