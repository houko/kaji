//go:build !js

package settings

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// startSettingsApp is startTestApp in English as macOS, with the given storage, that also hands back the app state so the test can open a setting as a link would.
func startSettingsApp(t *testing.T, w, h core.Points, storage map[string]string) (*nsgotest.App, *state.AppState) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{App: st}
	}, nsgotest.Size(w, h), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(storage))
	return ui, st
}

// settingItemIDs are the setting ids of the settings-item-<id> rows mounted under v.
func settingItemIDs(v *nsgotest.View) []string {
	var out []string
	if id, ok := strings.CutPrefix(v.Props.TestID, "settings-item-"); ok {
		out = append(out, id)
	}
	for _, c := range v.Children {
		out = append(out, settingItemIDs(c)...)
	}
	return out
}

// SettingsRegroup: Settings groups secondary destinations and keeps common sections visible; Models & permissions holds auto review, the limits, auto-compact and metadata generation; every setting row a section shows is in state.SettingsIndex under that section; an old section id still opens its section; a setting id scrolls its row into view and highlights it for a moment; and a destination saved as Plugins lands on Settings → Plugins.
func SettingsRegroup(t *testing.T) {
	app, st := startSettingsApp(t, 1280, 820, nil)
	app.WaitFor("id:home-surface", 5*time.Second)

	// Common destinations stay visible while the other three groups start folded.
	app.Key("mod+,")
	app.WaitFor("id:screen-settings", 3*time.Second)
	for _, g := range []string{"sessions", "code", "connections"} {
		app.WaitFor("id:settings-group-"+g, 3*time.Second)
	}
	for _, sec := range state.SettingsSections {
		visible := sec.Group == "" || sec.Group == state.SettingsGroupGeneral
		if app.Exists("id:settings-nav-"+sec.ID) != visible {
			t.Errorf("unexpected initial visibility for %s", sec.ID)
		}
	}
	if app.Exists("id:nav-plugins") {
		t.Fatal("the sidebar still has a Plugins destination")
	}
	app.Settle()
	app.Screenshot("settings/after-general")

	// Every setting row of every section is indexed under the section that shows it.
	for _, sec := range state.SettingsSections {
		fixture.SelectSettingsSection(app, sec.ID)
		if sec.ID == state.SettingsGeneral {
			app.Press("id:settings-automation")
			app.Press("id:settings-control")
		}
		page := app.FindMounted("id:settings-page-" + sec.ID)
		for _, id := range settingItemIDs(page) {
			e, ok := state.SettingByID(id)
			if !ok {
				t.Errorf("section %s shows setting %q, which SettingsIndex lacks", sec.ID, id)
				continue
			}
			if e.Section != sec.ID {
				t.Errorf("section %s shows setting %q, which SettingsIndex puts in %s", sec.ID, id, e.Section)
			}
		}
	}

	// 2. Models & permissions holds what Providers used to: auto review, the limits, auto-compact and metadata generation.
	fixture.SelectSettingsSection(app, "models")
	app.WaitFor("id:settings-page-models >> id:settings-auto-review", 3*time.Second)
	app.WaitFor("id:settings-page-models >> text:Reviewer model", 3*time.Second)
	app.WaitFor("id:settings-page-models >> id:settings-limits", 3*time.Second)
	app.Settle()
	app.Screenshot("settings/after-sessions-models")
	app.ScrollIntoView("id:settings-metadata-instructions")
	scrolled := func(page string) core.Points {
		t.Helper()
		for v := app.FindMounted("id:settings-page-" + page).Parent; v != nil; v = v.Parent {
			if v.Kind == nsgotest.KindScroll {
				return v.Offset.Y
			}
		}
		t.Fatalf("the page %s does not scroll", page)
		return 0
	}
	if scrolled("models") == 0 {
		t.Fatal("the page did not scroll")
	}
	fixture.SelectSettingsSection(app, "providers")
	app.WaitFor("id:settings-page-providers", 3*time.Second)
	app.Settle()
	if at := scrolled("providers"); at != 0 {
		t.Fatalf("another page opens %v down, where the one before was", at)
	}
	for _, moved := range []string{"settings-auto-review", "settings-limits", "settings-metadata-generation", "settings-auto-compact-switch"} {
		if len(app.QueryMounted("id:"+moved)) > 0 {
			t.Fatalf("Providers still shows %s", moved)
		}
	}

	// 3. An old section id still opens its section.
	app.Press("id:settings-nav-general")
	app.Post(func() { st.OpenSetting("providers") })
	app.WaitFor("id:settings-page-providers", 3*time.Second)
	app.Post(func() { st.OpenSetting("hosts") })
	app.WaitFor("id:settings-page-hosts", 3*time.Second)

	// 4. A setting id opens its section, scrolls its row into view and highlights it, which fades after a second.
	app.Post(func() { st.OpenSetting("auto-review.model") })
	app.WaitFor("id:settings-page-models >> id:settings-item-auto-review.model", 3*time.Second)
	if !app.Exists("id:settings-item-auto-review.model >> id:settings-highlight") {
		t.Fatal("the opened setting is not highlighted")
	}
	app.Settle()
	app.Screenshot("settings/after-open-setting")
	app.Advance(1500 * time.Millisecond)
	if app.Exists("id:settings-highlight") {
		t.Fatal("the highlight did not fade")
	}
	// A moved setting opens where it lives now: keep-awake left General for Daemon.
	app.Post(func() { st.OpenSetting("daemon.keep-awake") })
	app.WaitFor("id:settings-page-daemon >> id:settings-item-daemon.keep-awake", 3*time.Second)
	// One far down its page is scrolled to there, although the page starts at its top.
	app.Post(func() { st.OpenSetting("metadata.recaps") })
	app.WaitFor("id:settings-page-models >> id:settings-item-metadata.recaps", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return scrolled("models") > 0 })

	// Plugins is a section of Settings, with the install row, the global switch and the plugin lists.
	app.Press("id:settings-nav-plugins")
	app.WaitFor("id:settings-page-plugins >> id:settings-plugins", 3*time.Second)
	app.WaitFor("id:plugin-global-switch", 3*time.Second)
	app.WaitFor("id:plugins-builtin", 5*time.Second)
	app.Settle()
	app.Screenshot("settings/after-plugins")
}

