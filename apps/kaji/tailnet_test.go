//go:build !js

package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

func TestAddTailnetHost(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1100, 740, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.WaitFor("id:home-surface", 10*time.Second)
	fixture.OpenSettingsSection(app, "hosts")
	app.Press("id:settings-add-host")
	app.WaitFor("id:add-host-dialog", 5*time.Second)
	app.WaitFor("id:tailnet-device-login", 5*time.Second)
	app.Settle()
	app.Screenshot("add-host")
	app.Press("id:tailnet-device-custom")
	app.WaitFor("id:tailnet-device-control", 3*time.Second)
	app.Press("id:tailnet-device-custom")
	app.WaitForGone("id:tailnet-device-control", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)
	app.Advance(350 * time.Millisecond)
	app.Press("id:settings-pair")
	app.WaitFor("id:pair-device-dialog >> id:tailnet-host-login", 5*time.Second)
	app.Press("id:tailnet-host-custom")
	app.WaitFor("id:tailnet-host-control", 3*time.Second)
	app.Press("id:tailnet-host-custom")
	app.WaitForGone("id:tailnet-host-control", 3*time.Second)
	app.Advance(500 * time.Millisecond)
	app.Screenshot("pair-host")
	app.Press("id:pair-device-close")
	app.WaitForGone("id:pair-device-dialog", 3*time.Second)
}
