//go:build !js

package settings

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SettingsStudio: Settings → Studio edits the host's company. Each change saves the whole profile to the daemon at once; a smaller room takes the default team size down with it; a stage head is renamed when its field is submitted; and a change the daemon refuses, such as closing a floor someone works on, shows the daemon's reason in place and leaves the saved company as it was.
func SettingsStudio(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := fixture.DialTestDaemon(t, d).Employ(ctx, protocol.StudioEmployee{Level: 2, Room: "engineering", Name: "Kai", Skill: "Release testing", Seat: 1}); err != nil {
		t.Fatal(err)
	}
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	app.WaitFor("id:home-surface", 8*time.Second)
	fixture.OpenSettingsSection(app, state.SettingsStudio)
	app.WaitFor("id:settings-page-studio >> id:settings-studio", 3*time.Second)
	for _, id := range []string{"kind", "floors", "specialists", "language", "seats", "turn-minutes", "check-minutes", "repairs", "swarm-members", "swarm-parallel", "practice-hour", "leads"} {
		app.WaitFor("id:settings-item-studio."+id, 3*time.Second)
	}
	app.WaitFor("id:settings-item-studio.specialists >> text:200 people", 3*time.Second)
	company := func(want func(protocol.StudioProfile) bool) protocol.StudioProfile {
		t.Helper()
		var p protocol.StudioProfile
		app.WaitUntil(5*time.Second, func() bool {
			p, _ = fixture.StudioCompany(t, d)
			return want(p)
		})
		return p
	}
	pick := func(field string, option string) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:settings-studio-" + field) })
		app.Press("id:settings-studio-" + field)
		app.Press("id:settings-studio-" + field + "-" + option)
	}

	pick("kind", protocol.StudioKindSoftware)
	p := company(func(p protocol.StudioProfile) bool { return p.Kind == protocol.StudioKindSoftware })
	if p.Revision != 1 || p.Floors != protocol.StudioFloors || len(p.Leads) != len(protocol.StudioCycle) {
		t.Fatalf("the company type saved %+v", p)
	}
	app.WaitFor("id:settings-item-studio.kind >> text:Software company", 3*time.Second)

	pick("seats", "3")
	company(func(p protocol.StudioProfile) bool { return p.Seats == 3 })
	pick("specialists", "1")
	p = company(func(p protocol.StudioProfile) bool { return p.Hires == 1 })
	if p.Seats != 1 {
		t.Fatalf("fewer specialists kept a larger default team: %+v", p)
	}
	app.WaitFor("id:settings-item-studio.specialists >> text:100 people", 3*time.Second)

	pick("turn-minutes", "45")
	pick("language", "ja")
	pick("practice-hour", "7")
	p = company(func(p protocol.StudioProfile) bool { return p.PracticeHour == 7 })
	if p.TurnMinutes != 45 || p.Language != "ja" {
		t.Fatalf("the defaults saved %+v", p)
	}

	app.Clear("id:settings-studio-lead-2")
	app.Type("id:settings-studio-lead-2", "Hana")
	app.Key("enter")
	p = company(func(p protocol.StudioProfile) bool { return p.Lead(2) == "Hana" })
	if !slices.Equal(p.Leads[:2], protocol.DefaultStudioLeads[:2]) {
		t.Fatalf("renaming one head changed the others: %v", p.Leads)
	}
	app.Settle()
	app.Screenshot("settings/studio")

	// Kai works on 3F, so the daemon refuses a two-floor company and the page says why.
	pick("floors", "2")
	app.WaitFor("id:settings-studio-error >> text:/Kai works on 3F/", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Floors != protocol.StudioFloors {
		t.Fatalf("a refused change saved %+v", p)
	}
	pick("floors", "3")
	company(func(p protocol.StudioProfile) bool { return p.Floors == 3 })
	app.WaitForGone("id:settings-studio-error", 3*time.Second)
}

// SettingsStudioFollowsHost: a company another client saves shows in Settings → Studio without reopening it.
func SettingsStudioFollowsHost(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(1280, 820))
	app.WaitFor("id:home-surface", 8*time.Second)
	fixture.OpenSettingsSection(app, state.SettingsStudio)
	app.WaitFor("id:settings-item-studio.floors", 3*time.Second)
	p := protocol.DefaultStudioProfile()
	p.Kind, p.Floors = protocol.StudioKindAgency, 2
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := fixture.DialTestDaemon(t, d).SetStudioProfile(ctx, p); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:settings-item-studio.kind >> text:Design agency", 5*time.Second)
	app.WaitFor("id:settings-item-studio.specialists >> text:80 people", 3*time.Second)
}
