//go:build !js

package server

import (
	"bytes"
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func TestTailnetPairing(t *testing.T) {
	for _, k := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CLIENT_SECRET", "TS_CLIENT_ID", "TS_ID_TOKEN", "TSNET_FORCE_LOGIN"} {
		t.Setenv(k, "")
	}
	control := &testcontrol.Server{RequireAuth: true, DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")}
	control.HTTPTestServer = httptest.NewUnstartedServer(control)
	control.HTTPTestServer.Start()
	t.Cleanup(control.HTTPTestServer.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	local := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	phone := tailnet.New(t.TempDir(), "kaji-phone", nil)
	t.Cleanup(phone.Close)
	for _, manage := range []func(context.Context, protocol.TailnetRequest) (protocol.TailnetStatus, error){local.Tailnet, phone.Manage} {
		if _, err := manage(ctx, protocol.TailnetRequest{Action: "login", ControlURL: control.HTTPTestServer.URL}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 15*time.Second, "Tailscale login", func() bool {
			st, err := manage(ctx, protocol.TailnetRequest{Action: "status"})
			if err != nil {
				t.Fatal(err)
			}
			if st.AuthURL != "" {
				control.CompleteAuth(st.AuthURL)
			}
			return st.IP != ""
		})
	}
	inv, err := local.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOwner})
	if err != nil {
		t.Fatal(err)
	}
	offer, err := relay.DecodePairingURL(inv.Link)
	if err != nil || !tailnet.ValidEndpoint(offer.TailnetURL) || offer.DirectURL != "" {
		t.Fatal("expected a tailnet-only invitation")
	}
	opts := client.Options{URL: offer.TailnetURL, Dialer: client.TailnetDialer(phone, offer.TailnetURL, offer.DaemonPublicKey)}
	reject := func() {
		t.Helper()
		cl := client.New(opts, client.EventHandlers{})
		defer cl.Close()
		if cl.Connect(ctx) == nil {
			t.Fatal("unauthorized tailnet connection accepted")
		}
	}
	reject()
	opts.AuthToken = offer.AuthToken
	first := dialTestClient(t, ctx, opts, client.EventHandlers{})
	info := first.ServerInfo()
	if info.IssuedCredential == "" || info.ServerID != d.ServerID() {
		t.Fatal("missing device identity")
	}
	if _, err := first.Tailnet(ctx, protocol.TailnetRequest{Action: "logout"}); err == nil {
		t.Fatal("remote client managed local node")
	}
	_ = first.Close()
	reject()
	opts.AuthToken = info.IssuedCredential
	paired := dialTestClient(t, ctx, opts, client.EventHandlers{})
	if _, err := paired.ListProjects(ctx); err != nil {
		t.Fatal(err)
	}
	// Larger than one Noise record, so both directions send chunked frames.
	dir, payload := t.TempDir(), bytes.Repeat([]byte("kaji-e2ee"), 10*1024)
	if err := paired.UploadFile(ctx, dir, "blob.bin", "application/octet-stream", payload); err != nil {
		t.Fatal(err)
	}
	if got, err := paired.DownloadFile(ctx, dir, "blob.bin"); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("download over the tailnet: %d bytes, %v", len(got), err)
	}
	if err := local.RevokePrincipal(ctx, info.Access.PrincipalID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "device revoked", func() bool { return !paired.Connected() })
	reject()
}
