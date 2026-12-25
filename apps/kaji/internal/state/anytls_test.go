//go:build !js && !ios && !android

package state

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls/anytlstest"
)

// A phone pairs with a computer behind an AnyTLS server from one link, comes back after the connection is cut, and still knows the way after a restart.
func TestPhoneThroughAnyTLS(t *testing.T) {
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	addr, err := url.Parse(d.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	srv := anytlstest.Start(t, "tunnel-password")
	local := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := local.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	inv, err := local.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	offer := inv.Offer
	offer.DirectURL = srv.Target(addr.Host).URI()
	link, err := relay.EncodePairingURL(offer)
	if err != nil {
		t.Fatal(err)
	}

	var phone *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phone = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Secrets(map[string]string{}))
	if err := phone.AddHostFromPairing(link, "Workstation"); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(12*time.Second, func() bool {
		hosts := phone.Hosts.GetUntracked()
		return phone.ConnStatus.GetUntracked() == "connected" && len(hosts) == 1 && hosts[0].HasCredential
	})
	host := phone.Hosts.GetUntracked()[0]
	if host.Transport != HostTransportAnyTLS || host.ID != d.ServerID() || host.Token == inv.Offer.AuthToken {
		t.Fatalf("saved %s over %q", host.ID, host.Transport)
	}
	prefs := phone.RemoteHostsPref.GetUntracked()
	if strings.Contains(prefs, "tunnel-password") || strings.Contains(prefs, host.Token) || strings.Contains(host.Address(), "tunnel-password") {
		t.Fatal("a secret left the keychain")
	}

	gen := phone.ConnGen.GetUntracked()
	srv.DropAll()
	app.WaitUntil(20*time.Second, func() bool {
		return phone.ConnGen.GetUntracked() > gen && phone.ConnStatus.GetUntracked() == "connected"
	})
	if _, err := phone.Client().ListProjects(ctx); err != nil {
		t.Fatal(err)
	}

	// What a restart reads back is what is dialed now.
	saved := decodeSavedHosts(prefs)
	if len(saved) != 1 || saved[0].canReconnect() {
		t.Fatalf("saved hosts = %+v", saved)
	}
	phone.restoreHostCredential(&saved[0])
	want, _ := host.dialURL()
	if got, err := saved[0].dialURL(); err != nil || got != want || !saved[0].canReconnect() {
		t.Fatalf("the restored host is not dialed the same way: %v", err)
	}
	phone.forgetHostCredential(host)
	if _, ok, err := phone.Scope.Secrets().Get(host.tunnelAccount()); err != nil || ok {
		t.Fatal("the password of a forgotten host is kept")
	}
}

func TestAnyTLSHostForm(t *testing.T) {
	invitation, err := relay.EncodePairingURL(protocol.PairingOffer{ServerID: "srv", Hostname: "Desk", DirectURL: "ws://192.168.1.10:6767/ws", DaemonPublicKey: "k", AuthToken: "invitation"})
	if err != nil {
		t.Fatal(err)
	}
	loopback, err := relay.EncodePairingURL(protocol.PairingOffer{ServerID: "srv", DirectURL: "ws://127.0.0.1:6767/ws", DaemonPublicKey: "k", AuthToken: "invitation"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		in   AnyTLSHost
		want HostEntry // ID, Name, URL, Token and TunnelPassword; an empty URL expects an error
	}{
		{"fields", AnyTLSHost{Name: "Home", Server: "home.example.com:8443", Password: "pw", Daemon: "10.0.0.2", Credential: "daemon-password"},
			HostEntry{Name: "Home", URL: "anytls://home.example.com:8443/?daemon=10.0.0.2%3A6767", Token: "daemon-password", TunnelPassword: "pw"}},
		{"one link", AnyTLSHost{Server: "anytls://pw@home.example.com:8443/?daemon=10.0.0.2"},
			HostEntry{Name: "10.0.0.2", URL: "anytls://home.example.com:8443/?daemon=10.0.0.2%3A6767", TunnelPassword: "pw"}},
		{"pairing link names the computer", AnyTLSHost{Server: "anytls://pw@home.example.com", Credential: invitation},
			HostEntry{ID: "srv", Name: "Desk", URL: "anytls://home.example.com:443/?daemon=192.168.1.10%3A6767", Token: "invitation", TunnelPassword: "pw"}},
		{"pairing link without a usable address", AnyTLSHost{Server: "anytls://pw@home.example.com", Credential: loopback}, HostEntry{}},
		{"no password", AnyTLSHost{Server: "home.example.com", Daemon: "10.0.0.2"}, HostEntry{}},
		{"no computer", AnyTLSHost{Server: "home.example.com", Password: "pw"}, HostEntry{}},
		{"no server", AnyTLSHost{Password: "pw", Daemon: "10.0.0.2"}, HostEntry{}},
	} {
		host, err := c.in.entry()
		if c.want.URL == "" {
			if err == nil {
				t.Errorf("%s: no error", c.name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if c.want.ID != "" && host.ID != c.want.ID || host.ID == "" || host.Name != c.want.Name || host.URL != c.want.URL || host.Token != c.want.Token || host.TunnelPassword != c.want.TunnelPassword || host.Transport != HostTransportAnyTLS {
			t.Errorf("%s: %+v", c.name, host)
		}
	}
}

func TestHubHostsKeepTheirTransport(t *testing.T) {
	for raw, want := range map[string]string{
		"http://192.168.1.20:6767": "ws://192.168.1.20:6767/ws", "ssh://me@build-box": "ssh://me@build-box",
		"anytls://pw@home.example.com:8443/?daemon=10.0.0.2": "anytls://pw@home.example.com:8443/?daemon=10.0.0.2%3A6767",
	} {
		h := hubHostEntry(protocol.ConnectedHost{ID: "h", URL: raw})
		if got, err := h.dialURL(); err != nil || got != want {
			t.Errorf("%s is dialed as %q, %v", raw, got, err)
		}
		if strings.Contains(h.URL, "pw@") {
			t.Errorf("the entry of %s shows its password", raw)
		}
	}
}
