//go:build !js

package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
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

func TestPhoneQRPairing(t *testing.T) {
	var st *state.AppState
	opts := state.BootOptions{SkipFirstRun: true}
	if nsgotest.Target() == "macos" {
		opts.DaemonURL = fixture.StartTestDaemon(t).WSURL()
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, opts)
		return shell.Root{App: st}
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en", ScanCode: true}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	// The macOS runner keeps its desktop idiom. Wait for bootstrap before disconnecting the test daemon to present the unpaired compact view.
	if opts.DaemonURL != "" {
		app.WaitUntil(10*time.Second, func() bool { return st.Client() != nil && st.Client().Connected() })
		app.Post(func() {
			st.Hosts.Set(nil)
			st.RemoveHost("local")
		})
	}
	app.WaitFor("id:campus-add-host", 5*time.Second)
	app.Advance(500 * time.Millisecond)
	app.Screenshot("phone-pair")
	host := fixture.StartTestDaemon(t)
	inv, err := host.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	app.ScanCode = func(r nsgotest.CodeScan) (*core.ScannedCode, error) {
		return &core.ScannedCode{Kind: core.CodeQR, Text: inv.Link}, nil
	}
	app.Press("id:campus-scan-host")
	app.WaitFor("id:add-host-dialog", 5*time.Second)
	app.WaitForGone("id:add-host-url", 5*time.Second)
	if app.Exists("id:tailnet-device-login") {
		t.Fatal("local QR invitation asked for a tailnet login")
	}
	app.WaitFor("id:add-host-dialog >> text:"+inv.Offer.Hostname, 5*time.Second)
	app.Advance(500 * time.Millisecond)
	app.Press("id:add-host-submit")
	app.WaitForGone("id:add-host-dialog", 5*time.Second)
	app.WaitFor("id:control-room-surface >> text:"+inv.Offer.Hostname, 10*time.Second)
	app.WaitUntil(10*time.Second, func() bool {
		cl := st.Client()
		return cl != nil && cl.Connected() && cl.ServerInfo().ServerID == inv.Offer.ServerID
	})
}
