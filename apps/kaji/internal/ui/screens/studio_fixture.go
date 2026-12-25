//go:build kajistudiofixture

package screens

import (
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Build with -tags kajistudiofixture to fill every office room for screenshots: each department gets a fake assignment in a different phase and four fake bots rest in the lounge. Release builds never compile this file; studio_nofixture.go passes the real data through instead.
var fixtureItems, fixtureBots = studioFixtureData()

// StudioFixture reports whether this build fills the office with the screenshot fixture.
func StudioFixture() bool { return true }

func withStudioFixture(items []protocol.BotItem) []protocol.BotItem {
	return append(slices.Clone(items), fixtureItems...)
}

func withStudioFixtureBots(bots []protocol.Bot) []protocol.Bot {
	return append(slices.Clone(bots), fixtureBots...)
}

func studioFixtureData() ([]protocol.BotItem, []protocol.Bot) {
	// Dated far ahead so the fixture outranks real assignments in every room.
	at := time.Date(2100, 1, 1, 9, 0, 0, 0, time.UTC)
	type desk struct {
		room, lead string
		status     protocol.BotItemStatus
		phase      string
		active     int // -1 none, 0 lead, 1..3 hire
		hires      []string
	}
	desks := []desk{
		{"product", "Mira", protocol.BotItemInProgress, "planning", 0, []string{"Researcher", "Writer"}},
		{"design", "Luna", protocol.BotItemInProgress, "building", 1, []string{"Illustrator", "UX", "Motion"}},
		{"engineering", "Ken", protocol.BotItemInProgress, "building", 2, []string{"Frontend", "Backend", "QA"}},
		{"launch", "Nova", protocol.BotItemNeedsYou, "review", -1, []string{"Release", "Docs"}},
		{"data", "Iris", protocol.BotItemInProgress, "reviewing", 0, []string{"Analyst", "Modeler"}},
		{"marketing", "Juno", protocol.BotItemWaiting, "building", -1, []string{"Copy", "Social", "Video"}},
		{"support", "Sage", protocol.BotItemInProgress, "building", 3, []string{"Triage", "Billing", "Docs"}},
		{"ops", "Rook", protocol.BotItemNeedsYou, "building", -1, []string{"SRE", "Network"}},
		{"security", "Vale", protocol.BotItemNeedsYou, "stopped", -1, []string{"Audit"}},
		{"meeting", "Orin", protocol.BotItemInProgress, "building", 1, []string{"Product", "Design", "Engineering"}},
	}
	var items []protocol.BotItem
	for i, d := range desks {
		id := "fixture-" + d.room
		it := protocol.BotItem{ID: id, BotID: id + "-lead", SessionID: id + "-session", WorkspaceID: "fixture", Title: "Fixture " + d.room, Status: d.status, CreatedAt: at.Add(time.Duration(i) * time.Minute), UpdatedAt: at,
			Studio: &protocol.StudioMission{Room: d.room, Lead: d.lead, Provider: "demo", Phase: d.phase, Seats: len(d.hires)}}
		if d.phase == "stopped" {
			it.WaitReason = "Workspace unavailable"
		}
		for j, role := range d.hires {
			it.Studio.Hires = append(it.Studio.Hires, protocol.StudioHire{Role: role, Task: role, SessionID: id + "-" + role})
			if d.active == j+1 {
				it.Studio.ActiveID = id + "-" + role
			}
		}
		if d.active == 0 {
			it.Studio.ActiveID = it.SessionID
		}
		items = append(items, it)
	}
	bots := []protocol.Bot{
		{ID: "fixture-rest-1", Name: "Pico", Provider: "demo", Paused: true},
		{ID: "fixture-rest-2", Name: "Tess", Provider: "demo", Paused: true},
		{ID: "fixture-rest-3", Name: "Odo", Provider: "demo", Paused: true},
		{ID: "fixture-rest-4", Name: "Wren", Provider: "demo", Paused: true},
	}
	return items, bots
}
