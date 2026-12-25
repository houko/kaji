//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// SettingsSideList: a window at least 760 points wide lists every page of Settings beside the open one, each one press away without moving it. A narrower one shows the strip, and crossing the width keeps the page, its scroll and what is typed. The arrows walk the list and Return opens.
func SettingsSideList(t *testing.T) {
	for _, look := range []string{"light", "dark"} {
		app, st := startSettingsApp(t, 900, 760, nil)
		app.Post(func() { _ = st.AppearancePref.Set(look) })
		app.WaitFor("id:home-surface", 5*time.Second)
		fixture.OpenSettingsSection(app, state.SettingsGeneral)
		app.WaitFor("id:settings-side-list", 3*time.Second)
		for _, sec := range state.SettingsSections {
			if len(app.QueryMounted("id:settings-side-list >> id:settings-nav-"+sec.ID)) != 1 {
				t.Fatalf("the list lacks %s", sec.ID)
			}
		}
		app.Settle()
		place := app.Find("id:sigil-general").WindowFrame().Origin
		app.Screenshot("settings-side-list/" + look + "-wide-general")
		for _, id := range []string{state.SettingsAbout, state.SettingsProviders, state.SettingsDaemon, state.SettingsAppearance} {
			row := "id:settings-nav-" + id
			app.ScrollIntoView(row)
			app.Press(row)
			app.WaitFor("id:settings-page-"+id, 3*time.Second)
			app.Settle()
			if got := app.Find("id:sigil-" + id).WindowFrame().Origin; got != place {
				t.Errorf("%s starts at %v, General at %v", id, got, place)
			}
		}

		// The palette's way in marks the row of the page it opens.
		app.Post(func() { st.OpenSetting("auto-review.model") })
		app.WaitFor("id:settings-page-models >> id:settings-item-auto-review.model", 3*time.Second)
		app.Advance(1500 * time.Millisecond)
		app.Settle()
		app.Screenshot("settings-side-list/" + look + "-wide-models")

		// Tab enters the list at the open page.
		app.Focus("id:settings-nav-models")
		app.WaitUntil(3*time.Second, func() bool { return app.Find("id:settings-nav-models").Focused })
		app.Key("down")
		app.WaitUntil(3*time.Second, func() bool { return app.Find("id:settings-nav-profiles").Focused })
		if !app.Exists("id:settings-page-models") {
			t.Fatal("an arrow opened a page")
		}
		app.Settle()
		app.Screenshot("settings-side-list/" + look + "-wide-keyboard")
		app.Key("enter")
		app.WaitFor("id:settings-page-profiles", 3*time.Second)

		const input = "id:settings-voice-language"
		fixture.SelectSettingsSection(app, state.SettingsVoice)
		app.WaitFor("id:settings-page-voice", 3*time.Second)
		app.ScrollIntoView(input)
		app.Type(input, "xx")
		typed, at := app.Find(input).Text, settingsScrollOffset(app, "voice.language")
		for _, w := range []core.Points{700, 900} {
			app.Resize(w, 760)
			if w < 760 {
				app.WaitFor("id:settings-section-strip", 3*time.Second)
				app.WaitForGone("id:settings-side-list", 3*time.Second)
				app.Settle()
				app.Screenshot("settings-side-list/" + look + "-narrow-voice")
			} else {
				app.WaitFor("id:settings-side-list", 3*time.Second)
			}
			if got := app.FindMounted(input).Text; got != typed {
				t.Fatalf("at %v the field holds %q, not %q", w, got, typed)
			}
			if got := settingsScrollOffset(app, "voice.language"); got != at {
				t.Fatalf("at %v the page is scrolled by %v, not %v", w, got, at)
			}
		}
	}
}
