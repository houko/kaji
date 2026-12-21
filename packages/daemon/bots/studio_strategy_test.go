//go:build !js

package bots

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioStrategyConstraints(t *testing.T) {
	for _, text := range []string{
		`{"action":"hold","reason":"Missing usage data"}`,
		`{"action":"complete","reason":"All cases passed"}`,
		`{"action":"propose","reason":"Slow startup","brief":"Reduce launch time","criteria":"Cold start under two seconds"}`,
	} {
		if _, err := parseStudioStrategy(text, "Measure startup"); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{
		`{}`, `{"action":"start","reason":"do it"}`,
		`{"action":"hold","reason":"wait","brief":"start"}`,
		`{"action":"complete","reason":"done"} extra`,
		`{"action":"propose","brief":"New launch","reason":"slow"}`,
		`{"action":"propose","brief":"MEASURE  startup","reason":"slow","criteria":"speed"}`,
		`{"action":"propose","brief":"Profile","reason":"slow","criteria":"speed","budget":10}`,
		`{"action":"propose","brief":"Profile","reason":"slow","criteria":"speed","check":"run"}`,
	} {
		if _, err := parseStudioStrategy(text, "Measure startup"); err == nil {
			t.Fatalf("invalid strategy accepted: %s", text)
		}
	}
}

func TestStudioObjectiveStaffSelection(t *testing.T) {
	pass := 0
	goal := &protocol.StudioMandate{Objective: "ship", Round: 2}
	prior := func(id, project, phase string) protocol.BotItem {
		m := &protocol.StudioMission{Phase: phase, Provider: "script", Mandate: goal, ProjectID: project, Evidence: &protocol.StudioEvidence{ExitCode: &pass}, Hires: []protocol.StudioHire{{EmployeeID: id, Role: "Engineer", Report: "work"}}}
		return protocol.BotItem{Status: protocol.BotItemClosed, Studio: m}
	}
	repaired := prior("b", "here", "review")
	repaired.Studio.PastChecks = []protocol.StudioCheckResult{{Passed: false}}
	items := []protocol.BotItem{prior("a", "here", "review"), repaired, prior("a", "here", "returned"), prior("b", "elsewhere", "review")}
	a, b := [2]string{"a", "engineer"}, [2]string{"b", "engineer"}
	m := &protocol.StudioMission{ProjectID: "here", Mandate: goal}
	stats := staffExperience(items, m)
	if stats[a].verified != 1 || stats[a].accepted != 1 || stats[b].verified != 0 || stats[b].familiar != 1 || stats[b].accepted != 2 {
		t.Fatalf("wrong experience %+v", stats)
	}
	m.Mandate = nil
	old := staffExperience(items, m)
	if old[a].score() != 1 || old[b].score() != 2 {
		t.Fatalf("changed ordinary staffing %+v", old)
	}
}

func TestStudioWeekWithRestarts(t *testing.T) {
	s, _ := newTestBotsService(t)
	start := time.Date(2026, 12, 14, 0, 0, 0, 0, time.FixedZone("JST", 9*3600))
	it := protocol.BotItem{ID: "settlement", Status: protocol.BotItemNeedsYou, Studio: &protocol.StudioMission{Stage: 9, Cycle: "launch", ManagerID: "gm", Phase: "review", Strategy: &protocol.StudioStrategy{Action: "propose", Brief: "Rehearse"}}}
	if _, err := s.deps.Store.SaveBotItem(it); err != nil {
		t.Fatal(err)
	}
	// Advance the local clock by seven days and restart the scheduler cache during each reporting window.
	for h := 0; h < 7*24; h++ {
		now := start.Add(time.Duration(h) * time.Hour)
		if h%4 == 0 {
			s.lastReport = ""
		}
		s.recordReports(now)
		s.recordReports(now.Add(30 * time.Second))
	}
	reports, err := s.deps.Store.StudioReports()
	if err != nil || len(reports) != 15 {
		t.Fatalf("expected fourteen daily snapshots and one weekly snapshot, got %d: %v", len(reports), err)
	}
	periods := map[string]int{}
	for _, r := range reports {
		periods[r.Period]++
	}
	if periods["week"] != 1 || periods["morning"] != 7 || periods["evening"] != 7 {
		t.Fatalf("%v", periods)
	}
	list, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil || len(list) != 1 || list[0].Status != protocol.BotItemNeedsYou {
		t.Fatal("scheduler bypassed funding approval")
	}
}
