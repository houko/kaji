//go:build !js

package bots

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioManagerReports(t *testing.T) {
	m := &protocol.StudioMission{Hires: []protocol.StudioHire{
		{Role: "Product", Report: "A01 " + strings.Repeat("验", 6500)},
		{Role: "QA", Report: "A02 check failed"},
		{Role: "No report"},
	}}
	reports := managerReports(m)
	if len(reports) != 2 || !strings.Contains(reports[0], "A01") || !strings.HasSuffix(reports[0], "…") || !strings.Contains(reports[1], "A02 check failed") {
		t.Fatal("worker evidence was lost or not bounded")
	}
	m.Hires = nil
	if len(managerReports(m)) != 0 {
		t.Fatal("invented work")
	}
}

func TestStudioManagerVerdict(t *testing.T) {
	for _, reply := range []string{"ok", `{"action":"approve"}`, `{"action":"publish","reason":"ship"}`, `{"action":"approve","reason":"  "}`, `{"action":"approve","reason":"ok"} trailing`, `{"action":"revise","reason":"` + strings.Repeat("字", 501) + `"}`} {
		if _, err := parseVerdict(reply); err == nil {
			t.Fatalf("accepted ambiguous decision %q", reply)
		}
	}
	for _, action := range []string{"approve", "revise", "escalate"} {
		v, err := parseVerdict(`{"action":"` + action + `","reason":" 已检查 "}`)
		if err != nil || v.Action != action || v.Reason != "已检查" {
			t.Fatalf("%+v %v", v, err)
		}
	}
}

func TestStudioReportsSchedule(t *testing.T) {
	s, _ := newTestBotsService(t)
	start := time.Date(2026, 12, 18, 9, 0, 0, 0, time.FixedZone("JST", 9*3600))
	pass := 0
	m := &protocol.StudioMission{Cycle: "game", ManagerID: "manager", Lead: "Aya", Phase: "review", Stage: 3,
		Charges:  []protocol.StudioCharge{{At: start.AddDate(0, 0, -5), USD: 8}, {At: start.AddDate(0, 0, -4), USD: 2}, {At: start, USD: 1}, {At: start.Add(time.Hour)}},
		Evidence: &protocol.StudioEvidence{FinishedAt: start, ExitCode: &pass}}
	it := protocol.BotItem{ID: "abc", Title: "Launch", Status: protocol.BotItemNeedsYou, Studio: m}
	if _, err := s.deps.Store.SaveBotItem(it); err != nil {
		t.Fatal(err)
	}
	s.recordReports(start.Add(-time.Second))
	if history, err := s.deps.Store.StudioReports(); err != nil || len(history) != 0 {
		t.Fatalf("before 9: %v %v", history, err)
	}
	s.recordReports(start)
	s.lastReport = "" // Simulate a restart with the same persistent store.
	s.recordReports(start.Add(time.Hour))
	s.recordReports(start.Add(9 * time.Hour))
	history, err := s.deps.Store.StudioReports()
	if err != nil || len(history) != 3 {
		t.Fatalf("snapshots %v %v", history, err)
	}
	week, day, plan := history[0], history[1], history[2]
	if week.Period != "week" || week.USD != 3 || day.Period != "evening" || day.USD != 1 || day.Unpriced != 1 || plan.Period != "morning" || plan.Unpriced != 0 || !plan.At.Equal(start) || day.Passed != 1 || day.Checked != 1 {
		t.Fatalf("period totals %+v", history)
	}
	it.Status, it.UpdatedAt = protocol.BotItemClosed, start
	next := protocol.BotItem{ID: "next", Status: protocol.BotItemPlanned, Studio: &protocol.StudioMission{Cycle: "game", Stage: 4, ManagerID: "manager"}}
	manual := protocol.BotItem{ID: "manual", Studio: &protocol.StudioMission{Cycle: "other", Charges: m.Charges}}
	for _, items := range [][]protocol.BotItem{{it, next, manual}, {next, manual, it}} {
		report := studioReport(start, "live", items)
		if len(report.Jobs) != 1 || report.Jobs[0].ItemID != "next" || report.Completed != 1 || report.USD != 1 {
			t.Fatalf("handoff %+v", report)
		}
	}
}

