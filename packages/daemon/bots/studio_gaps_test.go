//go:build !js

package bots

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioMissionCeilings(t *testing.T) {
	m := &protocol.StudioMission{MaxTurns: 3, PriorTurns: 1, Charges: []protocol.StudioCharge{{}}}
	if m.BudgetReached() || m.TurnsUsed() != 2 {
		t.Fatalf("reached early at %d turns", m.TurnsUsed())
	}
	// Subscription turns report no cost, so only the turn ceiling stops them.
	m.Charges = append(m.Charges, protocol.StudioCharge{Failed: true})
	if !m.BudgetReached() {
		t.Fatal("turn ceiling ignored")
	}
	if (&protocol.StudioMission{BudgetUSD: 1, Charges: []protocol.StudioCharge{{USD: 1}}}).BudgetReached() != true {
		t.Fatal("USD ceiling ignored")
	}
	for repairs, want := range map[int]int{0: 1, 2: 2, 9: protocol.MaxStudioRepairs} {
		if got := (&protocol.StudioMission{Repairs: repairs}).RepairLimit(); got != want {
			t.Fatalf("repairs %d: limit %d", repairs, got)
		}
	}
}

func TestStudioStageHeads(t *testing.T) {
	s, _ := newTestBotsService(t)
	gm, err := s.CreateBot(protocol.BotCreateRequest{Name: "Mira", Provider: "codex", Model: "gpt", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	head, err := s.CreateBot(protocol.BotCreateRequest{Name: "Ken", Provider: "claude", Model: "opus", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.registerLead(head, "engineering", 2, nil); err != nil {
		t.Fatal(err)
	}
	staff, err := s.StudioStaff()
	if err != nil {
		t.Fatal(err)
	}
	if got, reason := s.stageHead(gm, staff, "engineering", 2); got.ID != head.ID || reason != "" {
		t.Fatalf("a head on another model was replaced: %s %q", got.Name, reason)
	}
	if got, reason := s.stageHead(gm, staff, "design", 3); got.ID != gm.ID || reason != "" {
		t.Fatalf("a vacant department reported a fallback: %s %q", got.Name, reason)
	}
	wider := protocol.BotPermFull
	if _, err := s.UpdateBot(protocol.BotUpdateRequest{BotID: head.ID, PermissionMode: &wider}); err != nil {
		t.Fatal(err)
	}
	if got, reason := s.stageHead(gm, staff, "engineering", 2); got.ID != gm.ID || !strings.Contains(reason, "permissions") {
		t.Fatalf("a head with wider permissions took the stage: %s %q", got.Name, reason)
	}
	ask, paused := protocol.BotPermAsk, true
	if _, err := s.UpdateBot(protocol.BotUpdateRequest{BotID: head.ID, PermissionMode: &ask, Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	if got, reason := s.stageHead(gm, staff, "engineering", 2); got.ID != gm.ID || !strings.Contains(reason, "paused") {
		t.Fatalf("a paused head took the stage: %s %q", got.Name, reason)
	}
}

func TestStudioProjectLessonsKeepEarlierWork(t *testing.T) {
	var items []protocol.BotItem
	for i := range 12 {
		items = append(items, protocol.BotItem{Number: 12 - i, Title: fmt.Sprintf("brief %d", 12-i), Status: protocol.BotItemClosed, Summary: fmt.Sprintf("result %d\ndetails", 12-i), Studio: &protocol.StudioMission{ProjectID: "p", Phase: "review", Room: "product"}})
	}
	notes := projectLessons(items, &protocol.StudioMission{ProjectID: "p"}, "")
	if len(notes) != lessonDetails+1 || !strings.Contains(notes[0], "#12") {
		t.Fatalf("lessons: %q", notes)
	}
	older := notes[lessonDetails]
	if !strings.Contains(older, "#1 · product / brief 1 — result 1") || strings.Contains(older, "details") {
		t.Fatalf("older work: %q", older)
	}
}

func TestStudioFindingsReportCoveredStages(t *testing.T) {
	var op protocol.StudioOperations
	studioFindings(&op, []protocol.BotItem{{ID: "a", Title: "Ship", Status: protocol.BotItemPlanned, Studio: &protocol.StudioMission{Cycle: "c", Stage: 3, Phase: "queued", Fallback: "Mira covers Engineer: Ken is paused"}}})
	if len(op.Attention) != 1 || op.Attention[0].Kind != "staffing" || !strings.Contains(op.Attention[0].Detail, "Ken is paused") {
		t.Fatalf("attention: %+v", op.Attention)
	}
}

func TestStudioBotLoad(t *testing.T) {
	active := []protocol.BotItem{
		{BotID: "a", Status: protocol.BotItemInProgress, Studio: &protocol.StudioMission{}},
		{BotID: "a", Status: protocol.BotItemInProgress},
		{BotID: "a", Status: protocol.BotItemPlanned, Studio: &protocol.StudioMission{}},
		{BotID: "b", Status: protocol.BotItemInProgress, Studio: &protocol.StudioMission{}},
	}
	if n := studioBotLoad(active, "a"); n != 1 {
		t.Fatalf("load %d", n)
	}
}

func TestStudioSignalsValidation(t *testing.T) {
	if validateSignals(&protocol.StudioMission{Signals: "gh issue list", Provider: "demo", ProjectID: "p"}) == nil {
		t.Fatal("demo signals accepted")
	}
	if validateSignals(&protocol.StudioMission{Signals: "gh issue list", Provider: "codex"}) == nil {
		t.Fatal("signals without a project accepted")
	}
	if err := validateSignals(&protocol.StudioMission{Signals: "gh issue list", Provider: "codex", ProjectID: "p"}); err != nil {
		t.Fatal(err)
	}
}

func TestStudioHandoffMessage(t *testing.T) {
	msg := handoffMessage(protocol.BotItem{ID: "studio-1", Title: "  Build   a puzzle ", Studio: &protocol.StudioMission{Lead: "Sora", Criteria: "Solvable", Check: "go test ./..."}})
	want := "Build a puzzle\n\nAcceptance criteria: Solvable\n\nCheck passed: go test ./...\n\nStudio assignment studio-1, led by Sora."
	if msg != want {
		t.Fatalf("message %q", msg)
	}
}
