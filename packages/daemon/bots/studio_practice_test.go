//go:build !js

package bots

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDailyPracticeSchedule(t *testing.T) {
	s, _ := newTestBotsService(t)
	today := time.Date(2026, 12, 31, 17, 0, 0, 0, time.Local)
	step := func(at time.Time, want int) []protocol.BotItem {
		t.Helper()
		if err := s.practiceStep(at); err != nil {
			t.Fatal(err)
		}
		list, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(list) != want {
			t.Fatalf("at %s: %d items, expected %d: %v", at, len(list), want, err)
		}
		return list
	}
	step(today, 0)
	s.deps.StudioPractice = true
	day := step(today, len(protocol.StudioCycle))
	step(today, len(protocol.StudioCycle))
	tomorrow := today.Add(16 * time.Hour)
	step(tomorrow, len(protocol.StudioCycle))
	for _, it := range day {
		it.Status = protocol.BotItemClosed
		it.Studio.Phase = "review"
		if _, err := s.deps.Store.SaveBotItem(it); err != nil {
			t.Fatal(err)
		}
	}
	step(today, len(protocol.StudioCycle))
	step(tomorrow.Add(-time.Minute), len(protocol.StudioCycle))
	op, err := s.StudioOperations()
	if err != nil || !op.Practice || op.Limits.DailyTurns != 40 {
		t.Fatal("missing practice defaults", err)
	}
	set := func(turns int, paused bool) {
		t.Helper()
		op.Limits.DailyTurns, op.Limits.PracticePaused = turns, paused
		op.Limits, err = s.SetStudioLimits(op.Limits)
		if err != nil {
			t.Fatal(err)
		}
	}
	set(40, true)
	step(tomorrow, len(protocol.StudioCycle))
	set(practiceTurns-1, false)
	step(tomorrow, len(protocol.StudioCycle))
	set(40, false)
	step(tomorrow, 2*len(protocol.StudioCycle))
	step(tomorrow, 2*len(protocol.StudioCycle))
	staff, err := s.StudioStaff()
	if err != nil || len(staff) != len(protocol.StudioCycle) {
		t.Fatalf("duplicated leads %d: %v", len(staff), err)
	}
}

func TestDailyPracticePreservesApproval(t *testing.T) {
	s, _ := newTestBotsService(t)
	s.deps.StudioPractice = true
	now := time.Now()
	if err := s.practiceStep(now); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range list {
		m := it.Studio
		if m.Stage != 5 {
			continue
		}
		it.Status = protocol.BotItemNeedsYou
		it.Summary = "checked"
		m.Phase, m.Decision = "review", "escalate"
		for _, reason := range []string{"owner", "budget", "project", "other"} {
			m.OwnerReview = reason == "owner"
			m.DecisionReason, m.ProjectID = "", ""
			if reason == "budget" {
				m.DecisionReason = "daily turn limit reached"
			}
			if reason == "project" {
				m.ProjectID = "real-project"
			}
			if reason == "other" {
				m.Cycle = "cycle-manual"
			}
			if _, err = s.deps.Store.SaveBotItem(it); err != nil {
				t.Fatal(err)
			}
			if err = s.practiceStep(now); err != nil {
				t.Fatal(err)
			}
			cur, ok, err := s.deps.Store.GetBotItem(it.ID)
			if !ok || err != nil || cur.Status != protocol.BotItemNeedsYou {
				t.Fatalf("lost %s approval", reason)
			}
		}
		return
	}
	t.Fatal("release stage missing")
}
