//go:build !js

package settings

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-cloudflare/cftest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

func startCloudflareApp(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState) {
	t.Helper()
	d := fixture.StartTestDaemon(t)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		root := shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true, CloudflareHTTP: cftest.Demo().Session().HTTPClient()})
		st = root.(shell.Root).App
		return root
	}, append([]nsgotest.Option{fixture.EnglishStorage(nil)}, opts...)...)
	return app, st
}

// signInToCloudflare types a token Cloudflare refuses, then one it takes, and waits for the console.
func signInToCloudflare(t *testing.T, app *nsgotest.App, shot string) {
	t.Helper()
	app.WaitFor("id:cloudflare-page >> id:cloudflare-token", 5*time.Second)
	if app.Enabled("id:cloudflare-connect") {
		t.Fatal("an empty token can be sent")
	}
	app.Settle()
	app.Screenshot("cloudflare/" + shot + "-sign-in")
	app.Press("id:cloudflare-create-token")
	if n := len(app.OpenedURLs); n != 1 || !strings.HasPrefix(app.OpenedURLs[0], "https://dash.cloudflare.com/profile/api-tokens?") {
		t.Fatalf("the token form opened %q", app.OpenedURLs)
	}
	app.Type("id:cloudflare-token", "wrong")
	app.Press("id:cloudflare-connect")
	app.WaitFor("id:cloudflare-problem", 5*time.Second)
	app.WaitFor("text:Cloudflare does not accept this token.", time.Second)
	app.Clear("id:cloudflare-token")
	app.Type("id:cloudflare-token", cftest.Token)
	app.Press("id:cloudflare-connect")
	app.WaitFor("id:cloudflare-console >> id:services", 5*time.Second)
	app.Settle()
	app.Screenshot("cloudflare/" + shot + "-console")
}

// Cloudflare opens the console from the places that offer it on a desktop, signs in and out, and leaves the page by its pages, its button and another destination.
func Cloudflare(t *testing.T) {
	app, st := startCloudflareApp(t, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, TitleBar: core.Edges{Top: 28, Left: 72}}), nsgotest.Size(1280, 820))
	app.WaitFor("id:home-surface", 5*time.Second)
	fixture.OpenFromMore(app, "nav-more-cloudflare")
	app.WaitFor("id:cloudflare-page >> id:cloudflare-token", 5*time.Second)
	// The field shows after the keychain has answered, and a token can be pasted at once.
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:cloudflare-token").Focused })
	signInToCloudflare(t, app, "desktop")

	// A native test window has the system's title bar, which covers nothing.
	var bar core.Points
	app.Post(func() { bar = core.Untracked(st.Scope, func() core.Points { return desktop.TitleBar(st.Scope).Top }) })
	app.Settle()
	if y := app.Find("id:cloudflare-close").WindowFrame().Origin.Y; y < bar || y > bar+44 {
		t.Fatalf("the way out is at %v, not right below the window's own controls", y)
	}

	// A window that becomes narrow keeps the page, whatever destination the layout under it moves to.
	app.Resize(520, 820)
	app.Settle()
	if !app.Exists("id:cloudflare-console") {
		t.Fatal("resizing the window closed the page")
	}
	app.Resize(1280, 820)
	app.Settle()

	app.Press("id:cloudflare-close")
	app.WaitForGone("id:cloudflare-page", 3*time.Second)

	// What the keychain did not do can be read and put away.
	app.Post(func() { st.Cloudflare.Login.Notice.Set("The keychain is locked") })
	fixture.RunPaletteCommand(app, "Cloudflare")
	app.WaitFor("id:cloudflare-notice >> text:The keychain is locked", 5*time.Second)
	app.Press("id:cloudflare-notice-close")
	app.WaitForGone("id:cloudflare-notice", 3*time.Second)
	app.WaitFor("id:cloudflare-console >> id:services", 5*time.Second)
	app.Back()
	app.WaitForGone("id:cloudflare-page", 3*time.Second)

	app.Post(func() { st.OpenSetting("integrations.cloudflare") })
	app.WaitFor("id:settings-item-integrations.cloudflare >> id:settings-cloudflare", 5*time.Second)
	app.Settle()
	app.Screenshot("cloudflare/desktop-settings")
	app.Press("id:settings-cloudflare")
	app.WaitFor("id:cloudflare-console >> id:services", 5*time.Second)
	app.Press("id:cloudflare-sign-out")
	app.WaitFor("id:cloudflare-token", 5*time.Second)
	// The destination under the page is the one the menu asks for.
	app.ChooseMenu("Kaji", "Settings")
	app.WaitForGone("id:cloudflare-page", 3*time.Second)
	app.WaitFor("id:settings-cloudflare", 3*time.Second)
}

