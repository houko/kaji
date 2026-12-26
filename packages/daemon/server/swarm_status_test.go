//go:build !js

package server

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSwarmStatusAndEventsRPC(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	cl, err := dialAs(t, d, "", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	if !cl.ServerInfo().Features.SwarmStatus {
		t.Fatal("the daemon does not advertise swarmStatus")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if swarms, err := cl.SwarmStatus(ctx); err != nil || len(swarms) != 0 {
		t.Fatalf("without a swarm: %+v, %v", swarms, err)
	}

	sw, err := d.sessions.OpenSwarm(store.Swarm{CallerSessionID: "lead-a", MaxWorkers: 2}, []store.SwarmTask{{Title: "one", Prompt: "p", Waiting: "no host is free"}, {Title: "two", Prompt: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	_, queued, _, _ := d.sessions.SwarmState(sw.ID)
	d.sessions.PlaceSwarmTask(queued[1].ID, session.SwarmWorker{Remote: &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far"}})
	d.sessions.SwarmTaskStarted(queued[1].ID)
	swarms, err := cl.SwarmStatus(ctx)
	if err != nil || len(swarms) != 1 || swarms[0].ID != sw.ID || swarms[0].MaxWorkers != 2 || len(swarms[0].Tasks) != 2 {
		t.Fatalf("status: %+v, %v", swarms, err)
	}
	if one := swarms[0].Tasks[0]; one.Title != "one" || one.State != protocol.SwarmStateWaiting || one.Reason != "no host is free" || one.SessionID != "" {
		t.Errorf("a task that never started: %+v", one)
	}
	if two := swarms[0].Tasks[1]; two.State != protocol.SwarmStateRunning || two.Host != "far" || two.SessionID == "" {
		t.Errorf("a task on another host: %+v", two)
	}

	for i := range 6 {
		s := []string{"a", "b"}[i%2]
		if err := d.store.AddSwarmEvent(protocol.SwarmEvent{At: time.Now(), SwarmID: "fg-" + s, CallerSessionID: "log-" + s, Kind: protocol.SwarmTaskQueued, Title: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	titles := func(req protocol.SwarmEventsRequest) (string, int64) {
		t.Helper()
		events, err := cl.SwarmEvents(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		var out string
		var last int64
		for _, e := range events {
			out, last = out+e.Title, e.ID
		}
		return out, last
	}
	if got, _ := titles(protocol.SwarmEventsRequest{SwarmID: "fg-a"}); got != "420" {
		t.Errorf("events of a swarm: %q", got)
	}
	got, last := titles(protocol.SwarmEventsRequest{CallerSessionID: "log-b", Limit: 2})
	if got != "53" {
		t.Errorf("newest events of a lead: %q", got)
	}
	if got, _ := titles(protocol.SwarmEventsRequest{CallerSessionID: "log-b", Before: last, Limit: 2}); got != "1" {
		t.Errorf("next page: %q", got)
	}
	if err := cl.Call(ctx, protocol.MsgSwarmEventsReq, map[string]any{"swarmId": 7}, nil); err == nil {
		t.Error("a filter that does not parse was taken for no filter")
	}
}

// Titles and errors of sessions are in the answers, so nobody reads them who may not list sessions.
func TestSwarmRPCsNeedWhatListingSessionsNeeds(t *testing.T) {
	perms, err := protocol.PresetPermissions(protocol.PresetViewer)
	if err != nil {
		t.Fatal(err)
	}
	viewer := newSessionPermissions(perms)
	for _, msg := range []string{protocol.MsgSwarmStatusReq, protocol.MsgSwarmEventsReq} {
		if !slices.Equal(inboundPermissions[msg], inboundPermissions[protocol.MsgFetchSessionsReq]) {
			t.Errorf("%s needs other permissions than listing sessions", msg)
		}
		if !viewer.allowsInbound(msg) {
			t.Errorf("a viewer may not send %s", msg)
		}
		if newSessionPermissions(nil).allowsInbound(msg) {
			t.Errorf("a client without permissions may send %s", msg)
		}
	}
}