func TestStudioCancelDownstream(t *testing.T) {
	s, _ := newTestBotsService(t)
	var items []protocol.BotItem
	for i, id := range []string{"first", "second", "third", "unrelated"} {
		cycle := "a"
		if i == 3 {
			cycle = "b"
		}
		items = append(items, protocol.BotItem{ID: id, Status: protocol.BotItemPlanned, Studio: &protocol.StudioMission{Cycle: cycle, Stage: i, Phase: "held"}})
	}
	if err := s.deps.Store.SaveStudioCycle(items); err != nil {
		t.Fatal(err)
	}
	if _, err := s.editQueue(items[1], "cancel-queued"); err != nil {
		t.Fatal(err)
	}
	for i, item := range items {
		got, ok, err := s.deps.Store.GetBotItem(item.ID)
		want := i == 1 || i == 2
		if err != nil || !ok || (got.Status == protocol.BotItemClosed) != want || (got.Studio.Phase == "cancelled") != want {
			t.Fatalf("stage %d: %+v %v", i, got, err)
		}
	}
}

func TestStudioTakeoverIsScoped(t *testing.T) {
	s, _ := newTestBotsService(t)
	var list []protocol.BotItem
	for i, id := range []string{"first", "next", "other"} {
		cycle := "one"
		if i == 2 {
			cycle = "two"
		}
		list = append(list, protocol.BotItem{ID: id, Status: protocol.BotItemPlanned, Studio: &protocol.StudioMission{Cycle: cycle, Stage: i, ManagerID: "manager", Phase: "queued", AutoResume: true}})
	}
	if err := s.deps.Store.SaveStudioCycle(list); err != nil {
		t.Fatal(err)
	}
	take := func(it protocol.BotItem) error {
		_, err := s.StudioControl(protocol.StudioControl{ItemID: it.ID, Action: "takeover", UpdatedAt: it.UpdatedAt})
		return err
	}
	if err := take(list[1]); err == nil {
		t.Fatal("future handoff accepted")
	}
	if err := take(list[0]); err != nil {
		t.Fatal(err)
	}
	for i, it := range list {
		saved, ok, err := s.deps.Store.GetBotItem(it.ID)
		if err != nil || !ok {
			t.Fatal(err)
		}
		m := saved.Studio
		if m.OwnerReview != (i < 2) || m.AutoResume != (i == 2) || (m.Phase == "held") != (i == 0) {
			t.Fatalf("stage %d changed incorrectly: %+v", i, m)
		}
	}
}

func TestStudioCheckHistory(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	failed, passed := 1, 0
	m := &protocol.StudioMission{Cycle: "one", ManagerID: "lead", Evidence: &protocol.StudioEvidence{FinishedAt: now.AddDate(0, 0, -1), ExitCode: &failed}}
	archiveStudioCheck(m)
	archiveStudioCheck(m)
	m.Evidence = &protocol.StudioEvidence{FinishedAt: now, ExitCode: &passed}
	items := []protocol.BotItem{{ID: "test", Status: protocol.BotItemNeedsYou, Studio: m}}
	day, week := studioReport(now, "live", items), studioReport(now, "week", items)
	if day.Checked != 1 || day.Passed != 1 || week.Checked != 2 || week.Passed != 1 {
		t.Fatalf("day %+v week %+v", day, week)
	}
}

func TestStudioResumeBoundaries(t *testing.T) {
	m := protocol.StudioMission{ManagerID: "lead", AutoResume: true, CheckpointReady: true}
	if !canResumeHandoff(&m) {
		t.Fatal("settled handoff not recoverable")
	}
	for _, change := range []func(*protocol.StudioMission){
		func(v *protocol.StudioMission) { v.OwnerReview = true },
		func(v *protocol.StudioMission) { v.ActiveID = "in-flight" },
		func(v *protocol.StudioMission) { v.Recoveries = 1 },
		func(v *protocol.StudioMission) { v.BudgetUSD = 1; v.PriorUSD = 1 },
	} {
		v := m
		change(&v)
		if canResumeHandoff(&v) {
			t.Fatalf("unsafe repeat: %+v", v)
		}
	}
}
