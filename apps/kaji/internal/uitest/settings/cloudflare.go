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
	app.WaitFor("id:cloudflare-page >> id:token", 5*time.Second)
	if app.Enabled("id:cloudflare-sign-in >> id:connect") {
		t.Fatal("an empty token can be sent")
	}
	app.Settle()
	app.Screenshot("cloudflare/" + shot + "-sign-in")
	app.Press("id:cloudflare-sign-in >> text:Create a token")
	if n := len(app.OpenedURLs); n != 1 || !strings.HasPrefix(app.OpenedURLs[0], "https://dash.cloudflare.com/profile/api-tokens?") || !strings.Contains(app.OpenedURLs[0], "name=Kaji") {
		t.Fatalf("the token form opened %q", app.OpenedURLs)
	}
	app.Type("id:cloudflare-sign-in >> id:token", "wrong")
	app.Press("id:cloudflare-sign-in >> id:connect")
	app.WaitFor("id:cloudflare-sign-in >> id:problem", 5*time.Second)
	app.Clear("id:cloudflare-sign-in >> id:token")
	app.Type("id:cloudflare-sign-in >> id:token", cftest.Token)
	app.Press("id:cloudflare-sign-in >> id:connect")
	app.WaitFor("id:cloudflare-console >> id:services", 5*time.Second)
	app.Settle()
	app.Screenshot("cloudflare/" + shot + "-console")
}

// Cloudflare opens the console from the places that offer it on a desktop, signs in and out, and leaves the page by its pages, its button and another destination.
func Cloudflare(t *testing.T) {
	app, st := startCloudflareApp(t, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, TitleBar: core.Edges{Top: 28, Left: 72}}), nsgotest.Size(1280, 820))
	app.WaitFor("id:home-surface", 5*time.Second)
	fixture.OpenFromMore(app, "nav-more-cloudflare")
	app.WaitFor("id:cloudflare-page >> id:token", 5*time.Second)
	// The token is the only thing to do on the page, so the keyboard is in it already.
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:cloudflare-sign-in >> id:token").Focused })
	signInToCloudflare(t, app, "desktop")

	// A native test window has the system's title bar, which covers nothing.
	var bar core.Points
	app.Post(func() { bar = core.Untracked(st.Scope, func() core.Points { return desktop.TitleBar(st.Scope).Top }) })
	app.Settle()
	if y := app.Find("id:cloudflare-console >> id:back").WindowFrame().Origin.Y; y < bar || y > bar+44 {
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

	app.Press("id:cloudflare-console >> id:back")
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
	app.WaitFor("id:cloudflare-sign-in >> id:token", 5*time.Second)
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
		app.WaitFor("id:cloudflare-sign-in >> id:token", 5*time.Second)
		app.Settle()
	}
	open()
	app.Type("id:cloudflare-sign-in >> id:token", "typed")
	typed := func(after string) {
		t.Helper()
		app.Settle()
		if !app.Enabled("id:cloudflare-sign-in >> id:connect") {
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

// CloudflareUnsaved fills in a form of the console and then leaves the page in each way: the console asks, and the form stays until the user agrees.
func CloudflareUnsaved(t *testing.T) {
	app, st := startCloudflareApp(t, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, TitleBar: core.Edges{Top: 28, Left: 72}}), nsgotest.Size(1280, 820))
	app.WaitFor("id:home-surface", 5*time.Second)
	fill := func() {
		t.Helper()
		app.Post(st.Cloudflare.Show)
		if !app.Exists("id:cloudflare-console") {
			app.WaitUntil(5*time.Second, func() bool {
				return app.Exists("id:cloudflare-console") || app.Exists("id:cloudflare-sign-in >> id:token")
			})
		}
		if app.Exists("id:cloudflare-sign-in >> id:token") {
			app.Type("id:cloudflare-sign-in >> id:token", cftest.Token)
			app.Press("id:cloudflare-sign-in >> id:connect")
		}
		app.WaitFor("id:cloudflare-console >> id:services", 5*time.Second)
		app.ScrollIntoView("id:service-tokens")
		app.Press("id:service-tokens")
		app.WaitFor("id:cloudflare-console >> id:add", 5*time.Second)
		app.Press("id:cloudflare-console >> id:add")
		app.WaitFor("id:form-name", 5*time.Second)
		app.Type("id:form-name", "Unsaved")
	}
	for _, leave := range []struct {
		name string
		do   func()
		gone string
	}{
		{"the way out", func() { app.Press("id:cloudflare-console >> id:back") }, "id:cloudflare-page"},
		{"a menu", func() { app.ChooseMenu("File", "New workspace") }, "id:cloudflare-page"},
		{"a command of the palette", func() {
			app.ChooseMenu("View", "Command Center")
			app.WaitFor("id:command-center-palette", 3*time.Second)
			app.Type("id:command-center-palette >> role:textbox", "Fleet")
			app.WaitFor("id:command-center-palette >> role:option >> text:Fleet", 3*time.Second)
			app.Press("id:command-center-palette >> role:option >> text:Fleet")
		}, "id:cloudflare-page"},
		{"signing out", func() { app.Press("id:cloudflare-sign-out") }, "id:cloudflare-console"},
	} {
		app.Post(func() { st.ActiveNav.Set(state.NavHome) })
		app.Settle()
		fill()
		leave.do()
		app.WaitFor("id:cloudflare-page >> id:confirm", 5*time.Second)
		if leave.name == "a menu" {
			app.Settle()
			app.Screenshot("cloudflare/desktop-unsaved")
		}
		app.Press("id:confirm-cancel")
		app.WaitForGone("id:confirm", 3*time.Second)
		if v := app.Find("id:form-name").Text; v != "Unsaved" {
			t.Fatalf("staying after %s kept %q in the form", leave.name, v)
		}
		var nav state.NavSection
		app.Post(func() { nav = st.ActiveNav.GetUntracked() })
		app.Settle()
		if nav != state.NavHome {
			t.Fatalf("%s went to %q although the user stayed", leave.name, nav)
		}
		leave.do()
		app.WaitFor("id:confirm-action", 5*time.Second)
		app.Press("id:confirm-action")
		app.WaitForGone(leave.gone, 3*time.Second)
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
	if top := app.Find("id:cloudflare-page >> id:back").WindowFrame().Origin.Y; top < 47 {
		t.Fatalf("the way out starts at %v, under the status bar", top)
	} else if top > 47+20 {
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
	app.WaitFor("id:cloudflare-sign-in >> id:token", 5*time.Second)
	app.Press("id:cloudflare-page >> id:btn-mobile-back")
	app.WaitForGone("id:cloudflare-page", 3*time.Second)
}
