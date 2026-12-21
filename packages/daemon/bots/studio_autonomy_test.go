//go:build !js

package bots

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioParseActions(t *testing.T) {
	reports := map[string]string{
		"ops":     "Runbook written.\n- ACTION: `./deploy.sh staging` -- publish the release candidate\nACTION:   -- missing command",
		"support": "ACTION: gh issue comment 12 --body-file reply.md -- answer the open report\nACTION: ./deploy.sh staging -- duplicate",
		"":        "ACTION: curl -X POST https://status.example/api -- post the status page",
	}
	got := parseActions(reports, append(protocol.StudioOperationsDepartments[:], ""))
	if len(got) != 3 {
		t.Fatalf("actions: %+v", got)
	}
	if got[0].Command != "./deploy.sh staging" || got[0].Department != "ops" || got[0].Reason != "publish the release candidate" || got[0].Status != actionProposed || got[0].ID != "a1" {
		t.Fatalf("first action: %+v", got[0])
	}
	if got[1].Department != "support" || !strings.HasPrefix(got[1].Command, "gh issue comment 12") || got[2].Department != "" {
		t.Fatalf("actions: %+v", got)
	}
	var many strings.Builder
	for i := range protocol.MaxStudioActions + 5 {
		many.WriteString("ACTION: echo " + strings.Repeat("x", i+1) + "\n")
	}
	if n := len(parseActions(map[string]string{"ops": many.String()}, []string{"ops"})); n != protocol.MaxStudioActions {
		t.Fatalf("kept %d actions", n)
	}
	// Only the operations stage proposes actions.
	m := &protocol.StudioMission{Cycle: "c", Stage: protocol.StudioReleaseStage}
	recordActions(m, "ACTION: ./deploy.sh -- ship")
	if len(m.Actions) != 0 {
		t.Fatal("a release stage proposed an action")
	}
	m.Stage = protocol.StudioOperationsStage
	m.Tasks = []protocol.StudioTask{{Department: "data", Report: "ACTION: ./export.sh -- refresh the dashboard"}}
	recordActions(m, "summary")
	if len(m.Actions) != 1 || m.Actions[0].Department != "data" {
		t.Fatalf("task actions: %+v", m.Actions)
	}
}

func TestStudioTaskDepartments(t *testing.T) {
	ops := &protocol.StudioMission{ManagerID: "gm", BaseTree: "t", Cycle: "c", Stage: protocol.StudioOperationsStage, Room: "ops"}
	if !usesTasks(ops) || strings.Join(taskDepartments(ops), ",") != "ops,support,data" {
		t.Fatalf("operations stage: %v %v", usesTasks(ops), taskDepartments(ops))
	}
	eng := &protocol.StudioMission{ManagerID: "gm", BaseTree: "t", Cycle: "c", Stage: 3, Room: "engineering"}
	if !usesTasks(eng) || taskDepartments(eng)[0] != "engineering" {
		t.Fatal("engineering stage lost its task path")
	}
	if usesTasks(&protocol.StudioMission{ManagerID: "gm", Cycle: "c", Stage: protocol.StudioOperationsStage}) || usesTasks(&protocol.StudioMission{BaseTree: "t", Room: "engineering"}) {
		t.Fatal("unmanaged or uncheckpointed work split into tasks")
	}
	for _, d := range protocol.StudioOperationsDepartments {
		if taskRoles[d] == "" || studios[d] == "" {
			t.Fatalf("department %s has no role or brief", d)
		}
	}
}

func TestStudioProjectLessonsPreferRelevantWork(t *testing.T) {
	var items []protocol.BotItem
	add := func(n int, title string) {
		items = append(items, protocol.BotItem{Number: n, Title: title, Status: protocol.BotItemClosed, Summary: title + " accepted\ndetails", Studio: &protocol.StudioMission{ProjectID: "p", Phase: "review", Room: "product"}})
	}
	for i := 20; i > 2; i-- {
		add(i, "unrelated work")
	}
	add(2, "支付页面的退款流程")
	add(1, "checkout refund flow")
	notes := projectLessons(items, &protocol.StudioMission{ProjectID: "p", Criteria: "refund works"}, "退款 页面 refund")
	if len(notes) != lessonDetails+1 || !strings.Contains(notes[0], "#20") || !strings.Contains(notes[1], "#19") {
		t.Fatalf("newest records lost their details: %q", notes)
	}
	detailed := strings.Join(notes[:lessonDetails], "\n")
	if !strings.Contains(detailed, "#1 ·") || !strings.Contains(detailed, "#2 ·") {
		t.Fatalf("relevant records were summarized: %q", notes)
	}
	if terms := lessonTerms("退款流程 Refund"); !terms["退款"] || !terms["refund"] || terms["re"] {
		t.Fatalf("terms: %v", terms)
	}
}

