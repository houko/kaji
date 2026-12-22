package screens

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBuildControlRosterUnified(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	staff := []protocol.StudioEmployee{
		{ID: "emp-mira", Name: "Mira", Room: "product", Level: 0, Seat: 0, Skill: "Product Lead"},
		{ID: "emp-ken", Name: "Ken", Room: "engineering", Level: 1, Seat: 0, Skill: "Backend"},
		{ID: "emp-ada", Name: "Ada", Room: "design", Level: 2, Seat: 1, Skill: "UI Design"},
	}
	items := []protocol.BotItem{
		{
			ID:          "job-eng",
			BotID:       "emp-ken",
			AgentID:     "ag-ken",
			WorkspaceID: "ws-1",
			Title:       "Refactor telemetry pipeline",
			Status:      protocol.BotItemInProgress,
			CreatedAt:   now.Add(-10 * time.Minute),
			UpdatedAt:   now.Add(-1 * time.Minute),
			Studio: &protocol.StudioMission{
				Room:     "engineering",
				Level:    1,
				Lead:     "Ken",
				Phase:    "building",
				ActiveID: "ag-ken",
			},
		},
		{
			ID:          "job-done",
			BotID:       "emp-mira",
			AgentID:     "ag-mira",
			WorkspaceID: "ws-1",
			Title:       "Launch plan",
			Status:      protocol.BotItemClosed,
			CreatedAt:   now.Add(-20 * time.Minute),
			UpdatedAt:   now.Add(-45 * time.Second),
			Studio: &protocol.StudioMission{
				Room:  "product",
				Level: 0,
				Lead:  "Mira",
				Phase: "review",
			},
		},
	}
	bots := []protocol.Bot{
		{ID: "emp-ken", Name: "Ken", Provider: "codex", HomeAgentID: "ag-ken"},
		{ID: "bot-lounge", Name: "Scout", Provider: "claude", Purpose: "QA"},
	}
	agents := []protocol.AgentSnapshot{
		{ID: "ag-ken", Title: "Ken agent", Status: protocol.AgentStatusRunning, Provider: "codex", UpdatedAt: now},
		{
			ID:        "ag-standalone-perm",
			Title:     "Hotfix runner",
			Status:    protocol.AgentStatusRunning,
			Provider:  "claude",
			Model:     "opus",
			UpdatedAt: now,
			PendingPermissions: []protocol.AgentPermissionRequest{
				{ID: "perm-1", AgentID: "ag-standalone-perm", ToolName: "Bash", Command: "git push"},
			},
		},
		{
			ID:        "ag-standalone-err",
			Title:     "Broken deploy",
			Status:    protocol.AgentStatusError,
			LastError: "exit status 1",
			Provider:  "codex",
			UpdatedAt: now,
		},
		{
			ID:        "ag-archived",
			Title:     "Old session",
			Status:    protocol.AgentStatusIdle,
			Archived:  true,
			UpdatedAt: now,
		},
		{
			ID:         "ag-sidechat",
			Title:      "Side chat",
			Status:     protocol.AgentStatusRunning,
			SideChatOf: "ag-ken",
			UpdatedAt:  now,
		},
	}

	list := buildControlRoster(staff, items, bots, agents, officeFloors{}, 5, now)
	if len(list) != 6 {
		t.Fatalf("expected 6 unified employees (3 staff + 1 lounge bot + 2 standalone agents), got %d: %+v", len(list), list)
	}
	// Urgency sort order: Error first, then Attention, then Working, then Celebrating, then Idle.
	if list[0].Status != ctrlError || !list[0].Standalone || list[0].AgentID != "ag-standalone-err" {
		t.Fatalf("expected standalone error agent first, got %+v", list[0])
	}
	if list[1].Status != ctrlAttention || len(list[1].Permissions) != 1 || list[1].AgentID != "ag-standalone-perm" {
		t.Fatalf("expected standalone permission agent second, got %+v", list[1])
	}
	if list[2].Status != ctrlWorking || list[2].EmployeeID != "emp-ken" || list[2].Level != 1 {
		t.Fatalf("expected working Ken on 2F third, got %+v", list[2])
	}
	if list[3].Status != ctrlCelebrating || list[3].EmployeeID != "emp-mira" {
		t.Fatalf("expected recently completed Mira celebrating fourth, got %+v", list[3])
	}

	// Summary counts & floor alert counts.
	sum := summarizeControlRoster(list)
	if sum.Total != 6 || sum.Error != 1 || sum.Attention != 1 || sum.Working != 1 || sum.Idle != 3 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	if sum.AlertByFloor[0] != 2 || sum.ByFloor[1] != 1 || sum.ByFloor[2] != 1 {
		t.Fatalf("unexpected per-floor counts: byFloor=%v alertByFloor=%v", sum.ByFloor, sum.AlertByFloor)
	}

	// Filtering by floor and status.
	only2F := filterControlRoster(list, 1, "all")
	if len(only2F) != 1 || only2F[0].EmployeeID != "emp-ken" {
		t.Fatalf("floor filter 2F failed: %+v", only2F)
	}
	onlyAttention := filterControlRoster(list, -1, "attention")
	if len(onlyAttention) != 2 {
		t.Fatalf("attention filter should include error + attention (2), got %d", len(onlyAttention))
	}
	onlyWorking := filterControlRoster(list, -1, "working")
	if len(onlyWorking) != 1 || onlyWorking[0].EmployeeID != "emp-ken" {
		t.Fatalf("working filter failed: %+v", onlyWorking)
	}
}