// settingsScrollOffset is how far the Settings page that holds the setting row with the id is scrolled.
func settingsScrollOffset(app *nsgotest.App, id string) float64 {
	for v := app.FindMounted("id:settings-item-" + id); v != nil; v = v.Parent {
		if v.Kind == nsgotest.KindScroll {
			return float64(v.Offset.Y)
		}
	}
	return 0
}

// SettingsRegroupOpenSettingScrolls: in a window too short for the page, a setting id scrolls the page down to its row, whether its section shows already or opens with it.
func SettingsRegroupOpenSettingScrolls(t *testing.T) {
	app, st := startSettingsApp(t, 1280, 560, nil)
	app.WaitFor("id:home-surface", 5*time.Second)
	fixture.OpenSettingsSection(app, "models")
	app.WaitFor("id:settings-item-auto-review.model", 3*time.Second)
	if got := settingsScrollOffset(app, "metadata.instructions"); got != 0 {
		t.Fatalf("Models & permissions opened scrolled by %v", got)
	}
	app.Post(func() { st.OpenSetting("metadata.instructions") })
	app.WaitUntil(3*time.Second, func() bool { return settingsScrollOffset(app, "metadata.instructions") > 300 })
	if !app.Exists("id:settings-item-metadata.instructions >> id:settings-highlight") {
		t.Fatal("the scrolled-to setting is not highlighted")
	}

	// From another section, as a link from the palette opens it: the section's page mounts and then scrolls to the row.
	app.Press("id:settings-nav-about")
	// About fits the window, so its page is at the top; under -target macos the page Models & permissions left scrolled comes back to within a fraction of a point of it (0.003), not exactly 0 as headless.
	app.WaitUntil(3*time.Second, func() bool { return settingsScrollOffset(app, "about.version") < 0.5 })
	app.Post(func() { st.OpenSetting("daemon.diagnostics") })
	app.WaitFor("id:settings-page-daemon >> id:settings-item-daemon.diagnostics", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return settingsScrollOffset(app, "daemon.diagnostics") > 0 })
}

