//go:build !js

package settings

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SettingsStudioReadOnly: a device paired without daemon.manage is not asked to set up a host's company, even one that never saved it. Settings → Studio shows that host's company with every control disabled under a note that says why; clicking a control opens no menu and saves nothing; and a company the owner saves still shows there, read-only.
func SettingsStudioReadOnly(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppAs(t, d, fixture.StudioReaderPermissions)
	// d never saved a company, so an owner switching to it gets the company step here (CompanyOnNewHost).
	app.Advance(time.Second)
	if app.Exists("id:onboarding-dialog") || app.Exists("id:onboarding-company") {
		t.Fatal("a device that may not manage the host was asked to set up its company")
	}

	fixture.OpenSettingsSection(app, state.SettingsStudio)
	app.WaitFor("id:settings-studio >> text:Only a device allowed to manage this host can change its company.", 5*time.Second)
	selects := []string{"kind", "floors", "specialists", "language", "seats", "turn-minutes", "check-minutes", "repairs", "swarm-members", "swarm-parallel", "practice-hour"}
	locked := func() {
		t.Helper()
		for _, id := range selects {
			if app.Enabled("id:settings-studio-" + id) {
				t.Fatalf("settings-studio-%s takes input on a device that may not manage the host", id)
			}
		}
		for i := range protocol.StudioCycle {
			if app.Enabled(fmt.Sprintf("id:settings-studio-lead-%d", i)) {
				t.Fatalf("stage head %d can be renamed on a device that may not manage the host", i)
			}
		}
	}
	locked()
	app.Settle()
	app.Screenshot("settings/studio-read-only")

	// A click reaches each control the way a user's does, and none of them opens its choices or saves.
	click := func(selector string) {
		t.Helper()
		app.MouseDown(selector, core.MouseButtonLeft)
		app.MouseUp(selector, core.MouseButtonLeft)
		app.Settle()
	}
	click("id:settings-studio-kind")
	click("id:settings-studio-floors")
	click("id:settings-studio-lead-0")
	app.Key("enter")
	app.Settle()
	for _, option := range []string{"id:settings-studio-kind-" + protocol.StudioKindSoftware, "id:settings-studio-floors-2"} {
		if app.Exists(option) {
			t.Fatalf("a disabled control opened its choices: %s", option)
		}
	}
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 0 || p.Kind != protocol.StudioKindGame || p.Floors != protocol.StudioFloors {
		t.Fatalf("a device that may not manage the host changed its company: %+v", p)
	}
	if app.Exists("id:settings-studio-error") {
		t.Fatal("a read-only page tried to save")
	}

	// The device still hears the host's company change and shows it without being offered to edit it.
	p := protocol.DefaultStudioProfile()
	p.Kind, p.Floors = protocol.StudioKindAgency, 2
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := fixture.DialTestDaemon(t, d).SetStudioProfile(ctx, p); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:settings-item-studio.kind >> text:Design agency", 5*time.Second)
	app.WaitFor("id:settings-item-studio.specialists >> text:80 people", 3*time.Second)
	app.WaitFor("id:settings-studio >> text:Only a device allowed to manage this host can change its company.", 3*time.Second)
	locked()
	if app.Exists("id:onboarding-dialog") {
		t.Fatal("the owner's company change opened a setup sheet on a read-only device")
	}
}

// FirstRunReadOnlyDevice: a fresh tablet that pairs with a host as a device without daemon.manage gets the first-run wizard without the company step, though the host never saved a company, and finishing the wizard leaves the host's company unsaved.
func FirstRunReadOnlyDevice(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("requires the simulated tablet idiom with no preconfigured host")
	}
	d := fixture.StartTestDaemon(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{})
	}, nsgotest.Idiom(core.IdiomTablet), nsgotest.Size(390, 844), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:campus-add-host", 5*time.Second)
	app.Press("id:campus-add-host")
	fixture.PairLimitedDevice(t, app, d, "Viewer tablet", fixture.StudioReaderPermissions)
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 10*time.Second)
	// An owner's wizard on this host has six steps with the company second (FirstRunCompany).
	app.WaitFor("text:Step 1 of 5", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 3*time.Second)
	if app.Exists("id:onboarding-company") {
		t.Fatal("a device that may not manage the host was asked to set up its company")
	}
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-providers", 3*time.Second)
	if app.Exists("id:onboarding-open-providers") {
		t.Fatal("a viewer can open provider administration")
	}
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-projects", 3*time.Second)
	if app.Exists("id:onboarding-add-project") || app.Exists("id:project-suggestions") {
		t.Fatal("a viewer was offered project creation")
	}
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-summary", 3*time.Second)
	if app.Exists("id:onboarding-pair") || app.Exists("id:onboarding-run-demo") || app.Exists("id:onboarding-run-task") {
		t.Fatal("a viewer was offered a pairing code or a task launch")
	}
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 0 {
		t.Fatalf("the wizard saved a company for a read-only device: %+v", p)
	}
}
