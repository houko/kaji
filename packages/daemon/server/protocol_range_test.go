//go:build !js

package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestHelloOfAnotherProtocolVersion sends the hellos of clients one version ahead and behind, and of one that dropped this daemon's version.
func TestHelloOfAnotherProtocolVersion(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
	if err != nil {
		t.Fatal(err)
	}
	const cur, oldest = protocol.ProtocolVersion, protocol.MinProtocolVersion
	for _, tc := range []struct {
		name        string
		min, max    int
		token       string
		wantSession int
	}{
		{name: "next version, still speaks ours", min: cur, max: cur + 1, wantSession: cur},
		{name: "without a range", max: cur, wantSession: cur},
		{name: "before versions were sent", wantSession: 1},
		{name: "dropped ours", min: cur + 1, max: cur + 2, token: inv.Offer.AuthToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws, _, err := websocket.Dial(ctx, d.WSURL(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.CloseNow()
			if err := wsjson.Write(ctx, ws, protocol.Envelope{Type: protocol.EnvelopeHello, ClientType: protocol.ClientCLI, MinProtocolVersion: tc.min, ProtocolVersion: tc.max, AuthToken: tc.token}); err != nil {
				t.Fatal(err)
			}
			var env protocol.Envelope
			if err := wsjson.Read(ctx, ws, &env); err != nil {
				t.Fatal(err)
			}
			if tc.wantSession != 0 {
				var info protocol.ServerInfoPayload
				if err := json.Unmarshal(env.Payload, &info); err != nil || info.Status != "server_info" || info.SessionProtocol != tc.wantSession || info.Protocols() != (protocol.ProtocolRange{Min: oldest, Max: cur}) {
					t.Fatalf("server info %s, %v", env.Payload, err)
				}
				return
			}
			var rejected protocol.HelloRejectedPayload
			if err := json.Unmarshal(env.Payload, &rejected); err != nil || rejected.Code != protocol.HelloProtocolMismatch || rejected.Protocols == nil || rejected.Protocols.Max != cur || rejected.Version != server.Version {
				t.Fatalf("rejection %s, %v", env.Payload, err)
			}
		})
	}
	// The rejected hello left the invitation usable.
	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: inv.Offer.AuthToken}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	cl.Close()
}

// TestClientMeetsAnotherProtocolVersion connects the client to daemons that speak other versions.
func TestClientMeetsAnotherProtocolVersion(t *testing.T) {
	const cur = protocol.ProtocolVersion
	for _, tc := range []struct {
		name string
		info protocol.ServerInfoPayload
		want int
	}{
		{name: "next version, still speaks ours", info: protocol.ServerInfoPayload{MinProtocolVersion: cur, ProtocolVersion: cur + 1}, want: cur},
		{name: "dropped ours", info: protocol.ServerInfoPayload{MinProtocolVersion: cur + 1, ProtocolVersion: cur + 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl := client.New(client.Options{URL: fakeDaemon(t, tc.info)}, client.EventHandlers{})
			err := cl.Connect(ctx)
			defer cl.Close()
			if tc.want != 0 {
				if err != nil || cl.ServerInfo().SessionProtocol != tc.want {
					t.Fatalf("session protocol %d, %v", cl.ServerInfo().SessionProtocol, err)
				}
				return
			}
			var mismatch *protocol.ProtocolMismatchError
			if !errors.As(err, &mismatch) || mismatch.DaemonOutdated() || mismatch.DaemonVersion != "9.9.9" {
				t.Fatalf("connect: %v", err)
			}
		})
	}
}

// fakeDaemon answers every hello with info.
func fakeDaemon(t *testing.T, info protocol.ServerInfoPayload) string {
	t.Helper()
	info.Status, info.ServerID, info.Version = "server_info", "fake", "9.9.9"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		var hello protocol.Envelope
		if wsjson.Read(r.Context(), ws, &hello) != nil {
			return
		}
		payload, _ := json.Marshal(info)
		_ = wsjson.Write(r.Context(), ws, protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: payload})
		_, _, _ = ws.Read(r.Context())
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}
