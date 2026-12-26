//go:build !js

package bots

import (
	"context"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioTurnReturnsTheReportOfALongSession(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "the login page works" })
	bot, err := f.svc.CreateBot(protocol.BotCreateRequest{Name: "Ada", Provider: "grouptest"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := f.store.SaveWorkspace(protocol.Workspace{ID: "ws-studio", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	item, err := f.store.SaveBotItem(protocol.BotItem{ID: "studio-1", BotID: bot.ID, WorkspaceID: ws.ID, Title: "Login", Status: protocol.BotItemInProgress, Source: "studio", Studio: &protocol.StudioMission{Room: "engineering", Phase: "building"}})
	if err != nil {
		t.Fatal(err)
	}
	run := studioRun{ctx: t.Context(), s: f.svc, ws: ws, bot: bot, item: item}
	employee, err := run.create("Engineer", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for range 250 {
		if _, err := f.store.AppendTimelineRow(employee.ID, 1, protocol.TimelineItem{Type: protocol.TimelineNotification, Text: "work"}); err != nil {
			t.Fatal(err)
		}
	}
	if report, err := run.turn(employee.ID, "Build the login page."); err != nil || report != "the login page works" {
		t.Fatalf("report = %q, %v", report, err)
	}
}
