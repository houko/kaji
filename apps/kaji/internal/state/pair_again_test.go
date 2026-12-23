//go:build !js && !ios && !android

package state

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startPairingDaemon(t *testing.T) (*server.Daemon, *client.Client) {
	t.Helper()
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	owner := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := owner.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close() })
	return d, owner
}

func startPairingPhone(t *testing.T) (*AppState, *nsgotest.App) {
	t.Helper()
	var phone *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phone = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	return phone, app
}

// A code the computer does not take leaves the pairing the phone has as it was, and one it takes replaces it.
func TestPairingAgainKeepsTheOldCredentialUntilTheNewOneWorks(t *testing.T) {
	d, owner := startPairingDaemon(t)
	phone, app := startPairingPhone(t)
	pair := func(name string, revoked bool) {
		t.Helper()
		inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
		if err != nil {
			t.Fatal(err)
		}
		if revoked {
			if err := owner.RevokeInvitation(context.Background(), inv.Invitation.ID); err != nil {
				t.Fatal(err)
			}
		}
		app.Post(func() {
			if err := phone.AddHostFromPairing(inv.Link, name); err != nil {
				t.Error(err)
			}
		})
	}
	connected := func(after uint64) {
		t.Helper()
		app.WaitUntil(10*time.Second, func() bool {
			return phone.ConnGen.GetUntracked() > after && phone.ConnStatus.GetUntracked() == "connected"
		})
	}
	stored := func(h HostEntry) string {
		token, _, err := phone.Scope.Secrets().Get(h.credentialAccount())
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	pair("Workstation", false)
	connected(0)
	first := phone.Hosts.GetUntracked()[0]
	if first.Token == "" || stored(first) != first.Token {
		t.Fatalf("the first pairing was not saved: %+v", first)
	}

	gen, refused := phone.ConnGen.GetUntracked(), false
	app.Post(func() {
		phone.Scope.Effect(func() { refused = refused || phone.RefusedHostID.Get() == first.ID })
	})
	pair("Used code", true)
	connected(gen)
	if !refused {
		t.Fatal("the refusal of the code was not reported")
	}
	if hosts := phone.Hosts.GetUntracked(); len(hosts) != 1 || hosts[0] != first || stored(first) != first.Token {
		t.Fatalf("a refused code changed the pairing: %+v, want %+v", hosts, first)
	}
	if phone.RefusedHostID.GetUntracked() != "" || phone.ActiveHostNeedsPairing() {
		t.Fatal("the computer still counts as refused after it answered to the old credential")
	}

	gen = phone.ConnGen.GetUntracked()
	pair("Studio", false)
	connected(gen)
	hosts := phone.Hosts.GetUntracked()
	if len(hosts) != 1 || hosts[0].Name != "Studio" || hosts[0].Token == first.Token || stored(hosts[0]) != hosts[0].Token {
		t.Fatalf("a new code did not replace the pairing: %+v", hosts)
	}
}

// A computer that revoked the phone is not asleep: only pairing it again helps.
func TestRevokedPhoneNeedsPairing(t *testing.T) {
	d, owner := startPairingDaemon(t)
	phone, app := startPairingPhone(t)
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() { _ = phone.AddHostFromPairing(inv.Link, "Workstation") })
	app.WaitUntil(10*time.Second, func() bool { return phone.ConnStatus.GetUntracked() == "connected" })
	if phone.ActiveHostNeedsPairing() {
		t.Fatal("a connected computer needs pairing")
	}
	if err := owner.RevokePrincipal(context.Background(), phone.ServerInfo.GetUntracked().Access.PrincipalID); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool {
		return phone.ConnStatus.GetUntracked() == "error" && phone.ActiveHostNeedsPairing()
	})
}

// A computer that is only linked to the current one can be opened and dialed again, but the next start goes to a saved one.
func TestLinkedHostIsNotTheLastHost(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startPairingPhone(t)
	linked := HostEntry{ID: "linked", Name: "Build box", URL: d.WSURL()}
	go phone.ConnectHost(linked)
	app.WaitUntil(10*time.Second, func() bool { return phone.ConnStatus.GetUntracked() == "connected" })
	if last := phone.lastHost.GetUntracked(); last != "" {
		t.Fatalf("the next start would dial %q, which is not saved", last)
	}
	if phone.DialedHost() != linked {
		t.Fatalf("dialed %+v", phone.DialedHost())
	}
	gen := phone.ConnGen.GetUntracked()
	app.Post(phone.Reconnect)
	app.WaitUntil(10*time.Second, func() bool {
		return phone.ConnGen.GetUntracked() > gen && phone.ConnStatus.GetUntracked() == "connected"
	})
}