// SettingsRegroupSavedPlugins: a destination saved as the former Plugins screen lands on Settings → Plugins.
func SettingsRegroupSavedPlugins(t *testing.T) {
	app, _ := startSettingsApp(t, 1280, 820, map[string]string{
		"kaji.activeNav": `{"version":0,"value":"plugins"}`,
	})
	app.WaitFor("id:screen-settings >> id:settings-page-plugins", 5*time.Second)
	app.WaitFor("id:plugin-global-switch", 3*time.Second)
}

// SettingsRegroupOpenTunnelsAndIntegrations: a setting id of Tunnels & Hub or of Integrations opens its section, scrolls its row into view and highlights it, as one from Settings search or the palette does.
func SettingsRegroupOpenTunnelsAndIntegrations(t *testing.T) {
	app, st := startSettingsApp(t, 1280, 560, nil)
	app.WaitFor("id:home-surface", 5*time.Second)
	fixture.OpenSettingsSection(app, "general")
	for _, id := range []string{"tunnels.cloudflared", "tunnels.tailscale", "hub.add-host", "hub.directory-sync", "push.register-device", "integrations.github-issues", "integrations.linear", "integrations.jira", "integrations.cloudflare"} {
		e, ok := state.SettingByID(id)
		if !ok {
			t.Fatalf("SettingsIndex lacks %q", id)
		}
		app.Post(func() { st.OpenSetting(id) })
		app.WaitFor("id:settings-page-"+e.Section+" >> id:settings-item-"+id, 5*time.Second)
		app.WaitFor("id:settings-item-"+id+" >> id:settings-highlight", 3*time.Second)
	}
	// The last rows of Tunnels & Hub sit below a short window, so opening one scrolls the page down to it.
	app.Post(func() { st.OpenSetting("push.register-device") })
	app.WaitUntil(3*time.Second, func() bool { return settingsScrollOffset(app, "push.register-device") > 0 })

	// The palette's settings search finds them under their section, and Enter opens the row.
	fixture.OpenPalette(app, ",cloudflare")
	app.WaitFor("id:command-center-palette >> role:option >> text:cloudflared", 3*time.Second)
	app.WaitFor("id:command-center-palette >> text:Connections › Tunnels & Hub >> nth=0", 3*time.Second)
	fixture.ClosePalette(app)
	fixture.OpenPalette(app, ",jira")
	app.WaitFor("id:command-center-palette >> role:option >> text:Jira", 3*time.Second)
	app.WaitFor("id:command-center-palette >> text:Code › Integrations >> nth=0", 3*time.Second)
	app.Key("enter")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	app.WaitFor("id:settings-page-integrations >> id:settings-item-integrations.jira", 3*time.Second)
}

func SettingsPhoneGroups(t *testing.T) {
	app, _, _ := fixture.AcceptI18nApp(t, "zh-Hans", 390, 844, core.IdiomPhone)
	app.WaitFor("id:control-room-surface", 5*time.Second)
	fixture.PressMobileTab(app, "tab-settings")
	app.WaitFor("id:more-list", 3*time.Second)
	app.Settle()
	app.Screenshot("settings/phone-list")
	app.Press("id:settings-nav-general")
	app.WaitFor("id:settings-page-general", 3*time.Second)
	app.Settle()
	app.Screenshot("settings/phone-general")
}

