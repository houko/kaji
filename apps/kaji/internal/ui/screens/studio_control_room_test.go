package screens

import (
	"testing"
	"time"

	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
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
			SessionID:   "se-ken",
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
				ActiveID: "se-ken",
			},
		},
		{
			ID:          "job-done",
			BotID:       "emp-mira",
			SessionID:   "se-mira",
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
		{ID: "emp-ken", Name: "Ken", Provider: "codex", HomeSessionID: "se-ken"},
		{ID: "bot-lounge", Name: "Scout", Provider: "claude", Purpose: "QA"},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "se-ken", Title: "Ken session", Status: protocol.SessionStatusRunning, Provider: "codex", UpdatedAt: now},
		{
			ID:        "se-standalone-perm",
			Title:     "Hotfix runner",
			Status:    protocol.SessionStatusRunning,
			Provider:  "claude",
			Model:     "opus",
			UpdatedAt: now,
			PendingPermissions: []protocol.SessionPermissionRequest{
				{ID: "perm-1", SessionID: "se-standalone-perm", ToolName: "Bash", Command: "git push"},
			},
		},
		{
			ID:        "se-standalone-err",
			Title:     "Broken deploy",
			Status:    protocol.SessionStatusError,
			LastError: "exit status 1",
			Provider:  "codex",
			UpdatedAt: now,
		},
		{
			ID:        "se-archived",
			Title:     "Old session",
			Status:    protocol.SessionStatusIdle,
			Archived:  true,
			UpdatedAt: now,
		},
		{
			ID:         "se-sidechat",
			Title:      "Side chat",
			Status:     protocol.SessionStatusRunning,
			SideChatOf: "se-ken",
			UpdatedAt:  now,
		},
	}

	list := companydata.BuildControlRoster(staff, items, bots, sessions, companydata.OfficeFloors{}, 5, now)
	if len(list) != 6 {
		t.Fatalf("expected 6 unified employees (3 staff + 1 lounge bot + 2 standalone sessions), got %d: %+v", len(list), list)
	}
	// Urgency sort order: Error first, then Attention, then Working, then Celebrating, then Idle.
	if list[0].Status != companydata.CtrlError || !list[0].Standalone || list[0].SessionID != "se-standalone-err" {
		t.Fatalf("expected standalone error session first, got %+v", list[0])
	}
	if list[1].Status != companydata.CtrlAttention || len(list[1].Permissions) != 1 || list[1].SessionID != "se-standalone-perm" {
		t.Fatalf("expected standalone permission session second, got %+v", list[1])
	}
	if list[2].Status != companydata.CtrlWorking || list[2].EmployeeID != "emp-ken" || list[2].Level != 1 {
		t.Fatalf("expected working Ken on 2F third, got %+v", list[2])
	}
	if list[3].Status != companydata.CtrlCelebrating || list[3].EmployeeID != "emp-mira" {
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
		Keys:      [4]string{"se-run", "se-perm", "se-err", "se-init"},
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
	sessions := []protocol.SessionSnapshot{
		{ID: "se-run", Status: protocol.SessionStatusRunning},
		{ID: "se-perm", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1"}}},
		{ID: "se-err", Status: protocol.SessionStatusError, LastError: "boom"},
		{ID: "se-init", Status: protocol.SessionStatusInitializing},
	}

	enrichFloorStatuses(&floor, items, sessions, now)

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
	// Running session -> live steer.
	p1 := companydata.PlanControlCommand(companydata.ControlEmployee{SessionID: "se-1", Room: "engineering", Level: 0, Status: companydata.CtrlWorking}, "focus on tests")
	if p1.Route != companydata.RouteSteer || p1.SessionID != "se-1" || p1.BeamKind != "command" {
		t.Fatalf("expected routeSteer, got %+v", p1)
	}
	// Idle session -> direct session message.
	p2 := companydata.PlanControlCommand(companydata.ControlEmployee{SessionID: "se-2", Room: "ops", Level: 1, Status: companydata.CtrlIdle}, "check logs")
	if p2.Route != companydata.RouteSession || p2.SessionID != "se-2" {
		t.Fatalf("expected routeSession, got %+v", p2)
	}
	// Active mission without direct session -> StudioControl note.
	p3 := companydata.PlanControlCommand(companydata.ControlEmployee{HasMission: true, MissionID: "m-1", MissionStatus: protocol.BotItemInProgress, Room: "design", Level: 0, Status: companydata.CtrlThinking}, "use dark palette")
	if p3.Route != companydata.RouteMissionNote || p3.MissionID != "m-1" {
		t.Fatalf("expected routeMissionNote, got %+v", p3)
	}
	// Idle employee in lounge -> dispatch new StudioOrder to product room.
	p4 := companydata.PlanControlCommand(companydata.ControlEmployee{BotID: "bot-1", Room: "lounge", Level: 0, Status: companydata.CtrlIdle}, "draft spec")
	if p4.Route != companydata.RouteDispatch || p4.Room != "product" || p4.BotID != "bot-1" || p4.BeamKind != "dispatch" {
		t.Fatalf("expected routeDispatch to product, got %+v", p4)
	}

	// Reassign room/floor payload + beam generation.
	rec := protocol.StudioEmployee{ID: "emp-1", Name: "Ada", Room: "product", Level: 0, Seat: 2, Skill: "Design"}
	updated, beam, ok := companydata.ReassignEmployeePayload(companydata.ControlEmployee{StaffRecord: &rec}, 2, "engineering", 42)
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
	if _, _, ok := companydata.ReassignEmployeePayload(companydata.ControlEmployee{StaffRecord: &rec}, 0, "product", 43); ok {
		t.Fatal("moving to same floor & room should return false")
	}

	// Auto dispatch room avoids busy rooms.
	auto := companydata.PickAutoDispatchRoom([]companydata.ControlEmployee{
		{Room: "product", Level: 0, Status: companydata.CtrlWorking},
		{Room: "design", Level: 0, Status: companydata.CtrlWorking},
		{Room: "engineering", Level: 0, Status: companydata.CtrlIdle},
	}, 0, false)
	if auto != "engineering" {
		t.Fatalf("expected auto dispatch to pick idle staffed engineering room, got %q", auto)
	}
	// The host refuses project work in engineering and launch without a check command.
	if got := companydata.PickAutoDispatchRoom([]companydata.ControlEmployee{{Room: "engineering", Status: companydata.CtrlIdle}, {Room: "launch", Status: companydata.CtrlIdle}}, 0, true); got == "engineering" || got == "launch" {
		t.Fatalf("auto dispatch sent project work to %q, which needs a check command", got)
	}
}
