//go:build !js

package bots

import (
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"
)

func TestSwarmTeamRouting(t *testing.T) {
	for n := 2; n <= 64; n++ {
		for groups := 1; groups <= n; groups++ {
			hires := make([]protocol.StudioHire, n)
			for i := range hires {
				hires[i].Group = string(rune('一' + i%groups))
			}
			tasks := teamTasks(hires)
			seen := map[int]bool{}
			for i, task := range tasks {
				j := task.Reviewer - 1
				if j < 0 || j >= n || j == i || seen[j] || task.Lead != i%groups+1 {
					t.Fatalf("n=%d groups=%d index=%d task=%+v", n, groups, i, task)
				}
				if n >= groups*2 && hires[i].Group != hires[j].Group {
					t.Fatal("missed specialist")
				}
				seen[j] = true
			}
		}
	}
}

func TestSwarmDependencies(t *testing.T) {
	for _, ids := range []string{"[2]", "[0]", "[1,1]", "[-1]"} {
		if _, err := studioPlan(`[{"role":"a","task":"a"},{"role":"b","task":"b","dependsOn":`+ids+`}]`, 2); err == nil {
			t.Fatal(ids)
		}
	}
	hires, err := studioPlan(`[{"role":"a","task":"a"},{"role":"b","task":"b","dependsOn":[1]},{"role":"c","task":"c"}]`, 3)
	if err != nil {
		t.Fatal(err)
	}
	tasks := teamTasks(hires)
	if nextReady(tasks, []int{1, 2}) != 1 || nextReady(tasks, []int{1}) != -1 {
		t.Fatal("blocked chain stalled independent work")
	}
	tasks[0].Report = "done"
	if nextReady(tasks, []int{1, 2}) != 0 {
		t.Fatal("missing handoff")
	}
}

func TestStudioDispatchLimits(t *testing.T) {
	for _, bad := range []string{"QA=3,Art=6", "QA=-1", "QA=2,QA=1", "=5", "QA=3.5"} {
		if _, err := protocol.StudioQuotas(bad, 8); err == nil {
			t.Fatal(bad)
		}
	}
	q, err := protocol.StudioQuotas("开发=5，测试=2", 8)
	if err != nil || q["开发"] != 5 || q["测试"] != 2 {
		t.Fatal(q, err)
	}
	m := protocol.StudioMission{BudgetUSD: .3, Charges: []protocol.StudioCharge{{USD: .1}, {USD: .2}}}
	if !m.BudgetReached() || protocol.ValidStudioBudget(.001) || protocol.ValidStudioBudget(-1) {
		t.Fatal("budget limit")
	}
	m.BudgetUSD = 0
	if m.BudgetReached() {
		t.Fatal("disabled limit")
	}
}

func TestStudioAdjustments(t *testing.T) {
	hires := []protocol.StudioHire{{Role: "UI", Group: "Dev", Task: "client"}, {Role: "API", Group: "Dev", Task: "server"}}
	m := &protocol.StudioMission{Seats: 2, Parallelism: 2, Hires: hires, Tasks: teamTasks(hires)}
	change := func(req protocol.StudioControl) {
		t.Helper()
		if err := adjustTeam("one", m, req); err != nil {
			t.Fatal(err)
		}
		for i, task := range m.Tasks {
			if task.Reviewer == i+1 || reviewTarget(m.Tasks, i) < 0 || task.EmployeeID != m.Hires[i].EmployeeID {
				t.Fatal(m.Tasks)
			}
		}
	}
	change(protocol.StudioControl{Action: "reinforce", Role: "Test", Group: "QA", Assignment: "test", DependsOn: []int{2}})
	if err := adjustTeam("one", m, protocol.StudioControl{Action: "release", Member: 2}); err == nil {
		t.Fatal("lost dependency")
	}
	change(protocol.StudioControl{Action: "transfer", Member: 3, Group: "Dev"})
	change(protocol.StudioControl{Action: "capacity", Parallelism: 3})
	change(protocol.StudioControl{Action: "release", Member: 3})
	if m.Parallelism != 2 || m.Seats != 2 {
		t.Fatal("stale capacity")
	}
	m.Tasks[0].Report = "ready"
	m.Tasks[1].WorkspaceID = "old"
	m.Tasks[1].PeerReview = "out of date"
	change(protocol.StudioControl{Action: "rework", Member: 1, Assignment: "client v2"})
	if m.Tasks[0].Report != "" || m.Tasks[1].PeerReview != "" || m.Tasks[1].WorkspaceID != "old" {
		t.Fatal("stale review or discarded unrelated work")
	}
	change(protocol.StudioControl{Action: "replace", Member: 2, Role: "Backend"})
	if m.Tasks[1].WorkspaceID != "" || m.Tasks[1].EmployeeID == "" {
		t.Fatal("did not isolate replacement")
	}
}

func TestIntegrationWaitsForPrerequisite(t *testing.T) {
	tasks := []protocol.StudioTask{{Status: "blocked"}, {Status: "ready", DependsOn: []int{1}}, {Status: "ready"}}
	if integrationReady(tasks, 1) || !integrationReady(tasks, 2) {
		t.Fatal("conflict must block only dependent integrations")
	}
	tasks[0].Status = "integrated"
	if !integrationReady(tasks, 1) {
		t.Fatal("resolved dependency should unblock integration")
	}
}

func TestLessonsOnlyUseAcceptedProjectWork(t *testing.T) {
	m := &protocol.StudioMission{ProjectID: "this", Phase: "review", Minutes: "handoff"}
	a := protocol.BotItem{Studio: m, Status: protocol.BotItemClosed, Summary: "accepted"}
	b := a
	b.Studio = &protocol.StudioMission{ProjectID: "another", Phase: "review"}
	c := a
	c.Status = ""
	items := []protocol.BotItem{b, c, a}
	if len(projectLessons(items, m, "")) != 1 || len(projectLessons(items, &protocol.StudioMission{}, "")) != 0 {
		t.Fatal("unrelated project data in lessons")
	}
}
