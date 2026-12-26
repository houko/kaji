//go:build unix && !ios && !android

package server_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type oneSimulator struct {
	asked []protocol.RemoteSimulatorSetRequest
}

func (*oneSimulator) List(context.Context) []protocol.RemoteSimulator {
	return []protocol.RemoteSimulator{{ID: "ios:P", Name: "Phone", State: protocol.RemoteSimulatorOff}}
}

func (s *oneSimulator) Set(_ context.Context, req protocol.RemoteSimulatorSetRequest) error {
	s.asked = append(s.asked, req)
	if req.ID != "ios:P" {
		return errors.New("not installed")
	}
	return nil
}

func TestRemoteSimulatorsOverTheSocket(t *testing.T) {
	sims := &oneSimulator{}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &fakeScreen{}, RemoteSimulators: sims})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if !cl.ServerInfo().Features.RemoteSimulators {
		t.Fatal("feature not advertised")
	}
	on := protocol.RemoteSimulatorSetRequest{ID: "ios:P", On: true}
	if _, err := cl.SetRemoteSimulator(t.Context(), on); err == nil || !strings.Contains(err.Error(), "turned off") || len(sims.asked) != 0 {
		t.Fatalf("with remote desktop off: %v, asked %+v", err, sims.asked)
	}
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if list, err := cl.RemoteSimulators(t.Context()); err != nil || len(list) != 1 || list[0].Name != "Phone" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list, err := cl.SetRemoteSimulator(t.Context(), on); err != nil || len(list) != 1 || len(sims.asked) != 1 || sims.asked[0] != on {
		t.Fatalf("start = %+v, %v, asked %+v", list, err, sims.asked)
	}
	if _, err := cl.SetRemoteSimulator(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:none"}); err == nil {
		t.Fatal("an error of the simulators was lost")
	}
}
