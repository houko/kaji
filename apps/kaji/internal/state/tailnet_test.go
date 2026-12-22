//go:build !js && !ios && !android

package state

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"net/http/httptest"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func TestPhoneTailnetReconnect(t *testing.T) {
	for _, k := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CLIENT_SECRET", "TS_CLIENT_ID", "TS_ID_TOKEN", "TSNET_FORCE_LOGIN"} {
		t.Setenv(k, "")
	}
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	control := &testcontrol.Server{RequireAuth: true, DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")}
	control.HTTPTestServer = httptest.NewUnstartedServer(control)
	control.HTTPTestServer.Start()
	t.Cleanup(control.HTTPTestServer.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	local := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := local.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	var phone *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phone = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Secrets(map[string]string{}))
	for _, manage := range []func(context.Context, protocol.TailnetRequest) (protocol.TailnetStatus, error){local.Tailnet, phone.Tailnet.Manage} {
		if _, err := manage(ctx, protocol.TailnetRequest{Action: "login", ControlURL: control.HTTPTestServer.URL}); err != nil {
			t.Fatal(err)
		}
		for {
			st, err := manage(ctx, protocol.TailnetRequest{Action: "status"})
			if err != nil {
				t.Fatal(err)
			}
			if st.AuthURL != "" {
				control.CompleteAuth(st.AuthURL)
			}
			if st.IP != "" {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	inv, err := local.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	if err := phone.AddHostFromPairing(inv.Link, "Workstation"); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(12*time.Second, func() bool { return phone.ConnStatus.GetUntracked() == "connected" })
	hosts := phone.Hosts.GetUntracked()
	if len(hosts) != 1 || hosts[0].Transport != protocol.SessionTransportTailscale || hosts[0].Token == "" || hosts[0].Token == inv.Offer.AuthToken || !hosts[0].HasCredential {
		t.Fatal("phone did not save the paired device identity")
	}
	prefs := phone.RemoteHostsPref.GetUntracked()
	if strings.Contains(prefs, hosts[0].Token) || strings.Contains(prefs, inv.Offer.AuthToken) {
		t.Fatal("credentials leaked into preferences")
	}
	gen := phone.ConnGen.GetUntracked()
	snap, err := local.ListConnectedClients(ctx, false, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range snap.Sessions {
		if s.Transport == protocol.SessionTransportTailscale {
			if err := local.DisconnectClient(ctx, protocol.DisconnectClientRequest{SessionID: s.SessionID}); err != nil {
				t.Fatal(err)
			}
			app.WaitUntil(12*time.Second, func() bool {
				return phone.ConnGen.GetUntracked() > gen && phone.ConnStatus.GetUntracked() == "connected"
			})
			if _, err := phone.Client().ListProjects(ctx); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("phone never opened a Tailscale session")
}
