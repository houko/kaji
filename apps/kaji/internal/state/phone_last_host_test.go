//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A phone that paired with a computer in its own network opens on that computer again, not on the list of computers.
func TestPhoneReconnectsToLastHost(t *testing.T) {
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	launch := func(storage, secrets map[string]string) (*AppState, *nsgotest.App, string) {
		var phone *AppState
		var first string
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			phone = NewAppState(cx, BootOptions{SkipFirstRun: true})
			first = phone.ActiveHostID.GetUntracked()
			return core.View{}
		}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(storage), nsgotest.Secrets(secrets))
		return phone, app, first
	}

	phone, app, first := launch(map[string]string{}, map[string]string{})
	if first != "" {
		t.Fatalf("a phone without a computer started on %q", first)
	}
	if err := phone.AddHostFromPairing(inv.Link, "Workstation"); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool { return phone.ConnStatus.GetUntracked() == "connected" })
	host := phone.Hosts.GetUntracked()[0]
	storage := map[string]string{}
	for _, key := range []string{"kaji.remoteHosts", "kaji.lastHost"} {
		app.WaitUntil(5*time.Second, func() bool {
			v, ok := app.Storage().GetItem(key)
			storage[key] = v
			return ok
		})
	}
	secrets := map[string]string{host.credentialAccount(): host.Token}

	again, app, first := launch(storage, secrets)
	if first != host.ID {
		t.Fatalf("the phone started on %q instead of the computer it used last", first)
	}
	app.WaitUntil(10*time.Second, func() bool { return again.ConnStatus.GetUntracked() == "connected" })

	// Without its credential the computer cannot be dialed, so the user picks one.
	if _, _, first := launch(storage, map[string]string{}); first != "" {
		t.Fatalf("the phone dialed %q without its credential", first)
	}
}