func TestEnrichFloorStatuses(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	var floor [12]studio.Crew
	floor[0] = studio.Crew{
		Room:      "engineering",
		Job:       "job-1",
		Phase:     "building",
		Active:    0,
		Names:     [4]string{"Ken", "Ada", "Bo", "Cy"},
		Keys:      [4]string{"ag-run", "ag-perm", "ag-err", "ag-init"},
		Employees: [4]string{"emp-0", "emp-1", "emp-2", "emp-3"},
	}
	floor[1] = studio.Crew{
		Room:      "product",
		Job:       "job-done",
		Phase:     "idle",
		Names:     [4]string{"Mira"},
		Employees: [4]string{"emp-mira"},
	}
	items := []protocol.BotItem{
		{
			ID:        "job-1",
			Status:    protocol.BotItemInProgress,
			UpdatedAt: now,
			Studio:    &protocol.StudioMission{Room: "engineering", Phase: "building"},
		},
		{
			ID:        "job-done",
			Status:    protocol.BotItemClosed,
			UpdatedAt: now.Add(-30 * time.Second),
			Studio:    &protocol.StudioMission{Room: "product", Phase: "review"},
		},
	}
	agents := []protocol.AgentSnapshot{
		{ID: "ag-run", Status: protocol.AgentStatusRunning},
		{ID: "ag-perm", Status: protocol.AgentStatusRunning, PendingPermissions: []protocol.AgentPermissionRequest{{ID: "p1"}}},
		{ID: "ag-err", Status: protocol.AgentStatusError, LastError: "boom"},
		{ID: "ag-init", Status: protocol.AgentStatusInitializing},
	}

	enrichFloorStatuses(&floor, items, agents, now)

	want := [4]string{studio.SeatWorking, studio.SeatAttention, studio.SeatError, studio.SeatThinking}
	if floor[0].SeatStatuses != want {
		t.Fatalf("engineering SeatStatuses = %v, want %v", floor[0].SeatStatuses, want)
	}
	if !floor[0].Working[0] || floor[0].Working[1] || floor[0].Working[2] || floor[0].Working[3] {
		t.Fatalf("engineering Working = %v, want [true false false false]", floor[0].Working)
	}
	if floor[1].SeatStatuses[0] != studio.SeatCelebrating {
		t.Fatalf("product seat 0 expected celebrating, got %q", floor[1].SeatStatuses[0])
	}
}

func TestPlanControlCommandAndReassignPayload(t *testing.T) {
	// Running agent -> live steer.
	p1 := planControlCommand(controlEmployee{AgentID: "ag-1", Room: "engineering", Level: 0, Status: ctrlWorking}, "focus on tests")
	if p1.Route != routeSteer || p1.AgentID != "ag-1" || p1.BeamKind != "command" {
		t.Fatalf("expected routeSteer, got %+v", p1)
	}
	// Idle agent -> direct agent message.
	p2 := planControlCommand(controlEmployee{AgentID: "ag-2", Room: "ops", Level: 1, Status: ctrlIdle}, "check logs")
	if p2.Route != routeAgent || p2.AgentID != "ag-2" {
		t.Fatalf("expected routeAgent, got %+v", p2)
	}
	// Active mission without direct agent -> StudioControl note.
	p3 := planControlCommand(controlEmployee{HasMission: true, MissionID: "m-1", MissionStatus: protocol.BotItemInProgress, Room: "design", Level: 0, Status: ctrlThinking}, "use dark palette")
	if p3.Route != routeMissionNote || p3.MissionID != "m-1" {
		t.Fatalf("expected routeMissionNote, got %+v", p3)
	}
	// Idle employee in lounge -> dispatch new StudioOrder to product room.
	p4 := planControlCommand(controlEmployee{BotID: "bot-1", Room: "lounge", Level: 0, Status: ctrlIdle}, "draft spec")
	if p4.Route != routeDispatch || p4.Room != "product" || p4.BotID != "bot-1" || p4.BeamKind != "dispatch" {
		t.Fatalf("expected routeDispatch to product, got %+v", p4)
	}

	// Reassign room/floor payload + beam generation.
	rec := protocol.StudioEmployee{ID: "emp-1", Name: "Ada", Room: "product", Level: 0, Seat: 2, Skill: "Design"}
	updated, beam, ok := reassignEmployeePayload(controlEmployee{StaffRecord: &rec}, 2, "engineering", 42)
	if !ok {
		t.Fatal("expected valid reassign payload")
	}
	if updated.Level != 2 || !updated.Upper || updated.Room != "engineering" || updated.Seat != 0 {
		t.Fatalf("unexpected reassigned employee: %+v", updated)
	}
	if beam.ID != 42 || beam.FromRoom != "product" || beam.ToRoom != "engineering" || beam.Kind != "reassign" {
		t.Fatalf("unexpected reassign beam: %+v", beam)
	}
	// No-op move returns false.
	if _, _, ok := reassignEmployeePayload(controlEmployee{StaffRecord: &rec}, 0, "product", 43); ok {
		t.Fatal("moving to same floor & room should return false")
	}

	// Auto dispatch room avoids busy rooms.
	auto := pickAutoDispatchRoom([]controlEmployee{
		{Room: "product", Level: 0, Status: ctrlWorking},
		{Room: "design", Level: 0, Status: ctrlWorking},
		{Room: "engineering", Level: 0, Status: ctrlIdle},
	}, 0, false)
	if auto != "engineering" {
		t.Fatalf("expected auto dispatch to pick idle staffed engineering room, got %q", auto)
	}
	// The host refuses project work in engineering and launch without a check command.
	if got := pickAutoDispatchRoom([]controlEmployee{{Room: "engineering", Status: ctrlIdle}, {Room: "launch", Status: ctrlIdle}}, 0, true); got == "engineering" || got == "launch" {
		t.Fatalf("auto dispatch sent project work to %q, which needs a check command", got)
	}
}
