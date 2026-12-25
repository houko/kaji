//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// openOnboardingProviders opens onboarding from the command center and moves to its provider check.
func openOnboardingProviders(app *nsgotest.App) {
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "onboarding")
	app.Key("enter")
	app.WaitFor("id:onboarding-dialog", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-providers", 3*time.Second)
	app.WaitFor("id:onboarding-providers >> id:provider-icon-claude", 5*time.Second)
	app.Settle()
}

// assertProviderIcons checks every listed provider row inside scope carries its brand mark.
func assertProviderIcons(t *testing.T, app *nsgotest.App, scope string) {
	t.Helper()
	for _, id := range []string{"claude", "codex", "opencode", "cursor", "kimi", "pi", "omp", "gemini", "kaji", "demo"} {
		app.WaitFor(scope+" >> id:provider-icon-"+id, 3*time.Second)
	}
}

func ProviderLogos(t *testing.T) {
	// Keep the host's own provider settings out of the screenshots.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	app := fixture.StartShellTestApp(t, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Press("id:composer-config")
	app.WaitFor("id:composer-provider-claude", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-logos/composer-provider-light")
	app.Key("escape")
	app.WaitForGone("id:composer-provider-claude", 2*time.Second)

	// A fresh session shows the chat's empty state behind the dialog.
	fixture.NewSessionDraft(app)
	app.WaitFor("text:Start a conversation", 5*time.Second)

	openOnboardingProviders(app)
	assertProviderIcons(t, app, "id:onboarding-providers")
	app.Screenshot("provider-logos/onboarding-providers-light")
	app.Press("id:onboarding-skip")
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "providers")
	app.WaitFor("id:provider-row-claude", 3*time.Second)
	assertProviderIcons(t, app, "id:screen-settings")
	app.Settle()
	app.Screenshot("provider-logos/settings-providers-light")
}

func ProviderLogosDark(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	app := fixture.StartShellTestApp(t, state.BootOptions{SkipFirstRun: true, InitialAppearance: "dark"})

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	openOnboardingProviders(app)
	app.Screenshot("provider-logos/onboarding-providers-dark")
	app.Press("id:onboarding-skip")
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "providers")
	app.WaitFor("id:provider-row-claude", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-logos/settings-providers-dark")
}
