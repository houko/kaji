//go:build !js

package server

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type companyProvider struct {
	swarmTestProvider
	peers         chan struct{}
	invalidReply  bool
	oversizedPlan bool
	reportsOnly   bool
	critiques     atomic.Int32
	planAttempts  atomic.Int32
	repairs       atomic.Int32
	plans         atomic.Int32
	workers       atomic.Int32
	operations    atomic.Int32
	reviewStarted chan struct{}
	reviewStopped chan struct{}
	interrupt     atomic.Bool
	signals       string
	sawSignals    atomic.Bool
}

// studioPromptLanguage refuses a Studio turn whose prompt names no language to write in. These companies have no work language, so every prompt asks for its reader's.
func studioPromptLanguage(prompt string) error {
	if strings.HasPrefix(prompt, "[Studio ") && !strings.Contains(prompt, "'s language") {
		return fmt.Errorf("prompt names no work language: %.60q", prompt)
	}
	return nil
}

func (p *companyProvider) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	text := "Work reviewed"
	if strings.HasPrefix(r.Prompt, "[Studio tasks]") && (!strings.Contains(r.Prompt, "Explicit project assignments take precedence") || strings.Contains(r.Prompt, "Assign assets and UI")) {
		return providers.TurnResult{}, fmt.Errorf("planner overrides project ownership")
	}
	if strings.Contains(r.Prompt, "Your sole assignment") && !strings.Contains(r.Prompt, "Respect the project's file ownership") {
		return providers.TurnResult{}, fmt.Errorf("worker missing ownership boundary")
	}
	if err := studioPromptLanguage(r.Prompt); err != nil {
		return providers.TurnResult{}, err
	}
	if p.signals != "" && strings.HasPrefix(r.Prompt, "[Studio work ") && strings.Contains(r.Prompt, p.signals) {
		p.sawSignals.Store(true)
	}
	switch {
	case strings.HasPrefix(r.Prompt, "[Studio plan "):
		text = `[{"role":"Owner","task":"Review this stage"}]`
	case strings.HasPrefix(r.Prompt, "[Studio tasks]") && strings.Contains(r.Prompt, "Use only ops, support or data"):
		text = `[{"title":"write runbook","department":"ops"},{"title":"write help","department":"support"},{"title":"measure","department":"data"}]`
	case strings.HasPrefix(r.Prompt, "[Studio tasks]") && p.oversizedPlan && p.planAttempts.Add(1) == 1:
		text = `[{"title":"` + strings.Repeat("航", 512) + `","department":"engineering"}]`
	case strings.HasPrefix(r.Prompt, "[Studio tasks]"):
		if p.reportsOnly && (!strings.Contains(r.Prompt, "Stage 3 daemon check passed on tree") || !strings.Contains(r.Prompt, "verified-design-assets")) {
			return providers.TurnResult{}, fmt.Errorf("engineering missing verified design evidence")
		}
		if p.oversizedPlan && !strings.Contains(r.Prompt, "1–500 characters, got 512") {
			return providers.TurnResult{}, fmt.Errorf("planner did not receive validation feedback")
		}
		text = `[{"title":"make art","department":"design"},{"title":"make game","department":"engineering"},{"title":"add tests","department":"launch","dependsOn":[1,2]}]`
	case strings.HasPrefix(r.Prompt, "[Studio strategy]"):
		p.plans.Add(1)
		history := "1 of 2 recorded checks passed"
		if p.critiques.Load() > 0 {
			history = "2 of 2 recorded checks passed"
			if !strings.Contains(r.Prompt, "art director 6/10 revise increase contrast") || !strings.Contains(r.Prompt, "Playtest 2 on") || !strings.Contains(r.Prompt, "Daemon verified the extracted release ZIP") || !strings.Contains(r.Prompt, "score advanced in archive") {
				return providers.TurnResult{}, fmt.Errorf("strategy lacks review history")
			}
		}
		if !strings.Contains(r.Prompt, "Improve onboarding") || !strings.Contains(r.Prompt, history) {
			return providers.TurnResult{}, fmt.Errorf("strategy lacks objective or check history")
		}
		if p.signals != "" && !strings.Contains(r.Prompt, p.signals) {
			return providers.TurnResult{}, fmt.Errorf("strategy lacks current project signals")
		}
		if strings.Contains(r.Prompt, "signals-quiet") {
			text = `{"action":"hold","reason":"Nothing changed in the project."}`
			break
		}
		text = `{"action":"propose","reason":"A check needed a repair.","brief":"Add onboarding regression tests","criteria":"Launch passes without a retry."}`
	case strings.HasPrefix(r.Prompt, "[Studio quality "):
		index := int(p.critiques.Add(1)) - 1
		role := protocol.StudioQualityRoles[index%len(protocol.StudioQualityRoles)]
		if !strings.HasPrefix(r.Prompt, "[Studio quality "+role+"]") || !strings.Contains(r.Prompt, "score advanced") || len(r.Attachments) != 2 || strings.Contains(r.Prompt, "increase contrast") {
			return providers.TurnResult{}, fmt.Errorf("incomplete or biased panel evidence for %s", role)
		}
		for _, image := range r.Attachments {
			if _, err := os.Stat(image.Path); err != nil || image.Type != "image" {
				return providers.TurnResult{}, fmt.Errorf("missing image for %s", role)
			}
		}
		text = `{"score":8,"action":"approve","observation":"pickup is visible"}`
		if index == 0 {
			text = `{"score":6,"action":"revise","observation":"ship blends into background","fix":"increase contrast"}`
		}
	case strings.HasPrefix(r.Prompt, "[Studio manager]"):
		if p.reviewStarted != nil {
			close(p.reviewStarted)
			defer close(p.reviewStopped)
			select {
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			case <-time.After(20 * time.Second):
				return providers.TurnResult{}, fmt.Errorf("manager was not stopped")
			}
		}
		text = `{"action":"approve","reason":"verified"}`
		if p.plans.Load() != 0 {
			text = `{"action":"escalate","reason":"Review the next round"}`
		}
		if p.invalidReply {
			text = "looks good"
		}
	case strings.HasPrefix(r.Prompt, "[Studio repair "):
		p.repairs.Add(1)
		if err := os.WriteFile(filepath.Join(r.Cwd, "fixed"), []byte("done"), 0600); err != nil {
			return providers.TurnResult{}, err
		}
	case strings.HasPrefix(r.Prompt, "[Studio review]") && strings.Contains(r.Prompt, "#1 design:") && p.interrupt.Swap(false):
		return providers.TurnResult{}, fmt.Errorf("interrupt after integration")
	case strings.Contains(r.Prompt, "Your sole assignment") && (strings.HasPrefix(r.Prompt, "[Studio work ops]") || strings.HasPrefix(r.Prompt, "[Studio work support]") || strings.HasPrefix(r.Prompt, "[Studio work data]")):
		p.operations.Add(1)
		department := strings.TrimSuffix(strings.Fields(r.Prompt)[2], "]")
		if !p.reportsOnly {
			if err := os.WriteFile(filepath.Join(r.Cwd, department+".md"), []byte(department), 0600); err != nil {
				return providers.TurnResult{}, err
			}
		}
		text = "Readiness notes written."
		if department == "ops" {
			text += "\nACTION: ./deploy.sh staging -- publish the release candidate"
		}
	case strings.Contains(r.Prompt, "Your sole assignment"):
		p.workers.Add(1)
		name := "game"
		if strings.Contains(r.Prompt, "#1: make art") {
			name = "art"
			select {
			case p.peers <- struct{}{}:
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			case <-time.After(8 * time.Second):
				return providers.TurnResult{}, fmt.Errorf("engineering not concurrent")
			}
		} else if strings.Contains(r.Prompt, "#2: make game") {
			select {
			case <-p.peers:
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			case <-time.After(8 * time.Second):
				return providers.TurnResult{}, fmt.Errorf("design not concurrent")
			}
		} else {
			name = "tests"
			for _, f := range []string{"art", "game"} {
				if _, err := os.Stat(filepath.Join(r.Cwd, f)); err != nil {
					return providers.TurnResult{}, err
				}
			}
		}
		if err := os.WriteFile(filepath.Join(r.Cwd, name), []byte(name), 0600); err != nil {
			return providers.TurnResult{}, err
		}
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

func TestStudioManagedCompany(t *testing.T) {
	for _, scenario := range []string{"approved", "bad-verdict", "failed-twice", "repairs", "checkout-drift", "restart", "restart-drift", "takeover", "strategy", "delivery", "preapproved", "watch"} {
		t.Run(scenario, func(t *testing.T) {
			// Each has a daemon of its own and spends its time waiting.
			t.Parallel()
			testStudioManagedCompany(t, scenario)
		})
	}
}

func testStudioManagedCompany(t *testing.T, scenario string) {
	p := &companyProvider{peers: make(chan struct{}), invalidReply: scenario == "bad-verdict"}
	if scenario == "strategy" {
		p.signals = "issue-42 open"
	}
	restart := strings.HasPrefix(scenario, "restart")
	p.interrupt.Store(restart)
	if scenario == "takeover" {
		p.reviewStarted = make(chan struct{})
		p.reviewStopped = make(chan struct{})
	}
	opts := Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}}
	d, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if d != nil {
			d.Close()
		}
	}()
	ctx := t.Context()
	handoff := make(chan protocol.BotItem, 1)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{OnBotItemChanged: func(it protocol.BotItem) {
		if m := it.Studio; restart && m != nil && m.Stage == 3 && m.CheckpointReady && len(m.Tasks) == 3 && m.Tasks[2].Status == "integrated" {
			select {
			case handoff <- it:
			default:
			}
		}
	}})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { cl.Close() }()
	if scenario == "approved" {
		saved, err := cl.SetStudioLimits(ctx, protocol.StudioLimits{MonthlyUSD: 60, DailyTurns: 1000, Departments: map[string]float64{"product": 12}})
		if err != nil {
			t.Fatal(err)
		}
		op, err := cl.StudioOperations(ctx)
		if err != nil || op.Limits.Revision != saved.Revision || op.Limits.Departments["product"] != 12 {
			t.Fatalf("limits round trip: %+v %v", op.Limits, err)
		}
	}
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Manager", Provider: p.ID(), Model: "script", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	shipGit(t, repo, "init", "-q", "-b", "main")
	shipGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "initial")
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	order := protocol.StudioOrder{Company: true, Managed: true, AutoResume: true, Enqueue: true, RecruitHeads: true, Room: "product", Brief: "Build a puzzle", Seats: 2, BotID: b.ID, ProjectID: project.ID, Check: "test -f art && test -f game && test -f tests && test -f fixed"}
	if _, err = cl.StudioOrder(ctx, order); err == nil {
		t.Fatal("missing budget accepted")
	}
	order.BudgetUSD = 10
	if scenario == "strategy" || scenario == "delivery" || scenario == "preapproved" {
		order.Objective = "Improve onboarding"
	}
	if p.signals != "" {
		order.Signals = "printf '" + p.signals + "'"
	}
	if scenario == "approved" {
		if _, err = cl.StudioOrder(ctx, protocol.StudioOrder{Company: true, Enqueue: true, Room: "product", Brief: "x", Seats: 2, BotID: b.ID, ProjectID: project.ID, Check: order.Check, AutoRounds: 1, Managed: true, BudgetUSD: 10}); err == nil {
			t.Fatal("pre-approved rounds accepted without an objective")
		}
		if _, err = cl.StudioOrder(ctx, protocol.StudioOrder{Company: true, Enqueue: true, Room: "product", Brief: "x", Seats: 2, BotID: b.ID, ProjectID: project.ID, Check: order.Check, AutoRelease: true, BudgetUSD: 10}); err == nil {
			t.Fatal("pre-approved release accepted without a manager")
		}
	}
	gates := []int{protocol.StudioReleaseStage, protocol.StudioFinanceStage}
	wantRepairs := int32(1)
	switch scenario {
	case "bad-verdict":
		gates, wantRepairs = []int{0}, 0
	case "failed-twice":
		gates, order.Check = []int{3}, "exit 1"
	case "repairs":
		gates, order.Check, order.Repairs, wantRepairs = []int{3}, "exit 1", 2, 2
	case "preapproved":
		// A turn ceiling alone bounds subscription work.
		order.BudgetUSD, order.MaxTurns, order.AutoRelease, order.AutoRounds = 0, 400, true, 1
	case "checkout-drift":
		gates, order.Check, wantRepairs = []int{3}, "touch unexpected && exit 1", 0
	case "watch":
		// The signals live outside the checkout, so a change in them is not a change in the accepted result.
		order.Objective, order.BudgetUSD, order.MaxTurns, order.AutoRelease, order.AutoRounds, order.WatchHours = "Improve onboarding", 0, 400, true, 1, 1
		signals := filepath.Join(t.TempDir(), "signals")
		if err := os.WriteFile(signals, []byte("signals-quiet"), 0600); err != nil {
			t.Fatal(err)
		}
		order.Signals = "cat " + signals
		defer testStudioWatch(t, ctx, cl, d, p, signals)
	}
	first, err := cl.StudioOrder(ctx, order)
	if err != nil {
		t.Fatal(err)
	}
	if scenario == "delivery" {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		out := t.TempDir()
		var result DeliveryResult
		if err := result.follow(ctx, cl, first.Studio.Cycle, project.ID, p.ID(), StudioDelivery{Output: out, Check: order.Check}, t.Logf); err != nil {
			t.Fatal(err)
		}
		kickoff, ok, err := d.store.GetBotItem(first.ID)
		if err != nil || !ok || kickoff.Studio == nil {
			t.Fatalf("missing kickoff: %v", err)
		}
		roster := strings.Join(kickoff.Studio.Resources, "\n")
		for _, assignment := range []string{`Project coordinator: "Manager"`, `Engineer: "Ken"`, `QA analyst: "Rei"`, `Release coordinator: "Sora"`, `Finance controller: "Nao"`} {
			if !strings.Contains(roster, assignment) {
				t.Fatalf("kickoff did not receive %s", assignment)
			}
		}
		if result.Strategy.Action != "propose" || result.Package.Commit != result.Stages[5].Checkpoint || p.plans.Load() != 1 {
			t.Fatal("wrong delivery checkpoint or follow-up")
		}
		files, err := zip.OpenReader(filepath.Join(out, "release.zip"))
		if err != nil {
			t.Fatal(err)
		}
		defer files.Close()
		if len(files.File) != 4 || shipGit(t, repo, "status", "--porcelain") != "" {
			t.Fatal("incomplete ZIP or original checkout changed")
		}
		return
	}
	if scenario == "watch" {
		return
	}
	if scenario == "preapproved" {
		waitFor(t, 60*time.Second, "pre-approved second round", func() bool {
			list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range list {
				m := it.Studio
				if m.Cycle == first.Studio.Cycle {
					if it.Status == protocol.BotItemNeedsYou {
						t.Fatalf("pre-approved round stopped at stage %d: %s", m.Stage, m.DecisionReason)
					}
					continue
				}
				if m.Stage != 0 || it.Status != protocol.BotItemNeedsYou {
					continue
				}
				if m.Mandate == nil || m.Mandate.Round != 2 || m.Mandate.AutoRounds != 0 || m.Mandate.SettledTurns == 0 || m.MaxTurns != 400 || m.BudgetUSD != 0 || !m.AutoRelease || m.PriorTurns != 0 {
					t.Fatalf("invalid automatic round: %+v", m.Mandate)
				}
				return true
			}
			return false
		})
		list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(list) != 2*len(protocol.StudioCycle) {
			t.Fatal(err, len(list))
		}
		for _, it := range list {
			if m := it.Studio; m.Cycle == first.Studio.Cycle {
				if it.Status != protocol.BotItemClosed || m.Stage == 5 && m.Decision != "approve" || m.Stage == protocol.StudioFinanceStage && m.NextCycle == "" {
					t.Fatalf("stage %d not closed by the manager: %s", m.Stage, m.Decision)
				}
				if m.Stage > 0 && m.PriorTurns == 0 {
					t.Fatal("turns not carried across stages")
				}
			}
		}
		return
	}
	if scenario == "takeover" {
		select {
		case <-p.reviewStarted:
		case <-time.After(20 * time.Second):
			t.Fatal("review did not start")
		}
		active, ok, e := d.store.GetBotItem(first.ID)
		if e != nil || !ok {
			t.Fatal(e)
		}
		stale := protocol.StudioControl{ItemID: first.ID, UpdatedAt: first.UpdatedAt, Action: "takeover"}
		if _, err := cl.StudioControl(ctx, stale); err == nil {
			t.Fatal("stale decision accepted")
		}
		take := protocol.StudioControl{ItemID: first.ID, UpdatedAt: active.UpdatedAt, Action: "takeover"}
		saved, err := cl.StudioControl(ctx, take)
		if err != nil || saved.Status != protocol.BotItemNeedsYou || saved.Studio.Phase != "stopped" {
			t.Fatalf("takeover: %v %s", err, saved.Status)
		}
		select {
		case <-p.reviewStopped:
		case <-time.After(8 * time.Second):
			t.Fatal("review still running")
		}
		if _, err = cl.StudioControl(ctx, take); err == nil {
			t.Fatal("stale takeover replayed")
		}
		items, e := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if e != nil || len(items) != len(protocol.StudioCycle) {
			t.Fatal(e, len(items))
		}
		for _, it := range items {
			if !it.Studio.OwnerReview || it.Studio.AutoResume || it.Status == protocol.BotItemClosed || it.Studio.Decision == "approve" {
				t.Fatalf("stale review persisted on stage %d", it.Studio.Stage)
			}
		}
		return
	}
	if restart {
		var snapshot protocol.BotItem
		select {
		case snapshot = <-handoff:
		case <-time.After(30 * time.Second):
			t.Fatal("no integrated checkpoint")
		}
		waitFor(t, 15*time.Second, "interrupted review", func() bool {
			item, ok, e := d.store.GetBotItem(snapshot.ID)
			return e == nil && ok && item.Studio.Phase == "stopped"
		})
		cl.Close()
		ws, ok, err := d.store.GetWorkspace(snapshot.WorkspaceID)
		if err != nil || !ok {
			t.Fatal(err)
		}
		if scenario == "restart-drift" {
			if err := os.WriteFile(filepath.Join(ws.Cwd, "external-edit"), []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		// Replay the actual persisted boundary, before the lead submitted a review.
		if _, err = d.store.SaveBotItem(snapshot); err != nil {
			t.Fatal(err)
		}
		d.Close()
		d, err = Start(opts)
		if err != nil {
			t.Fatal(err)
		}
		if scenario == "restart-drift" {
			item, ok, e := d.store.GetBotItem(snapshot.ID)
			if e != nil || !ok || item.Studio.Phase != "stopped" || !strings.Contains(item.WaitReason, "checkout changed") || p.workers.Load() != 3 {
				t.Fatalf("unexpected recovery: %v %s %s", e, item.Studio.Phase, item.WaitReason)
			}
			return
		}
		cl = client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
		if err = cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		gates = []int{5}
	}
	for _, gate := range gates {
		var pending protocol.BotItem
		waitFor(t, 40*time.Second, "managed stage", func() bool {
			list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
			if err != nil || len(list) != len(protocol.StudioCycle) {
				t.Fatal(len(list), err)
			}
			for _, it := range list {
				m := it.Studio
				if m.Cycle != first.Studio.Cycle || m.ManagerID != b.ID {
					t.Fatal("manager changed")
				}
				if m.Stage > gate && it.Status != protocol.BotItemPlanned {
					t.Fatal("skipped owner approval")
				}
				if it.Status == protocol.BotItemNeedsYou {
					if m.Stage != gate || m.Phase != "review" {
						t.Fatalf("stage %d: %s %s %s", m.Stage, m.Phase, m.DecisionReason, it.WaitReason)
					}
					pending = it
				}
				if m.Stage == 3 && it.Status == protocol.BotItemClosed {
					if restart && (m.Recoveries != 1 || p.workers.Load() != 3) {
						t.Fatal("integrated work replayed")
					}
					if len(m.Tasks) != 3 || len(m.Hires) < 3 || m.Tasks[0].WorkspaceID == m.Tasks[1].WorkspaceID || m.Hires[0].Department != "design" || m.Hires[2].Department != "launch" || m.ReworkReason == "" || !m.Evidence.Passed() || m.Decision != "approve" {
						t.Fatalf("engineering: %+v", m)
					}
				}
				if m.Stage == protocol.StudioOperationsStage && it.Status == protocol.BotItemClosed {
					// Operations, support and data work in parallel checkouts, and only the owner can run what they propose.
					if len(m.Tasks) != 3 || m.Tasks[0].Department != "ops" || m.Tasks[1].Department != "support" || m.Tasks[2].Department != "data" || m.Tasks[0].WorkspaceID == m.Tasks[1].WorkspaceID || p.operations.Load() != 3 {
						t.Fatalf("operations: %+v", m.Tasks)
					}
					if len(m.Actions) != 1 || m.Actions[0].Command != "./deploy.sh staging" || m.Actions[0].Department != "ops" || m.Actions[0].Status != "proposed" {
						t.Fatalf("actions: %+v", m.Actions)
					}
					ws, _, _ := d.store.GetWorkspace(it.WorkspaceID)
					for _, f := range []string{"ops.md", "support.md", "data.md"} {
						if _, err := os.Stat(filepath.Join(ws.Cwd, f)); err != nil {
							t.Fatal("operations work not integrated", err)
						}
					}
				}
			}
			return pending.ID != ""
		})
		reports, err := cl.StudioReports(ctx)
		if err != nil || len(reports) == 0 || len(reports[0].Jobs) != 1 || reports[0].Jobs[0].ItemID != pending.ID {
			t.Fatal(reports, err)
		}
		if p.repairs.Load() != wantRepairs || pending.Studio.Decision != "escalate" {
			t.Fatalf("repairs %d, decision %s", p.repairs.Load(), pending.Studio.Decision)
		}
		if (scenario == "failed-twice" || scenario == "repairs") && (reports[0].Checked != int(wantRepairs)+1 || reports[0].Passed != 0) {
			t.Fatalf("missing check history: %+v", reports[0])
		}
		if gate == 5 && (reports[0].Checked != 4 || reports[0].Passed != 3) {
			t.Fatalf("failed attempt missing: %+v", reports[0])
		}
		if restart {
			break
		}
		if scenario == "strategy" && gate == protocol.StudioFinanceStage {
			if p.plans.Load() != 1 || pending.Studio.Strategy == nil || pending.Studio.Strategy.Action != "propose" {
				t.Fatalf("missing recommendation: %s", pending.Studio.DecisionReason)
			}
			if !p.sawSignals.Load() || pending.Studio.SignalReport != p.signals {
				t.Fatalf("signals not delivered: %q", pending.Studio.SignalReport)
			}
			action := protocol.StudioControl{Action: "fund-next", ItemID: pending.ID, UpdatedAt: pending.UpdatedAt}
			if _, e := cl.StudioControl(ctx, action); e == nil {
				t.Fatal("reused the previous budget")
			}
			action.BudgetUSD = 7.25
			action.Check = "echo unapproved"
			results := make(chan error, 2)
			for range 2 {
				go func() { _, err := cl.StudioControl(ctx, action); results <- err }()
			}
			a, b := <-results, <-results
			if (a == nil) == (b == nil) {
				t.Fatalf("double submission: %v %v", a, b)
			}
			waitFor(t, 15*time.Second, "second kickoff", func() bool {
				list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
				if err != nil || len(list) != 2*len(protocol.StudioCycle) {
					t.Fatal(err, len(list))
				}
				kickoff := false
				for _, it := range list {
					m := it.Studio
					if m.Cycle == pending.Studio.Cycle {
						if it.Status != protocol.BotItemClosed || it.ID == pending.ID && m.NextCycle == "" {
							t.Fatal("settlement missing")
						}
						continue
					}
					if m.Mandate == nil || m.Mandate.Round != 2 || m.Mandate.Objective != order.Objective || m.Mandate.Check != order.Check || m.BudgetUSD != 7.25 || m.PriorUSD != 0 || m.Criteria != pending.Studio.Strategy.Criteria || it.Title != pending.Studio.Strategy.Brief {
						t.Fatalf("invalid new mandate: %+v", m)
					}
					if m.Stage == 3 && m.Check != order.Check {
						t.Fatal("changed project check")
					}
					if m.Stage == 0 && it.Status == protocol.BotItemNeedsYou {
						if it.WorkspaceID != pending.WorkspaceID || m.Previous != pending.ID || m.Phase != "review" {
							t.Fatalf("lost checkout: %s", it.WaitReason)
						}
						if !m.ManagerEscalated {
							t.Fatal("missing explicit manager escalation")
						}
						kickoff = true
					}
				}
				return kickoff
			})
			break
		}
		if scenario != "approved" && scenario != "strategy" {
			if scenario == "bad-verdict" && pending.Studio.ManagerEscalated {
				t.Fatal("invalid verdict marked as manager request")
			}
			if pending.Studio.DecisionReason == "" {
				t.Fatal("missing escalation reason")
			}
			break
		}
		if p.plans.Load() != 0 {
			t.Fatal("planning turn not authorized")
		}
		if _, err := cl.StudioPackage(ctx, pending); err == nil {
			t.Fatal("packaged before approval")
		}
		pending.Status = protocol.BotItemClosed
		saved, err := cl.UpsertBotItem(ctx, pending)
		if err != nil {
			t.Fatal(err)
		}
		if pending.Studio.Stage == 5 {
			pkg, err := cl.StudioPackage(ctx, saved)
			if err != nil {
				t.Fatal(err)
			}
			if pkg.Commit != pending.Studio.Evidence.Checkpoint || pkg.Bytes <= 0 {
				t.Fatal("wrong version")
			}
			files, err := zip.OpenReader(pkg.Path)
			if err != nil {
				t.Fatal(err)
			}
			files.Close()
			if len(files.File) == 0 {
				t.Fatal("empty release")
			}
			testStudioHandoff(t, ctx, cl, d, saved, repo)
		}
	}
	if shipGit(t, repo, "status", "--porcelain") != "" {
		t.Fatal("changed original checkout")
	}
}

// A settled round keeps reading its signals. Unchanged signals hold; changed signals reopen the strategy, which spends the pre-approved round.
func testStudioWatch(t *testing.T, ctx context.Context, cl *client.Client, d *Daemon, p *companyProvider, signals string) {
	t.Helper()
	var settled protocol.BotItem
	waitFor(t, 60*time.Second, "held settlement", func() bool {
		list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list {
			if m := it.Studio; m.Stage == protocol.StudioFinanceStage && it.Status == protocol.BotItemNeedsYou && m.Strategy != nil {
				if m.Strategy.Action != "hold" || m.Mandate.WatchHours != 1 || !strings.Contains(m.SignalReport, "signals-quiet") {
					t.Fatalf("settlement: %+v", m.Strategy)
				}
				settled = it
				return true
			}
		}
		return false
	})
	if err := os.WriteFile(signals, []byte("signals-spike"), 0600); err != nil {
		t.Fatal(err)
	}
	// Make the reading due instead of waiting an hour; the daemon's sweep picks it up.
	cur, _, err := d.store.GetBotItem(settled.ID)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour)
	cur.Studio.WatchedAt = &past
	if _, err := d.store.SaveBotItem(cur); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 90*time.Second, "watched round", func() bool {
		list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list {
			if m := it.Studio; m.Mandate != nil && m.Mandate.Round == 2 && m.Stage == 0 {
				if m.Mandate.AutoRounds != 0 || m.Mandate.WatchHours != 1 || p.plans.Load() != 2 {
					t.Fatalf("watched round: %+v, %d plans", m.Mandate, p.plans.Load())
				}
				return true
			}
		}
		return false
	})
	old, _, err := d.store.GetBotItem(settled.ID)
	if err != nil || old.Studio.NextCycle == "" || old.Studio.Strategy == nil || old.Studio.Strategy.Action != "propose" || !strings.Contains(old.Studio.SignalReport, "signals-spike") {
		t.Fatalf("settlement after the change: %+v %v", old.Studio.Strategy, err)
	}
}

