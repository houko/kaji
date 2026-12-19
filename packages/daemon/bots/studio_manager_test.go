//go:build !js

package bots

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm/kaji/packages/protocol"
)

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
