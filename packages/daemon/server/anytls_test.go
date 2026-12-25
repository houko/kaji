//go:build !js

package server

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/relay/anytls/anytlstest"
)

func TestDaemonThroughAnyTLS(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	far := startTestDaemon(t, t.TempDir())
	addr, err := url.Parse(far.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	srv := anytlstest.Start(t, "hunter2")
	target := srv.Target(addr.Host)

	cl := dialTestClient(t, ctx, client.Options{URL: target.URI()}, client.EventHandlers{})
	if got := cl.ServerInfo().ServerID; got != far.ServerID() {
		t.Fatalf("reached %q, want %q", got, far.ServerID())
	}
	if _, err := cl.ListProjects(ctx); err != nil {
		t.Fatal(err)
	}

	wrong := target
	wrong.Password = "letmein"
	bad := client.New(client.Options{URL: wrong.URI()}, client.EventHandlers{})
	defer bad.Close()
	if err := bad.Connect(ctx); !errors.Is(err, anytls.ErrRefused) || strings.Contains(err.Error(), "letmein") {
		t.Fatalf("wrong password: %v", err)
	}

	near := startTestDaemon(t, t.TempDir())
	hub := dialTestClient(t, ctx, client.Options{URL: near.WSURL()}, client.EventHandlers{})
	host, err := hub.AddHubHost(ctx, protocol.ConnectedHost{URL: target.URI()})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(host.Name, "hunter2") {
		t.Fatalf("the host is named after its password: %q", host.Name)
	}
	waitFor(t, 15*time.Second, "the link to the far daemon", func() bool {
		hosts, err := hub.ListHubHosts(ctx)
		return err == nil && len(hosts) == 1 && hosts[0].Status == "online" && hosts[0].ServerID == far.ServerID()
	})
	probed, err := hub.ProbeHubHosts(ctx)
	if err != nil || len(probed) != 1 || probed[0].Status != "online" {
		t.Fatalf("probe = %+v, %v", probed, err)
	}
}