// A signed-off release becomes an ordinary project branch in its own checkout. The original checkout stays untouched.
func testStudioHandoff(t *testing.T, ctx context.Context, cl *client.Client, d *Daemon, signed protocol.BotItem, repo string) {
	t.Helper()
	req := protocol.StudioControl{ItemID: signed.ID, UpdatedAt: signed.UpdatedAt, Action: "handoff"}
	out, err := cl.StudioControl(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	h := out.Studio.Handoff
	if h == nil || !strings.HasPrefix(h.Branch, "studio/build-a-puzzle-") {
		t.Fatalf("handoff: %+v", h)
	}
	if got := strings.TrimSpace(shipGit(t, repo, "rev-parse", h.Branch)); got != h.Commit {
		t.Fatalf("branch %s at %s, want %s", h.Branch, got, h.Commit)
	}
	checkpoint := signed.Studio.Evidence.Checkpoint
	if shipGit(t, repo, "rev-parse", h.Commit+"^{tree}") != shipGit(t, repo, "rev-parse", checkpoint+"^{tree}") || shipGit(t, repo, "rev-parse", h.Commit+"^") != shipGit(t, repo, "rev-parse", checkpoint+"^") {
		t.Fatal("handoff changed the accepted result")
	}
	if subject := strings.TrimSpace(shipGit(t, repo, "log", "-1", "--format=%s", h.Commit)); subject != "Build a puzzle" {
		t.Fatalf("subject %q", subject)
	}
	ws, ok, err := d.store.GetWorkspace(h.WorkspaceID)
	if err != nil || !ok || ws.Kind != protocol.WorkspaceKindWorktree || ws.Cwd == repo {
		t.Fatalf("handoff checkout: %+v %v", ws, err)
	}
	again, err := cl.StudioControl(ctx, protocol.StudioControl{ItemID: signed.ID, UpdatedAt: out.UpdatedAt, Action: "handoff"})
	if err != nil || again.Studio.Handoff.Commit != h.Commit {
		t.Fatalf("repeated handoff: %v", err)
	}
}