func TestStudioOrderValidatesAutonomySettings(t *testing.T) {
	s, _ := newTestBotsService(t)
	for name, req := range map[string]protocol.StudioOrder{
		"turn timeout":  {TurnMinutes: protocol.MaxStudioTurnMinutes + 1},
		"check timeout": {CheckMinutes: -1},
		"watch":         {WatchHours: protocol.MaxStudioWatchHours + 1},
	} {
		if _, err := s.StudioOrder(t.Context(), req); err == nil || !strings.Contains(err.Error(), "invalid turn timeout") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	req := protocol.StudioOrder{Company: true, Managed: true, Enqueue: true, Room: "product", Objective: "grow", AutoRounds: 1, WatchHours: 6}
	if _, err := s.StudioOrder(t.Context(), req); err == nil || !strings.Contains(err.Error(), "watching requires") {
		t.Fatalf("watch without signals: %v", err)
	}
	m := &protocol.StudioMission{ManagerID: "gm"}
	if m.TurnLimit() != 30*time.Minute || m.CheckLimit() != 20*time.Minute {
		t.Fatal("default limits changed")
	}
	m.TurnMinutes, m.CheckMinutes = 90, 45
	if m.TurnLimit() != 90*time.Minute || m.CheckLimit() != 45*time.Minute || (&protocol.StudioMission{}).TurnLimit() != 0 {
		t.Fatal("owner limits ignored")
	}
}

// studioFixture saves a settled assignment in a real checkout for the owner-run controls.
func studioFixture(t *testing.T, s *Service, m *protocol.StudioMission) protocol.BotItem {
	t.Helper()
	dir := t.TempDir()
	if err := exec.Command("git", "init", "-q", dir).Run(); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBot(protocol.BotCreateRequest{Name: "Ada", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := s.deps.Store.SaveWorkspace(protocol.Workspace{ID: "ws-" + t.Name(), ProjectID: "project", Cwd: dir, Branch: "studio/ship"})
	if err != nil {
		t.Fatal(err)
	}
	m.ProjectID = ws.ProjectID
	item, err := s.deps.Store.SaveBotItem(protocol.BotItem{ID: "studio-" + t.Name(), BotID: b.ID, WorkspaceID: ws.ID, Title: "Ship the refund flow", Status: protocol.BotItemClosed, Source: "studio", Studio: m})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func waitStudio(t *testing.T, s *Service, id string, done func(protocol.BotItem) bool) protocol.BotItem {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		it, ok, err := s.deps.Store.GetBotItem(id)
		if err != nil || !ok {
			t.Fatal(err)
		}
		if done(it) {
			return it
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %+v", it.Studio)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStudioOwnerRunsProposedActions(t *testing.T) {
	s, _ := newTestBotsService(t)
	s.deps.RedactOutput = func(_, out string) string { return strings.ReplaceAll(out, "token-1", "[filtered]") }
	t.Cleanup(s.studio.Wait)
	item := studioFixture(t, s, &protocol.StudioMission{Cycle: "c", Stage: protocol.StudioOperationsStage, Phase: "review", Actions: []protocol.StudioAction{
		{ID: "a1", Command: "echo deployed token-1", Status: actionProposed},
		{ID: "a2", Command: "exit 3", Status: actionProposed},
		{ID: "a3", Command: "echo never", Status: actionProposed},
	}})
	control := func(action, id string) (protocol.BotItem, error) {
		cur, _, _ := s.deps.Store.GetBotItem(item.ID)
		return s.StudioControl(protocol.StudioControl{ItemID: item.ID, UpdatedAt: cur.UpdatedAt, Action: action, ActionID: id})
	}
	if _, err := control("run-action", "a9"); err == nil {
		t.Fatal("ran an unknown action")
	}
	saved, err := control("run-action", "a1")
	if err != nil || saved.Studio.Actions[0].Status != actionRunning {
		t.Fatal(saved.Studio, err)
	}
	done := waitStudio(t, s, item.ID, func(it protocol.BotItem) bool { return it.Studio.Actions[0].Status != actionRunning })
	if a := done.Studio.Actions[0]; a.Status != actionDone || a.ExitCode == nil || *a.ExitCode != 0 || a.Output != "deployed [filtered]" || a.At == nil {
		t.Fatalf("finished action: %+v", a)
	}
	if _, err := control("run-action", "a1"); err == nil {
		t.Fatal("reran a finished action")
	}
	if _, err := control("run-action", "a2"); err != nil {
		t.Fatal(err)
	}
	failed := waitStudio(t, s, item.ID, func(it protocol.BotItem) bool { return it.Studio.Actions[1].Status != actionRunning })
	if a := failed.Studio.Actions[1]; a.Status != actionFailed || a.ExitCode == nil || *a.ExitCode != 3 {
		t.Fatalf("failed action: %+v", a)
	}
	dismissed, err := control("dismiss-action", "a3")
	if err != nil || dismissed.Studio.Actions[2].Status != actionDismissed {
		t.Fatal(dismissed.Studio, err)
	}
	if _, err := control("run-action", "a3"); err == nil {
		t.Fatal("ran a dismissed action")
	}
}

func TestStudioOpenChangeRequest(t *testing.T) {
	s, _ := newTestBotsService(t)
	t.Cleanup(s.studio.Wait)
	item := studioFixture(t, s, &protocol.StudioMission{Cycle: "c", Stage: protocol.StudioReleaseStage, Phase: "review", Lead: "Rei", Criteria: "refunds settle"})
	open := func() (protocol.BotItem, error) {
		cur, _, _ := s.deps.Store.GetBotItem(item.ID)
		return s.StudioControl(protocol.StudioControl{ItemID: item.ID, UpdatedAt: cur.UpdatedAt, Action: "open-pr"})
	}
	if _, err := open(); err == nil {
		t.Fatal("opened a change request without a handoff")
	}
	item.Studio.Handoff = &protocol.StudioHandoff{Branch: "studio/ship", WorkspaceID: item.WorkspaceID}
	if _, err := s.deps.Store.SaveBotItem(item); err != nil {
		t.Fatal(err)
	}
	if _, err := open(); err == nil {
		t.Fatal("opened a change request without a forge")
	}
	calls := 0
	fail := true
	s.deps.OpenChangeRequest = func(_ context.Context, cwd, title, body string) (string, error) {
		calls++
		if title != "Ship the refund flow" || !strings.Contains(body, "refunds settle") {
			t.Errorf("title %q body %q", title, body)
		}
		if fail {
			return "", errors.New("push rejected")
		}
		return "https://forge.example/pr/7", nil
	}
	saved, err := open()
	if err != nil || saved.Studio.Handoff.ChangeRequestStatus != "opening" {
		t.Fatal(saved.Studio.Handoff, err)
	}
	failed := waitStudio(t, s, item.ID, func(it protocol.BotItem) bool { return it.Studio.Handoff.ChangeRequestStatus != "opening" })
	if h := failed.Studio.Handoff; h.ChangeRequestStatus != "failed" || h.ChangeRequestError != "push rejected" || h.ChangeRequest != "" {
		t.Fatalf("failed request: %+v", h)
	}
	fail = false
	if _, err := open(); err != nil {
		t.Fatal(err)
	}
	opened := waitStudio(t, s, item.ID, func(it protocol.BotItem) bool { return it.Studio.Handoff.ChangeRequest != "" })
	if h := opened.Studio.Handoff; h.ChangeRequest != "https://forge.example/pr/7" || h.ChangeRequestStatus != "" || h.ChangeRequestError != "" {
		t.Fatalf("opened request: %+v", h)
	}
	if again, err := open(); err != nil || again.Studio.Handoff.ChangeRequest == "" || calls != 2 {
		t.Fatal("reopened a change request", err, calls)
	}
}

func TestStudioWatchRecordsUnchangedSignals(t *testing.T) {
	s, _ := newTestBotsService(t)
	t.Cleanup(s.studio.Wait)
	m := &protocol.StudioMission{ManagerID: "gm", Cycle: "c", Stage: protocol.StudioFinanceStage, Phase: "review", Signals: "echo steady", SignalReport: "steady",
		Mandate: &protocol.StudioMandate{Objective: "grow", WatchHours: 1, AutoRounds: 1}, Strategy: &protocol.StudioStrategy{Action: "hold", Reason: "wait for data"}}
	item := studioFixture(t, s, m)
	item.Status = protocol.BotItemNeedsYou
	item, err := s.deps.Store.SaveBotItem(item)
	if err != nil {
		t.Fatal(err)
	}
	if !watching(item) || watchDue(item, time.Now()) || !watchDue(item, time.Now().Add(time.Hour)) {
		t.Fatal("watch schedule")
	}
	stopped := item
	stopped.Studio = &protocol.StudioMission{}
	*stopped.Studio = *m
	stopped.Studio.Strategy = &protocol.StudioStrategy{Action: "propose"}
	if watching(stopped) {
		t.Fatal("watched a round that already has a proposal")
	}
	s.watchStep(time.Now().Add(2 * time.Hour))
	read := waitStudio(t, s, item.ID, func(it protocol.BotItem) bool { return it.Studio.WatchedAt != nil })
	if read.Studio.Strategy == nil || read.Studio.Strategy.Action != "hold" || read.Status != protocol.BotItemNeedsYou {
		t.Fatalf("unchanged signals reopened the review: %+v", read.Studio)
	}
	if watchDue(read, time.Now().Add(30*time.Minute)) {
		t.Fatal("the reading did not restart the interval")
	}
}
