//go:build !js

package bots

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioOperationsLimits(t *testing.T) {
	s, _ := newTestBotsService(t)
	now := time.Date(2026, 12, 31, 23, 59, 30, 0, time.UTC)
	limits, err := s.SetStudioLimits(protocol.StudioLimits{DailyTurns: 7, MonthlyUSD: 5, Departments: map[string]float64{"design": 2}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetStudioLimits(protocol.StudioLimits{}); err == nil {
		t.Fatal("stale update")
	}
	bad := limits
	bad.DailyTurns = -1
	if _, err = s.SetStudioLimits(bad); err == nil {
		t.Fatal("negative limit")
	}
	if err = s.reserveStudioTurn(now, "design", "codex"); err != nil {
		t.Fatal(err)
	}
	if err = s.settleStudioTurn(now, "design", 2); err != nil {
		t.Fatal(err)
	}
	if s.reserveStudioTurn(now, "design", "codex") == nil {
		t.Fatal("department overspend")
	}
	var started atomic.Int32
	var workers sync.WaitGroup
	for range 24 {
		workers.Go(func() {
			if s.reserveStudioTurn(now, "support", "codex") == nil {
				started.Add(1)
			}
		})
	}
	workers.Wait()
	if started.Load() != 6 {
		t.Fatalf("admitted %d support turns", started.Load())
	}
	next := now.Add(time.Minute)
	if err = s.reserveStudioTurn(next, "design", "codex"); err != nil {
		t.Fatal(err)
	}
	if err = s.settleStudioTurn(now, "support", 3); err != nil {
		t.Fatal(err)
	}
	old, err := s.studioAccounts(now)
	if err != nil || old.Ledger.Total != (protocol.StudioSpend{USD: 5, Unpriced: 5, Turns: 7}) {
		t.Fatalf("previous month %+v %v", old.Ledger, err)
	}
	limits.DailyTurns = 0
	if _, err = s.SetStudioLimits(limits); err != nil {
		t.Fatal(err)
	}
	if s.reserveStudioTurn(next, "support", "codex") == nil {
		t.Fatal("unpriced work with no hard ceiling")
	}
	if s.reserveStudioTurn(now, "support", "codex") == nil {
		t.Fatal("company overspend")
	}
	if err = s.settleStudioTurn(next, "design", 1); err != nil {
		t.Fatal(err)
	}
	if err = s.reserveStudioTurn(next, "support", "codex"); err != nil {
		t.Fatal(err)
	}
}

func TestStudioOperationsAgenda(t *testing.T) {
	var op protocol.StudioOperations
	studioFindings(&op, []protocol.BotItem{
		{ID: "next", Studio: &protocol.StudioMission{Cycle: "a", Stage: 2}},
		{ID: "first", Status: protocol.BotItemNeedsYou, Studio: &protocol.StudioMission{Cycle: "a", Stage: 1, DecisionReason: "daily turn limit reached"}},
		{ID: "accepted", Status: protocol.BotItemClosed, Summary: "Decision", Studio: &protocol.StudioMission{Phase: "review"}},
		{ID: "returned", Status: protocol.BotItemClosed, Summary: "Rejected", Studio: &protocol.StudioMission{Phase: "returned"}},
	})
	if len(op.Attention) != 1 || op.Attention[0].Kind != "budget" || len(op.Minutes) != 1 || op.Minutes[0].ItemID != "first" || len(op.Knowledge) != 1 || op.Knowledge[0].ItemID != "accepted" {
		t.Fatalf("agenda %+v", op)
	}
}

func TestStudioOperationsFeedback(t *testing.T) {
	var op protocol.StudioOperations
	note := protocol.BotItemComment{AuthorType: "user", Body: "Fix copy"}
	studioFindings(&op, []protocol.BotItem{
		{ID: "pending", Status: protocol.BotItemPlanned, Comments: []protocol.BotItemComment{note, note}, Studio: &protocol.StudioMission{ProjectID: "p", Feedback: "Fix copy"}},
		{ID: "closed", Status: protocol.BotItemClosed, Comments: []protocol.BotItemComment{note}, Studio: &protocol.StudioMission{ProjectID: "q", Phase: "review"}},
	})
	if len(op.Attention) != 1 || op.Attention[0].Kind != "feedback" || op.Attention[0].ItemID != "pending" {
		t.Fatalf("unexpected feedback %+v", op.Attention)
	}
}

func TestStudioPracticePricing(t *testing.T) {
	now := time.Now()
	m := &protocol.StudioMission{ManagerID: "manager", Cycle: "cycle", Charges: []protocol.StudioCharge{
		{Provider: "demo", At: now}, {Provider: "codex", At: now}, {Provider: "other", At: now, USD: 1},
	}}
	report := studioReport(now, "morning", []protocol.BotItem{{Studio: m}})
	if report.Unpriced != 1 || report.USD != 1 {
		t.Fatalf("practice pricing %+v", report)
	}
}
