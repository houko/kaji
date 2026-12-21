//go:build !js

package settings

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// FirstRunLanguage: a fresh install opens the wizard over the campus map without waiting for the tools, in Simplified Chinese until the user picks a language. Each pick switches the wizard at once, and the company step then writes in the language picked, with System following the owner's language.
func FirstRunLanguage(t *testing.T) {
	// The owner's language is English here, set apart from the Simplified Chinese the wizard opens in, so System is seen to follow it; under -target the machine's own language would otherwise decide, which may be Chinese.
	app := fixture.StartShellTestApp(t, state.BootOptions{}, nsgotest.Storage(map[string]string{}), nsgotest.Locale("en"))
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 10*time.Second)
	if app.Exists("id:campus-desk") {
		t.Fatal("a fresh install opened the tools under the wizard")
	}
	app.WaitFor("id:onboarding-dialog >> text:选择语言", 3*time.Second)
	app.Press("id:onboarding-language-en")
	app.WaitFor("id:onboarding-dialog >> text:Choose your language", 3*time.Second)
	app.Press("id:onboarding-language-ja")
	app.WaitFor("id:onboarding-dialog >> text:言語を選ぶ", 3*time.Second)
	app.Settle()
	app.Screenshot("onboarding/language-ja")

	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.WaitFor("id:onboarding-work-language >> text:日本語", 3*time.Second)

	app.Press("id:onboarding-back")
	app.Press("id:onboarding-language-system")
	app.WaitFor("id:onboarding-dialog >> text:Choose your language", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-work-language >> text:Your language", 3*time.Second)
}

// FirstRunCompany: the company step offers the four company types, floors and specialists per room with the headcount they staff, and an optional budget. A budget it cannot use keeps the user on the step and saves nothing; Next saves the company and the typed limits to the host.
func FirstRunCompany(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{})
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.WaitFor("text:Step 2 of 6", 3*time.Second)
	for _, kind := range protocol.StudioKinds {
		app.WaitFor("id:onboarding-kind-"+kind, 3*time.Second)
	}
	app.WaitFor("id:onboarding-headcount >> text:200 people", 3*time.Second)
	app.Press("id:onboarding-kind-software")
	app.Press("id:onboarding-floors-2")
	app.Press("id:onboarding-hires-1")
	app.WaitFor("id:onboarding-headcount >> text:40 people", 3*time.Second)
	app.Settle()
	app.Screenshot("onboarding/company")

	app.Type("id:onboarding-monthly-budget", "1.234")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-company >> text:Invalid budget or team sizes", 3*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 0 {
		t.Fatalf("a refused step saved the company: %+v", p)
	}

	app.Clear("id:onboarding-monthly-budget")
	app.Type("id:onboarding-monthly-budget", "25")
	app.Type("id:onboarding-daily-turns", "100")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 5*time.Second)
	p, limits := fixture.StudioCompany(t, d)
	if p.Revision != 1 || p.Kind != protocol.StudioKindSoftware || p.Floors != 2 || p.Hires != 1 || p.Seats != 1 || p.Language != "en" {
		t.Fatalf("the company step saved %+v", p)
	}
	if limits.MonthlyUSD != 25 || limits.DailyTurns != 100 {
		t.Fatalf("the company step saved limits %+v", limits)
	}

	// Editing our own save uses its new revision, without a false conflict.
	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.Press("id:onboarding-floors-3")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 5*time.Second)
	if p, limits := fixture.StudioCompany(t, d); p.Revision != 2 || p.Floors != 3 || limits.MonthlyUSD != 25 || limits.DailyTurns != 100 {
		t.Fatalf("editing the saved company lost changes: %+v, %+v", p, limits)
	}

	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-company", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:theme-picker", 3*time.Second)
	if p, current := fixture.StudioCompany(t, d); p.Revision != 2 || current.Revision != limits.Revision {
		t.Fatalf("revisiting an unchanged step wrote the company or limits: %+v, %+v", p, current)
	}

	// Back on the saved company, Skip leaves it as it is.
	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.Press("id:onboarding-skip")
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 2 || p.Kind != protocol.StudioKindSoftware {
		t.Fatalf("Skip replaced the saved company: %+v", p)
	}
}

