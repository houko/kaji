//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// startDesktopSettings mounts Settings in a desktop window of the size, open at section.
func startDesktopSettings(t *testing.T, w, h core.Points, section string) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.ActiveNav.Set(state.NavSettings)
		s.SettingsSection.Set(section)
		return core.View{Style: phone.Fill, Children: []core.Node{SettingsScreen(cx, s, false)}}
	}, nsgotest.Size(w, h), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:settings-page-"+section, 3*time.Second)
	return app, s
}

// shownInList reports whether the row of a page lies inside the part of the list that shows.
func shownInList(app *nsgotest.App, id string) bool {
	row, list := app.FindMounted("id:settings-nav-"+id).WindowFrame(), app.Find("id:settings-side-list").WindowFrame()
	return row.Origin.Y >= list.Origin.Y-.5 && row.Origin.Y+row.Size.Height <= list.Origin.Y+list.Size.Height+.5
}

// TestSettingsListOpensAnyPageInOnePress goes through every page from the list, which leaves the page's place alone.
func TestSettingsListOpensAnyPageInOnePress(t *testing.T) {
	app, _ := startDesktopSettings(t, 900, 600, state.SettingsGeneral)
	for _, g := range []state.SettingsGroup{state.SettingsGroupSessions, state.SettingsGroupCode, state.SettingsGroupConnections} {
		if app.Exists("id:settings-group-" + string(g)) {
			t.Fatalf("the list still folds %s away", g)
		}
	}
	for _, sec := range state.SettingsSections {
		if n := len(app.QueryMounted("id:settings-side-list >> id:settings-nav-" + sec.ID)); n != 1 {
			t.Fatalf("%d rows for %s", n, sec.ID)
		}
	}
	place := app.Find("id:sigil-general").WindowFrame().Origin
	for i := range state.SettingsSections {
		// Every other page, so that a press goes to another group most times.
		id := state.SettingsSections[(i*7+3)%len(state.SettingsSections)].ID
		app.ScrollIntoView("id:settings-nav-" + id)
		app.Press("id:settings-nav-" + id)
		app.WaitFor("id:settings-page-"+id, 3*time.Second)
		app.Settle()
		if got := app.FindMounted("id:sigil-" + id).WindowFrame().Origin; got != place {
			t.Errorf("%s starts at %v, General at %v", id, got, place)
		}
	}
}

// TestSettingsKeepThePageAsTheWindowNarrows drags the window past the width of the list and back.
func TestSettingsKeepThePageAsTheWindowNarrows(t *testing.T) {
	app, _ := startDesktopSettings(t, 900, 400, state.SettingsVoice)
	const input = "id:settings-voice-language"
	app.ScrollIntoView(input)
	app.Type(input, "xx")
	typed := app.FindMounted(input).Text
	offset := func() core.Points {
		for v := app.FindMounted(input); v != nil; v = v.Parent {
			if v.Kind == nsgotest.KindScroll {
				return v.Offset.Y
			}
		}
		return 0
	}
	at := offset()
	if at == 0 || typed == "" {
		t.Fatalf("the page is scrolled by %v and holds %q", at, typed)
	}
	for _, w := range []core.Points{700, 900, 759, 760} {
		app.Resize(w, 400)
		app.Settle()
		if list, strip := app.Exists("id:settings-side-list"), app.Exists("id:settings-section-strip"); list != (w >= 760) || strip == list {
			t.Fatalf("at %v the list shows: %v, the strip: %v", w, list, strip)
		}
		if got := app.FindMounted(input).Text; got != typed {
			t.Fatalf("at %v the field holds %q, not %q", w, got, typed)
		}
		if got := offset(); got != at {
			t.Fatalf("at %v the page is scrolled by %v, not %v", w, got, at)
		}
	}
}

// TestSettingsListByKeyboard walks the list with the arrows and opens a page with Return.
func TestSettingsListByKeyboard(t *testing.T) {
	app, _ := startDesktopSettings(t, 900, 400, state.SettingsModels)
	app.Focus("id:settings-nav-models")
	focused := func(id string) {
		t.Helper()
		if !app.FindMounted("id:settings-nav-"+id).Focused || !shownInList(app, id) {
			t.Fatalf("the focus is not on a row of %s that shows", id)
		}
	}
	// Tab enters at the open page.
	focused(state.SettingsModels)
	app.Key("down")
	focused(state.SettingsProfiles)
	if !app.Exists("id:settings-page-models") {
		t.Fatal("an arrow opened a page")
	}
	app.Key("enter")
	app.WaitFor("id:settings-page-profiles", 3*time.Second)
	app.Key("end")
	focused(state.SettingsAbout)
	app.Key("home")
	focused(state.SettingsGeneral)
	for _, sec := range state.SettingsSections {
		focused(sec.ID)
		app.Key("down")
	}
}

// TestSettingsListShowsAPageOpenedElsewhere opens a page as the palette does: its row scrolls into view.
func TestSettingsListShowsAPageOpenedElsewhere(t *testing.T) {
	app, s := startDesktopSettings(t, 900, 400, state.SettingsAbout)
	if !shownInList(app, state.SettingsAbout) {
		t.Fatal("the list opened away from the open page")
	}
	app.Post(func() { s.OpenSetting("general.language") })
	app.WaitFor("id:settings-page-general", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return shownInList(app, state.SettingsGeneral) })
	app.Post(func() { s.OpenSetting("daemon.keep-awake") })
	app.WaitFor("id:settings-page-daemon", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return shownInList(app, state.SettingsDaemon) })
}
