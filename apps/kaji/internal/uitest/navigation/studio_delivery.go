//go:build !js

package navigation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A local test provider exercises the normal provider contract, including
// the file and message handoff. It never contacts an external account.
type deliveryProvider struct {
	*providers.MockProvider
	rendezvous chan struct{}
}

func (deliveryProvider) ID() string { return "studio-fixture" }
func (p deliveryProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider = p.ID()
	return s
}
func (p deliveryProvider) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if strings.Contains(r.Prompt, "CEO: 制作日历首页") && !strings.Contains(r.Prompt, "首页标题与设计稿一致") {
		return providers.TurnResult{}, errors.New("product acceptance criteria lost")
	}
	if strings.Contains(r.Prompt, "CEO revision:") && (!strings.Contains(r.Prompt, "标题后补上月份，保留原有名称") || !strings.Contains(r.Prompt, "已核对 index.html，首页标题与设计稿一致。")) {
		return providers.TurnResult{}, errors.New("revision lost feedback or prior report")
	}
	// An unbuffered handoff fails if the coordinator runs independent tasks serially.
	if p.rendezvous != nil && strings.Contains(r.Prompt, "Your sole assignment") {
		switch {
		case strings.Contains(r.Prompt, "Your sole assignment #1: 实现日历页标题"):
			select {
			case p.rendezvous <- struct{}{}:
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			case <-time.After(10 * time.Second):
				return providers.TurnResult{}, errors.New("stylesheet worker did not run concurrently")
			}
		case strings.Contains(r.Prompt, "Your sole assignment #2: 编写页面样式"):
			select {
			case <-p.rendezvous:
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			case <-time.After(10 * time.Second):
				return providers.TurnResult{}, errors.New("heading worker did not run concurrently")
			}
		}
	}
	var text string
	switch {
	case strings.HasPrefix(r.Prompt, "[Studio work product]"):
		text = "Acceptance: calendar title"
	case strings.HasPrefix(r.Prompt, "[Studio work meeting]"):
		if !strings.Contains(r.Prompt, "Acceptance: calendar title") {
			return providers.TurnResult{}, errors.New("missing product brief")
		}
		text = "Agreed scope: calendar"
	case strings.HasPrefix(r.Prompt, "[Studio work design]"):
		if !strings.Contains(r.Prompt, "Agreed scope: calendar") {
			return providers.TurnResult{}, errors.New("missing meeting decision")
		}
		if err := os.WriteFile(filepath.Join(r.Cwd, "design.txt"), []byte("Tiny Calendar"), 0644); err != nil {
			return providers.TurnResult{}, err
		}
		text = "Prototype in design.txt"
	case strings.HasPrefix(r.Prompt, "[Studio tasks]"):
		text = `[{"title":"实现日历页标题"},{"title":"编写页面样式"},{"title":"生成首页资源清单","dependsOn":[1,2]}]`
		if strings.Contains(r.Prompt, "CEO revision:") {
			text = `[{"title":"在标题中补充月份"}]`
		}
	case strings.Contains(r.Prompt, "Your sole assignment #2: 编写页面样式"):
		if err := os.WriteFile(filepath.Join(r.Cwd, "calendar.css"), []byte("h1 { color: navy }"), 0644); err != nil {
			return providers.TurnResult{}, err
		}
		text = "Built calendar.css"
	case strings.Contains(r.Prompt, "Your sole assignment #3: 生成首页资源清单"):
		for _, filename := range []string{"index.html", "calendar.css"} {
			if _, err := os.Stat(filepath.Join(r.Cwd, filename)); err != nil {
				return providers.TurnResult{}, err
			}
		}
		if err := os.WriteFile(filepath.Join(r.Cwd, "manifest.txt"), []byte("index.html calendar.css"), 0644); err != nil {
			return providers.TurnResult{}, err
		}
		text = "Built manifest.txt"
	case strings.HasPrefix(r.Prompt, "[Studio work engineering]") && strings.Contains(r.Prompt, "Prototype in design.txt"):
		data, err := os.ReadFile(filepath.Join(r.Cwd, "design.txt"))
		if err != nil {
			return providers.TurnResult{}, err
		}
		if strings.Contains(r.Prompt, "CEO revision: 标题后补上月份，保留原有名称") {
			old, err := os.ReadFile(filepath.Join(r.Cwd, "index.html"))
			if err != nil || string(old) != "<h1>Tiny Calendar</h1>" {
				return providers.TurnResult{}, errors.New("prior version unavailable for revision")
			}
			data = append(data, " / December"...)
		}
		if err := os.WriteFile(filepath.Join(r.Cwd, "index.html"), []byte("<h1>"+string(data)+"</h1>"), 0644); err != nil {
			return providers.TurnResult{}, err
		}
		text = "Built index.html"
	case strings.HasPrefix(r.Prompt, "[Studio work launch]") && strings.Contains(r.Prompt, "Built index.html"):
		data, err := os.ReadFile(filepath.Join(r.Cwd, "index.html"))
		expected := "<h1>Tiny Calendar</h1>"
		if strings.Contains(r.Prompt, "CEO revision: 标题后补上月份，保留原有名称") {
			expected = "<h1>Tiny Calendar / December</h1>"
		}
		if err != nil || string(data) != expected {
			return providers.TurnResult{}, errors.New("missing implementation")
		}
		text = "Inspected heading"
	case strings.Contains(r.Prompt, "[Studio plan"):
		text = `[{"role":"Builder","task":"Build a landing page"},{"role":"Inspector","task":"Inspect the page"}]`
		if strings.Contains(r.Prompt, "Cancel me") {
			<-ctx.Done()
			return providers.TurnResult{}, ctx.Err()
		}
	case strings.Contains(r.Prompt, "Your role: Builder"):
		if err := os.WriteFile(filepath.Join(r.Cwd, "index.html"), []byte("<h1>Tiny Calendar</h1>"), 0644); err != nil {
			return providers.TurnResult{}, err
		}
		text = "Built index.html"
	case strings.Contains(r.Prompt, "Your role: Inspector"):
		if strings.Contains(r.Prompt, "Resume calendar") {
			if _, err := os.Stat(filepath.Join(r.Cwd, "continue.txt")); os.IsNotExist(err) {
				if err := os.WriteFile(filepath.Join(r.Cwd, "interrupted.txt"), []byte("waiting"), 0644); err != nil {
					return providers.TurnResult{}, err
				}
				<-ctx.Done()
				return providers.TurnResult{}, ctx.Err()
			}
		}
		data, err := os.ReadFile(filepath.Join(r.Cwd, "index.html"))
		if err != nil || string(data) != "<h1>Tiny Calendar</h1>" || !strings.Contains(r.Prompt, "Built index.html") {
			return providers.TurnResult{}, errors.New("missing handoff")
		}
		text = "Inspected heading"
	case strings.Contains(r.Prompt, "[Studio review]") && strings.Contains(r.Prompt, "Inspected heading"):
		text = "已核对 index.html，首页标题与设计稿一致。"
		if strings.Contains(r.Prompt, "CEO revision: 标题后补上月份，保留原有名称") {
			text = "已更新 index.html。复查通过，标题保留 Tiny Calendar，月份显示为 December。"
		}
	default:
		return providers.TurnResult{}, errors.New("unexpected turn")
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

func StudioProject(t *testing.T) {
	provider := deliveryProvider{MockProvider: providers.NewMockProvider(), rendezvous: make(chan struct{})}
	dir := filepath.Join(t.TempDir(), "Calendar")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{provider}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	b, err := cl.CreateBot(studioRequest(t), protocol.BotCreateRequest{Name: "Ada", Provider: provider.ID()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, dir, "init", "-b", "main")
	fixture.RunGitT(t, dir, "commit", "--allow-empty", "-m", "initial")
	fixture.RunGitT(t, dir, "config", "user.name", "Calendar")
	fixture.RunGitT(t, dir, "config", "user.email", "calendar@example.com")
	// Keep Git maintenance attached until the commit returns so it cannot race temporary checkout cleanup.
	fixture.RunGitT(t, dir, "config", "maintenance.autoDetach", "false")
	fixture.RunGitT(t, dir, "config", "gc.autoDetach", "false")

	opts := []nsgotest.Option{nsgotest.Size(1440, 960), fixture.FocusingViews(), fixture.EnglishStorage(map[string]string{"kaji.language": `{"version":0,"value":"zh-Hans"}`})}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, opts...)
	app.WaitFor("id:nav-studio", 8*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-floor", 8*time.Second)
	waitStudioReady(app)
	app.WaitFor("id:studio-company", 5*time.Second)
	app.Press("id:studio-company")
	app.Press("id:studio-new-work")
	app.Press("id:studio-project")
	app.Press("id:studio-add-project")
	app.Type("id:studio-project-path", dir)
	app.WaitUntil(8*time.Second, func() bool { return app.Enabled("id:studio-link-project") })
	app.Press("id:studio-link-project")
	app.WaitForGone("id:studio-project-path", 60*time.Second)
	projects, err := cl.ListProjects(studioRequest(t))
	if err != nil || len(projects) != 1 {
		t.Fatal("project registration failed", projects, err)
	}
	p := projects[0]
	app.Type("id:studio-brief", "制作日历首页")
	app.Type("id:studio-criteria", "首页标题与设计稿一致")
	app.Type("id:studio-check", `git grep --no-index -q December -- index.html`)
	if app.Enabled("id:studio-deliver") {
		t.Fatal("a demo lead can submit real project work")
	}
	app.Press("id:studio-lead")
	app.Press("id:studio-bot-" + b.ID)
	app.Press("id:studio-project")
	app.Press("id:studio-project-" + p.ID)
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:studio-deliver") })
	app.Press("id:studio-cycle")
	app.Press("id:studio-managed")
	app.Type("id:studio-signals", "git log -1 --oneline")
	app.Advance(500 * time.Millisecond)
	app.Screenshot("project/checks")
	app.Type("id:studio-quality-check", "node playtest.cjs")
	app.Type("id:studio-design-check", "test -f calendar.svg")
	app.Press("id:studio-cycle")
	app.Press("id:studio-save-plan")
	app.WaitFor("id:studio-plans >> text:/制作日历首页/", 5*time.Second)
	if pending, err := cl.ListBotItems(studioRequest(t), protocol.BotItemListRequest{}); err != nil || len(pending) != 0 {
		t.Fatal("saving a plan started work", pending, err)
	}
	app.Screenshot("project/backlog")
	app.Press("id:studio-close")
	// Remount the office to verify that saved plans survive navigation.
	app.Key("mod+,")
	app.WaitFor("id:screen-settings", 5*time.Second)
	app.Press("id:nav-studio")
	app.WaitFor("id:studio-floor", 8*time.Second)
	waitStudioReady(app)
	app.Press("id:studio-company")
	app.WaitFor("id:studio-plans >> text:/制作日历首页/", 5*time.Second)
	app.Press("id:studio-plans >> text:/继续编辑/")
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:studio-deliver") })
	app.Screenshot("project/dispatch")
	app.Press("id:studio-cycle")
	app.Press("id:studio-managed")
	app.WaitFor("id:studio-quality-check", 5*time.Second)
	if got := app.Find("id:studio-quality-check").Text; got != "node playtest.cjs" {
		t.Fatalf("quality check missing from restored plan: %v", got)
	}
	app.WaitFor("id:studio-design-check", 5*time.Second)
	if got := app.Find("id:studio-design-check").Text; got != "test -f calendar.svg" {
		t.Fatalf("design check missing from restored plan: %v", got)
	}
	app.Press("id:studio-cycle")
	waitForReview := func() {
		t.Helper()
		app.WaitFor("id:studio-accept", 60*time.Second)
		for _, id := range []string{"studio-brief", "studio-rerun-command", "studio-task-1", "studio-step-0", "studio-files", "studio-npc-0"} {
			if app.Exists("id:" + id) {
				t.Fatal("unexpected review detail", id)
			}
		}
		app.Press("id:studio-view-handoffs")
		for i := range 8 {
			app.WaitFor("id:studio-step-"+strconv.Itoa(i), 20*time.Second)
		}
		app.Press("id:studio-summary")
		app.WaitFor("id:studio-accept", 5*time.Second)
	}
	app.Press("id:studio-deliver")
	waitForReview()
	app.WaitFor("id:studio-surface >> text:/检查未通过/", 8*time.Second)
	if app.Enabled("id:studio-accept") {
		t.Fatal("accepted failing check")
	}
	app.Press("id:studio-view-tasks")
	app.WaitFor("id:studio-task-3", 10*time.Second)
	if app.Exists("id:studio-task-2-terminal") {
		t.Fatal("collapsed task exposed tools")
	}
	app.Press("id:studio-task-2-open")
	if app.Exists("id:studio-task-1-terminal") {
		t.Fatal("multiple task toolbars")
	}
	app.Press("id:studio-task-2-report")
	app.WaitFor("id:studio-surface >> text:/Built calendar.css/", 5*time.Second)
	app.Press("id:studio-task-2-report")
	app.Screenshot("project/tasks")
	before, err := cl.ListBotItems(studioRequest(t), protocol.BotItemListRequest{})
	if err != nil || len(before) != 1 {
		t.Fatal("missing project", err)
	}
	app.Press("id:studio-summary")
	app.Press("id:studio-view-checks")
	app.Press("id:studio-recheck")
	app.Press("id:studio-summary")
	app.WaitUntil(20*time.Second, func() bool {
		rows, err := cl.ListBotItems(studioRequest(t), protocol.BotItemListRequest{})
		return err == nil && len(rows) == 1 && rows[0].Studio.Evidence != nil && rows[0].Studio.Evidence.FinishedAt.After(before[0].Studio.Evidence.FinishedAt)
	})
	app.WaitFor("id:studio-accept", 8*time.Second)
	if app.Enabled("id:studio-accept") {
		t.Fatal("recheck accepted failing command")
	}
	app.Press("id:studio-company")
	app.WaitFor("id:studio-inbox >> text:/制作日历首页/", 5*time.Second)
	app.WaitForGone("id:studio-plans", 5*time.Second)
	app.Screenshot("project/operations")
	app.Press("id:studio-decisions")
	items, err := cl.ListBotItems(studioRequest(t), protocol.BotItemListRequest{})
	if err != nil || len(items) != 1 || items[0].BotID != b.ID || items[0].Studio.ProjectID != p.ID {
		t.Fatal(items, err)
	}
	tasks := items[0].Studio.Tasks
	if len(tasks) != 3 || tasks[0].WorkspaceID == tasks[1].WorkspaceID || tasks[0].EmployeeID == tasks[1].EmployeeID || tasks[2].Status != "integrated" {
		t.Fatal(tasks)
	}
	for _, task := range tasks {
		session, err := cl.GetSession(studioRequest(t), task.SessionID)
		if err != nil || session.WorkspaceID != task.WorkspaceID || session.Cwd == dir || task.WorkspaceID == items[0].WorkspaceID {
			t.Fatal("task isolation", err)
		}
	}
	app.Press("id:studio-pending-" + items[0].ID)
	app.Press("id:studio-view-team")
	app.WaitFor("id:studio-files", 5*time.Second)
	app.Press("id:studio-summary")
	app.Press("id:studio-return")
	app.Type("id:studio-feedback", "标题后补上月份，保留原有名称")
	app.Press("id:studio-resubmit")
	app.WaitFor("id:studio-previous", 20*time.Second)
	waitForReview()
	app.WaitFor("id:studio-surface >> text:/检查通过/", 8*time.Second)
	app.Screenshot("project/result")
	app.Press("id:studio-accept")
	app.WaitForGone("id:studio-accept", 5*time.Second)
	app.WaitFor("id:studio-commit", 8*time.Second)
	app.Press("id:studio-commit")
	app.WaitFor("id:ship-commit-dialog", 8*time.Second)
	app.WaitFor("id:ship-commit-file-index.html", 10*time.Second)
	app.Type("id:ship-commit-msg", "feat: build calendar")
	app.Press("id:ship-commit-submit")
	app.WaitForGone("id:ship-commit-dialog", 5*time.Second)
	app.WaitFor("id:ship-action", 10*time.Second)
	app.WaitFor("id:ship-result >> text:已提交", 20*time.Second)
	a, err := cl.GetSession(studioRequest(t), items[0].SessionID)
	if err != nil || a.Cwd == dir {
		t.Fatal("not in a separate worktree", err)
	}
	if data, err := os.ReadFile(filepath.Join(a.Cwd, "index.html")); err != nil || string(data) != "<h1>Tiny Calendar / December</h1>" {
		t.Fatal("missing revised product", err)
	}
	if msg := fixture.ShipGitOutput(t, a.Cwd, "log", "-1", "--format=%s"); msg != "feat: build calendar" {
		t.Fatal("unexpected commit", msg)
	}
	if status := fixture.ShipGitOutput(t, a.Cwd, "status", "--porcelain"); status != "" {
		t.Fatal("uncommitted files", status)
	}
	if title := fixture.ShipGitOutput(t, a.Cwd, "show", "HEAD:index.html"); title != "<h1>Tiny Calendar / December</h1>" {
		t.Fatal("wrong commit contents", title)
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); !os.IsNotExist(err) {
		t.Fatal("changed original checkout")
	}
}

func StudioDelivery(t *testing.T) {
	provider := deliveryProvider{MockProvider: providers.NewMockProvider()}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{provider}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 32*time.Second)
	defer cancel()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Product Lead", Provider: provider.ID()})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.StudioOrder{BotID: b.ID, Room: "engineering", Brief: "Tiny calendar", Seats: 2}
	wait := func(id string) protocol.BotItem {
		t.Helper()
		timeout := 30 * time.Second
		if dl, ok := ctx.Deadline(); ok {
			timeout = time.Until(dl)
		}
		var found protocol.BotItem
		ok := fixture.Poll(timeout, func() bool {
			if ctx.Err() != nil {
				return false
			}
			items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{})
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range items {
				if item.ID == id && item.Status != protocol.BotItemInProgress {
					found = item
					return true
				}
			}
			return false
		})
		if !ok {
			t.Fatal("team did not settle")
		}
		return found
	}
	item, err := cl.StudioOrder(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	result := wait(item.ID)
	if result.Summary != "已核对 index.html，首页标题与设计稿一致。" {
		t.Fatalf("handoff failed: %+v", result)
	}
	lead, err := cl.GetSession(ctx, item.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(lead.Cwd, "index.html")); err != nil || string(data) != "<h1>Tiny Calendar</h1>" {
		t.Fatal("product missing", err)
	}
	req.Seats = 1
	item, err = cl.StudioOrder(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if stopped := wait(item.ID); stopped.Studio.Phase != "stopped" || len(stopped.Studio.Hires) != 0 {
		t.Fatal("accepted excess hires")
	}
	req.Brief = "Cancel me"
	item, err = cl.StudioOrder(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	fixture.WaitSessionStatus(t, ctx, cl, item.SessionID, protocol.SessionStatusRunning)
	second, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Other Lead", Provider: provider.ID()})
	if err != nil {
		t.Fatal(err)
	}
	concurrent := protocol.StudioOrder{BotID: second.ID, Room: "engineering", Brief: "Second calendar", Seats: 2, ContinueFrom: item.ID}
	if _, err := cl.StudioOrder(ctx, concurrent); err == nil {
		t.Fatal("second manager entered a busy workspace")
	}
	concurrent.ContinueFrom = ""
	other, err := cl.StudioOrder(ctx, concurrent)
	if err != nil || other.WorkspaceID == item.WorkspaceID {
		t.Fatal("independent commission blocked", err)
	}
	if done := wait(other.ID); done.Summary != "已核对 index.html，首页标题与设计稿一致。" {
		t.Fatal("independent team did not finish during the first assignment", done)
	}
	if a, err := cl.GetSession(ctx, item.SessionID); err != nil || a.Status != protocol.SessionStatusRunning {
		t.Fatal("first assignment was interrupted", err)
	}
	if err := cl.AbortSession(ctx, item.SessionID); err != nil {
		t.Fatal(err)
	}
	if stopped := wait(item.ID); stopped.Studio.Phase != "stopped" || len(stopped.Studio.Hires) != 0 {
		t.Fatal("hired after cancellation")
	}
	employee, err := cl.Employ(ctx, protocol.StudioEmployee{Room: "design", Name: "Ada", Skill: "Prototyping", Look: 11})
	if err != nil || employee.ID == "" || employee.Seat != 1 {
		t.Fatal("hire", employee, err)
	}
	item, err = cl.StudioOrder(ctx, protocol.StudioOrder{BotID: b.ID, Room: "product", Seats: 3, Brief: "制作日历首页", Criteria: "首页标题与设计稿一致", Delivery: true})
	if err != nil {
		t.Fatal(err)
	}
	delivered := wait(item.ID)
	m := delivered.Studio
	if m == nil || m.Phase != "review" || delivered.Summary != "已核对 index.html，首页标题与设计稿一致。" || len(m.Steps) != 8 || len(m.Hires) != 3 || m.Hires[0].EmployeeID != employee.ID {
		t.Fatalf("workflow failed: %+v %s", m, delivered.WaitReason)
	}
	for i, room := range []string{"product", "meeting", "meeting", "meeting", "meeting", "design", "engineering", "launch"} {
		step := m.Steps[i]
		if step.Room != room || step.SessionID == "" || step.Report == "" {
			t.Fatalf("step %d %+v", i, step)
		}
	}
	for i, h := range m.Hires {
		if h.SessionID != m.Steps[i+1].SessionID || h.SessionID != m.Steps[i+5].SessionID {
			t.Fatalf("participant changed after meeting: %+v", h)
		}
	}
	revision := protocol.StudioOrder{ContinueFrom: delivered.ID, Feedback: "标题后补上月份，保留原有名称", BotID: b.ID}
	wrong := revision
	wrong.BotID = second.ID
	if _, err := cl.StudioOrder(ctx, wrong); err == nil {
		t.Fatal("a different manager could take over a revision")
	}
	next, err := cl.StudioOrder(ctx, revision)
	if err != nil {
		t.Fatal(err)
	}
	done := wait(next.ID)
	if done.ID == delivered.ID || done.WorkspaceID != delivered.WorkspaceID || done.Summary != "已更新 index.html。复查通过，标题保留 Tiny Calendar，月份显示为 December。" || done.Studio.Previous != delivered.ID || done.Studio.Criteria != m.Criteria || !done.Studio.Delivery || len(done.Studio.Steps) != 8 {
		t.Fatalf("bad revision: %+v %s", done.Studio, done.WaitReason)
	}
	if _, err = cl.StudioOrder(ctx, revision); err == nil {
		t.Fatal("accepted a duplicate revision")
	}
	delivered.Status = protocol.BotItemClosed
	if _, err = cl.UpsertBotItem(ctx, delivered); err == nil {
		t.Fatal("stale reviewer accepted a returned delivery")
	}
	done.Status = protocol.BotItemClosed
	if _, err = cl.UpsertBotItem(ctx, done); err != nil {
		t.Fatal(err)
	}
	revision.ContinueFrom = done.ID
	if _, err = cl.StudioOrder(ctx, revision); err == nil {
		t.Fatal("changed a signed-off delivery")
	}
	all, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range all {
		if it.ID == delivered.ID {
			found = it.Status == protocol.BotItemClosed && it.Studio.Phase == "returned" && it.Summary == delivered.Summary
		}
	}
	if !found {
		t.Fatal("original delivery missing from history")
	}
	employee.Room = "marketing"
	employee.Seat = 0
	moved, err := cl.Employ(ctx, employee)
	if err != nil || moved.Room != "marketing" || moved.ID != employee.ID || moved.HiredAt != employee.HiredAt {
		t.Fatal("transfer", moved, err)
	}
	if _, err := cl.Employ(ctx, employee); err == nil {
		t.Fatal("stale transfer overwrote employee")
	}

}

// StudioRecovery restarts the daemon with a specialist mid-turn. A completed stage must not overwrite a manual edit on resume.
func StudioRecovery(t *testing.T) {
	home := t.TempDir()
	start := func() *server.Daemon {
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{deliveryProvider{MockProvider: providers.NewMockProvider()}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	d := start()
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Lead", Provider: "studio-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	item, err := cl.StudioOrder(ctx, protocol.StudioOrder{BotID: b.ID, Room: "engineering", Brief: "Resume calendar", Seats: 2})
	if err != nil {
		t.Fatal(err)
	}
	a, err := cl.GetSession(ctx, item.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor := func(ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(60 * time.Millisecond):
			}
		}
	}
	waitFor(func() bool { _, err := os.Stat(filepath.Join(a.Cwd, "interrupted.txt")); return err == nil })
	d.Close()
	cl = fixture.DialTestDaemon(t, start())
	get := func() protocol.BotItem {
		rows, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{})
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		return rows[0]
	}
	stopped := get()
	if stopped.Studio.Phase != "stopped" || len(stopped.Studio.Hires) != 2 || stopped.Studio.Hires[0].Report == "" {
		t.Fatal(stopped.Studio)
	}
	if err := os.WriteFile(filepath.Join(a.Cwd, "continue.txt"), []byte("review"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.Cwd, "index.html"), []byte("manual change"), 0644); err != nil {
		t.Fatal(err)
	}
	resume := func(it protocol.BotItem) {
		_, err := cl.StudioControl(ctx, protocol.StudioControl{ItemID: item.ID, Action: "resume", UpdatedAt: it.UpdatedAt})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(func() bool { return get().Status != protocol.BotItemInProgress })
	}
	resume(stopped)
	next := get()
	if next.Studio.Phase != "stopped" || !strings.Contains(next.WaitReason, "missing handoff") {
		t.Fatal("replayed completed work or lost session", next.WaitReason)
	}
	if err := os.WriteFile(filepath.Join(a.Cwd, "index.html"), []byte("<h1>Tiny Calendar</h1>"), 0644); err != nil {
		t.Fatal(err)
	}
	resume(next)
	done := get()
	if done.Studio.Phase != "review" || done.Studio.Hires[1].SessionID != stopped.Studio.Hires[1].SessionID || done.Summary == "" {
		t.Fatal(done.WaitReason, done.Studio)
	}
}

// StudioLiveCodex is opt-in because it consumes real model quota. The temporary repository has no remote.
func StudioLiveCodex(t *testing.T) {
	if os.Getenv("KAJI_STUDIO_LIVE_CODEX") != "1" {
		t.Skip("set KAJI_STUDIO_LIVE_CODEX=1 to run a live project delivery")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
	defer cancel()
	dir := filepath.Join(t.TempDir(), "calendar")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{providers.NewCodexProvider(protocol.ProviderUserConf{})}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := fixture.DialTestDaemon(t, d)
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, dir, "init", "-b", "main")
	fixture.RunGitT(t, dir, "commit", "--allow-empty", "-m", "initial")
	p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Calendar", Provider: "codex", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	order, err := cl.StudioOrder(ctx, protocol.StudioOrder{ProjectID: p.ID, BotID: b.ID, Room: "product", Seats: 3, Delivery: true,
		Brief:    "Implement a tiny standalone calendar heading in index.html. No dependencies, remote services or other files. Keep discussion and reports to one sentence. Design is advisory only. Engineering should implement in a single task.",
		Criteria: "index.html contains the literal HTML <h1>Tiny Calendar</h1>.",
		Check:    `git grep --no-index -Fq '<h1>Tiny Calendar</h1>' -- index.html`})
	if err != nil {
		t.Fatal(err)
	}
	previous := ""
	for {
		list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{})
		if err != nil || len(list) != 1 || list[0].ID != order.ID {
			t.Fatal("assignment missing", err)
		}
		item := list[0]
		m := item.Studio
		progress := m.Phase + " / handoffs " + strconv.Itoa(len(m.Steps)) + " / tasks " + strconv.Itoa(len(m.Tasks))
		if progress != previous {
			t.Log(progress)
			previous = progress
		}
		if item.Status == protocol.BotItemNeedsYou {
			if m.Phase != "review" || !m.Evidence.Passed() || len(m.Tasks) == 0 || m.Evidence.Diff.Files == 0 {
				t.Fatal("unverified delivery", item.WaitReason, m.Evidence)
			}
			a, err := cl.GetSession(ctx, item.SessionID)
			if err != nil || a.Cwd == dir {
				t.Fatal("checkout isolation", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "index.html")); !os.IsNotExist(err) {
				t.Fatal("original checkout changed")
			}
			item.Status = protocol.BotItemClosed
			if _, err := cl.UpsertBotItem(ctx, item); err != nil {
				t.Fatal(err)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Second):
		}
	}
}