func FirstRunTools(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{})
	app.WaitFor("id:onboarding-languages", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:theme-picker", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-open-providers", 5*time.Second)
	app.Press("id:onboarding-open-providers")
	app.WaitFor("id:onboarding-dialog >> id:provider-row-claude", 5*time.Second)
	app.Press("id:provider-detail-claude")
	app.WaitFor("id:provider-detail-dialog >> id:provider-enabled-switch", 3*time.Second)
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-provider-demo", 5*time.Second)
	app.Press("id:onboarding-provider-demo")
	app.Press("id:onboarding-refresh-providers")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-add-project", 3*time.Second)
	app.Press("id:onboarding-add-project")
	app.WaitFor("id:add-project-dialog", 3*time.Second)
	app.Press("id:add-project-tab-new-folder")
	app.Type("id:add-project-parent", t.TempDir())
	app.Type("id:add-project-name", "FirstProject")
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-dialog", 5*time.Second)
	app.WaitFor("id:onboarding-project >> text:FirstProject", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-summary >> text:FirstProject", 3*time.Second)
	app.WaitFor("id:onboarding-summary >> text:/Demo/", 3*time.Second)
	app.Press("id:onboarding-pair")
	app.WaitFor("id:pair-device-dialog", 3*time.Second)
	app.Press("id:pair-device-close")
	app.WaitForGone("id:pair-device-dialog", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)
	app.WaitFor("id:home-surface >> text:FirstProject", 5*time.Second)
	app.WaitFor("id:home-config-face >> text:/Demo/", 3*time.Second)
}

// FirstRunCompanyOnPhone: the company step fits a phone, where the cards stack, and saves from there too.
func FirstRunCompanyOnPhone(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.Press("id:onboarding-kind-content")
	app.Press("id:onboarding-floors-1")
	app.Press("id:onboarding-hires-2")
	app.WaitFor("id:onboarding-headcount >> text:30 people", 3*time.Second)
	if game, content := app.Find("id:onboarding-kind-game").WindowFrame(), app.Find("id:onboarding-kind-content").WindowFrame(); game.Size.Width > 390 || content.Origin.Y <= game.Origin.Y {
		t.Fatalf("the company cards did not stack on a phone: game %+v, content %+v", game, content)
	}
	app.Settle()
	app.Screenshot("onboarding/company-phone")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Kind != protocol.StudioKindContent || p.Floors != 1 || p.Hires != 2 {
		t.Fatalf("the phone saved %+v", p)
	}
}

// ExistingUserCompany: a client that finished onboarding before, connecting to a host that never set up its company, gets the company step alone ahead of What's New. The host's refusal to close a floor someone works on shows on the step and keeps it open; the saved company never asks again.
func ExistingUserCompany(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := fixture.DialTestDaemon(t, d).Employ(ctx, protocol.StudioEmployee{Level: 4, Room: "engineering", Name: "Kai", Skill: "Release testing", Seat: 1}); err != nil {
		t.Fatal(err)
	}
	storage := map[string]string{
		"kaji.onboardingCompleted": `{"version":0,"value":true}`,
		"kaji.lastSeenRelease":     `{"version":0,"value":"0.0.1"}`,
	}
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{}, fixture.EnglishStorage(storage))
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 5*time.Second)
	app.WaitFor("id:onboarding-dialog >> text:Set up your company", 3*time.Second)
	if app.Exists("id:onboarding-back") || app.Exists("id:changelog-dialog") || app.Exists("text:Step 1 of 1") {
		t.Fatal("the company setup for an existing client is not a single step on its own")
	}
	app.WaitFor("id:onboarding-next >> text:Finish", 3*time.Second)

	app.Press("id:onboarding-floors-2")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-company >> text:/Kai works on 5F/", 5*time.Second)
	if !app.Exists("id:onboarding-dialog") {
		t.Fatal("a refused company closed the wizard")
	}
	app.Settle()
	app.Screenshot("onboarding/existing-refused")

	app.Press("id:onboarding-floors-5")
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-dialog", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 1 || p.Floors != 5 {
		t.Fatalf("the company setup saved %+v", p)
	}
	// The release notes the client has not seen follow once the company is set up.
	app.WaitFor("id:changelog-dialog", 5*time.Second)
}