// CloudflareLeaving opens other places from outside the page, which shows over each of them, and changes the place under it as a daemon does.
func CloudflareLeaving(t *testing.T) {
	app, st := startCloudflareApp(t, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, TitleBar: core.Edges{Top: 28, Left: 72}}), nsgotest.Size(1280, 820))
	app.WaitFor("id:home-surface", 5*time.Second)
	open := func() {
		t.Helper()
		app.Post(st.Cloudflare.Show)
		app.WaitFor("id:cloudflare-token", 5*time.Second)
		app.Settle()
	}
	open()
	app.Type("id:cloudflare-token", "typed")
	typed := func(after string) {
		t.Helper()
		app.Settle()
		if !app.Enabled("id:cloudflare-connect") {
			t.Fatalf("the page lost what was typed after %s", after)
		}
	}
	app.ChooseMenu("View", "Command Center")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.ChooseMenu("View", "Command Center")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	typed("the command center")
	app.Post(func() { st.ActiveNav.Set(state.NavWorkspace) })
	typed("a change of the destination")
	app.Post(func() { st.ActiveNav.Set(state.NavHome) })
	typed("a change of the destination")

	for _, leave := range []struct {
		name string
		do   func()
	}{
		{"New workspace while Home shows", func() { app.ChooseMenu("File", "New workspace") }},
		{"a command of the palette", func() {
			app.ChooseMenu("View", "Command Center")
			app.WaitFor("id:command-center-palette", 3*time.Second)
			app.Type("id:command-center-palette >> role:textbox", "Fleet")
			app.WaitFor("id:command-center-palette >> role:option >> text:Fleet", 3*time.Second)
			app.Press("id:command-center-palette >> role:option >> text:Fleet")
		}},
		{"a link", func() { app.OpenLinks("kaji://new?prompt=x") }},
	} {
		app.Post(func() { st.ActiveNav.Set(state.NavHome) })
		open()
		leave.do()
		app.Settle()
		if app.Exists("id:cloudflare-page") {
			t.Fatalf("%s stays under the page", leave.name)
		}
	}
}

// CloudflarePhone does the same on a phone, where back goes through the console's pages first.
func CloudflarePhone(t *testing.T) {
	app, _ := startCloudflareApp(t, nsgotest.Environment(core.Environment{OS: core.OSIOS, Simulated: true, Idiom: core.IdiomPhone, SafeArea: core.Edges{Top: 47, Bottom: 34}}), nsgotest.Size(390, 844))
	app.WaitFor("id:tab-bar", 5*time.Second)
	fixture.PressMobileTab(app, "tab-settings")
	app.ScrollIntoView("id:more-cloudflare")
	app.Press("id:more-cloudflare")
	signInToCloudflare(t, app, "phone")
	back := app.Find("id:cloudflare-page >> id:btn-mobile-back").WindowFrame()
	if back.Origin.Y < 47 {
		t.Fatalf("the header starts at %v, under the status bar", back.Origin.Y)
	}
	if top := app.Find("id:cloudflare-page >> id:account").WindowFrame().Origin.Y; top > 47+56+20 {
		t.Fatalf("the console starts at %v, clear of the status bar twice", top)
	}

	app.Press("id:service-zones")
	app.WaitFor("id:cloudflare-page >> id:leave", 5*time.Second)
	app.Settle()
	app.Screenshot("cloudflare/phone-service")
	app.Back()
	app.WaitFor("id:cloudflare-page >> id:services", 5*time.Second)
	app.Back()
	app.WaitForGone("id:cloudflare-page", 3*time.Second)
	app.WaitFor("id:more-list", 3*time.Second)

	app.Press("id:more-cloudflare")
	app.WaitFor("id:cloudflare-console >> id:services", 5*time.Second)
	app.Press("id:cloudflare-sign-out")
	app.WaitFor("id:cloudflare-token", 5*time.Second)
	app.Press("id:cloudflare-page >> id:btn-mobile-back")
	app.WaitForGone("id:cloudflare-page", 3*time.Second)
}
