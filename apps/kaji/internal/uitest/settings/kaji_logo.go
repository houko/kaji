//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// BrandMark checks Kaji's helm mark replaces the old K tile in the sidebar header, on Home's empty state and as the demo session's provider mark, in both appearances.
func BrandMark(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
			app := fixture.StartShellTestApp(t, state.BootOptions{SkipFirstRun: true, InitialAppearance: appearance})

			app.WaitFor("id:welcome-start-demo", 3*time.Second)
			app.WaitFor("id:sidebar-brand-mark", 3*time.Second)
			app.WaitFor("id:home-brand-mark", 3*time.Second)
			if app.Exists(`text:"K"`) {
				t.Error("the old K letter tile is still shown")
			}
			app.Settle()
			app.Screenshot("kaji-logo/welcome-" + appearance)

			openOnboardingProviders(app)
			app.WaitFor("id:onboarding-providers >> id:provider-icon-demo", 3*time.Second)
			app.Screenshot("kaji-logo/onboarding-providers-" + appearance)
		})
	}
}