// SecondClientSkipsCompany: a fresh client on a host another client already set up goes from its language straight to its own appearance.
func SecondClientSkipsCompany(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{})
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 5*time.Second)
	app.WaitFor("text:Step 1 of 5", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 3*time.Second)
	if app.Exists("id:onboarding-company") {
		t.Fatal("a second client was asked to set up a company the host already has")
	}
}

// FirstRunCompanyConflict: a company another client saves while the wizard is open is not overwritten. Next shows the host's refusal and the company it now has, and the next Next saves on top of that company.
func FirstRunCompanyConflict(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{})
	app.WaitFor("id:onboarding-dialog >> id:onboarding-languages", 5*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 3*time.Second)
	app.WaitFor("id:onboarding-headcount >> text:200 people", 3*time.Second)
	other := protocol.DefaultStudioProfile()
	other.Kind, other.Floors = protocol.StudioKindSoftware, 3
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := fixture.DialTestDaemon(t, d).SetStudioProfile(ctx, other); err != nil {
		t.Fatal(err)
	}
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-company >> text:/profile changed/", 5*time.Second)
	app.WaitFor("id:onboarding-headcount >> text:120 people", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 1 || p.Kind != protocol.StudioKindSoftware || p.Floors != 3 {
		t.Fatalf("the wizard overwrote the other client's company: %+v", p)
	}
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-dialog >> id:theme-picker", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 2 || p.Kind != protocol.StudioKindSoftware || p.Floors != 3 {
		t.Fatalf("the retry saved %+v", p)
	}
}

// CompanyOnNewHost: a client whose first host has its company, switching in the same session to a host that never set one up, gets that host's company step alone, and the step saves to the new host only.
func CompanyOnNewHost(t *testing.T) {
	first := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, first)
	fresh := fixture.StartTestDaemon(t)
	storage := map[string]string{
		"kaji.onboardingCompleted": `{"version":0,"value":true}`,
		"kaji.lastSeenRelease":     fmt.Sprintf(`{"version":0,"value":%q}`, changelog.Latest()),
		"kaji.keymapNoticeSeen":    `{"version":0,"value":true}`,
	}
	app := fixture.StartShellTestAppOn(t, first, state.BootOptions{}, fixture.EnglishStorage(storage))
	app.WaitFor("id:home-surface", 8*time.Second)
	app.Advance(time.Second)
	if app.Exists("id:onboarding-dialog") {
		t.Fatal("a host with a company asked for one")
	}
	fixture.OpenFromMore(app, "nav-more-add-host")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-name", "Fresh Server")
	app.Type("id:add-host-url", fresh.WSURL())
	app.Press("id:add-host-submit")
	app.WaitForGone("id:add-host-dialog", 5*time.Second)
	app.WaitFor("id:onboarding-dialog >> id:onboarding-company", 10*time.Second)
	if app.Exists("id:onboarding-back") || app.Exists("id:onboarding-languages") {
		t.Fatal("the new host's setup is not the company step alone")
	}
	app.Press("id:onboarding-kind-content")
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-dialog", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, fresh); p.Revision != 1 || p.Kind != protocol.StudioKindContent {
		t.Fatalf("the new host saved %+v", p)
	}
	if p, _ := fixture.StudioCompany(t, first); p.Revision != 1 || p.Kind != protocol.StudioKindGame {
		t.Fatalf("the first host's company changed: %+v", p)
	}
}