func SettingsDisclosure(t *testing.T) {
	app, st := startSettingsApp(t, 1280, 820, nil)
	app.WaitFor("id:home-surface", 5*time.Second)
	app.Key("mod+,")
	app.WaitFor("id:settings-page-general", 3*time.Second)
	for _, id := range []string{"settings-nav-models", "settings-nav-secrets", "settings-nav-hosts", "settings-browser-tools-switch", "settings-terminal-hooks-switch"} {
		if app.Exists("id:" + id) {
			t.Errorf("%s is visible before expansion", id)
		}
	}
	app.Press("id:settings-group-sessions")
	app.WaitFor("id:settings-nav-models", 3*time.Second)
	app.Press("id:settings-group-code")
	app.WaitForGone("id:settings-nav-models", 3*time.Second)
	app.WaitFor("id:settings-nav-secrets", 3*time.Second)
	app.Press("id:settings-group-code")
	app.WaitForGone("id:settings-nav-secrets", 3*time.Second)
	app.Post(func() { st.OpenSetting("auto-review.model") })
	app.WaitFor("id:settings-nav-models", 3*time.Second)
	for _, id := range []string{"general.session-computer-use", "general.review-auto-send"} {
		app.Post(func() { st.OpenSetting(id) })
		sel := "id:settings-item-" + id
		app.WaitFor(sel, 3*time.Second)
		if !app.Exists(sel + " >> id:settings-highlight") {
			t.Fatalf("%s not highlighted", id)
		}
		app.Advance(1500 * time.Millisecond)
		if app.Exists("id:settings-highlight") {
			t.Fatalf("%s still highlighted", id)
		}
	}
	app.Press("id:settings-automation")
	app.WaitForGone("id:settings-terminal-hooks-switch", 3*time.Second)

	// The palette opens a setting of a folded group: the group unfolds, and the rim lies over the row once it is in place without keeping the pointer from the switch, whose row looks the same on and off.
	fixture.OpenPalette(app, ",usage limits")
	const option = "id:command-center-palette >> role:option >> text:Continue after usage limits reset"
	app.WaitFor(option, 3*time.Second)
	app.Press(option)
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	const row = "id:settings-item-general.usage-limit-auto-resume"
	app.WaitFor(row+" >> id:settings-highlight", 3*time.Second)
	app.Settle()
	if rim, item := app.Find("id:settings-highlight").WindowFrame(), app.Find(row).WindowFrame(); rim != item {
		t.Fatalf("the rim lies at %v, its row at %v", rim, item)
	}
	app.Screenshot("settings/opened-in-folded-group")
	was := fixture.ReadState(app, func() bool { return st.DaemonConfig.GetUntracked().UsageLimitAutoResume })
	app.Press("id:settings-usage-limit-auto-resume-switch")
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.DaemonConfig.GetUntracked().UsageLimitAutoResume != was })
	app.Advance(1500 * time.Millisecond)
	app.WaitForGone("id:settings-highlight", 3*time.Second)
	app.Settle()
	app.Screenshot("settings/switch-on")
}

// LocalUpdate offers a build from source to an app that runs its own daemon, which is a kaji-cli process.
func LocalUpdate(t *testing.T) {
	home, cli := t.TempDir(), filepath.Join(t.TempDir(), "kaji-cli")
	if out, err := exec.Command("go", "build", "-o", cli, "github.com/yldm-ai/kaji/apps/cli").CombinedOutput(); err != nil {
		t.Fatalf("build kaji-cli: %v\n%s", err, out)
	}
	t.Setenv("KAJI_CLI_PATH", cli)
	// The app stops its daemon as it closes; this is for a test that ends before that.
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{AutoStartLocal: true, LocalHomeDir: home, LocalListenAddr: "127.0.0.1:0", SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	app.WaitFor("id:home-surface", 10*time.Second)
	app.Post(func() { st.OpenSetting(state.SettingsAbout) })
	app.WaitFor("id:settings-item-about.version", 6*time.Second)
	app.Settle()
	app.WaitFor("id:local-update-source", 6*time.Second)
	app.WaitUntil(30*time.Second, func() bool { return app.Enabled("id:local-update-source") })
	app.Settle()
	app.Screenshot("local-update/after")
	fixture.OpenPalette(app, ",rollback")
	app.WaitFor("id:command-center-palette >> role:option >> text:Local update", 5*time.Second)
	fixture.ClosePalette(app)
	app.Post(func() { st.OpenSetting("about.local-update") })
	app.WaitFor("id:settings-item-about.local-update", 6*time.Second)
}
