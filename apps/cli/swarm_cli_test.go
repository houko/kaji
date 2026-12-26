//go:build !js

package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSwarmStatusAndEventsCommands(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	home := t.TempDir()
	start := func() *server.Daemon {
		t.Helper()
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	d := start()
	lead := cliJSON[struct {
		SessionID string `json:"sessionId"`
	}](t, d.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "--title", "Swarm lead", "hello")
	d.Close()

	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Minute)
	// A worker on a host that is not linked stays as it is; a queued task would be started.
	for _, err := range []error{
		st.SaveSwarm(store.Swarm{ID: "fg-cli", CallerSessionID: lead.SessionID, MaxWorkers: 2, Worked: 30 * time.Minute}),
		st.SaveFinishSubscription(store.FinishSubscription{ID: "sub-1", CallerSessionID: lead.SessionID, ChildSessionID: "se-far@kaji-far", GroupID: "fg-cli", CreatedAt: at, Retries: 1, Task: &store.SwarmTask{Title: "Fix the parser"}, Remote: &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far"}}),
		st.SaveFinishSubscription(store.FinishSubscription{ID: "sub-2", CallerSessionID: lead.SessionID, ChildSessionID: "se-over@kaji-far", GroupID: "fg-cli", CreatedAt: at.Add(time.Second), Done: true, CostUSD: 1, EarlierCostUSD: .25, Task: &store.SwarmTask{Title: "Write docs"}, Remote: &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-over"}}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range 1205 {
		ev := protocol.SwarmEvent{At: at, SwarmID: "fg-cli", CallerSessionID: lead.SessionID, Kind: protocol.SwarmTaskWaiting, Title: fmt.Sprint(i), Detail: "no host is free"}
		if i%2 == 1 {
			ev.SwarmID, ev.CallerSessionID = "fg-gone", "deleted-lead"
		}
		if err := st.AddSwarmEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	addr := start().Addr()

	swarms := cliJSON[[]protocol.SwarmInfo](t, addr, "swarm", "status")
	if len(swarms) != 1 || len(swarms[0].Tasks) != 2 || swarms[0].Tasks[0].Title != "Fix the parser" || swarms[0].Tasks[1].State != protocol.SwarmStateDone {
		t.Fatalf("status: %+v", swarms)
	}
	out, err := runCLI(t, "--host", addr, "swarm", "status", "-o", "table")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"0 waiting, 1 running, 1 done, at most 2 at once", "Fix the parser", "far", "RETRIES", "Budget: $1.25 of $10.00, 30 of 120 min"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}

	titles := func(args ...string) []string {
		t.Helper()
		var out []string
		for _, e := range cliJSON[[]protocol.SwarmEvent](t, addr, append([]string{"swarm", "events"}, args...)...) {
			out = append(out, e.Title)
		}
		return out
	}
	if got := fmt.Sprint(titles("--limit", "3")); got != "[1202 1203 1204]" {
		t.Errorf("newest events: %s", got)
	}
	if got := fmt.Sprint(titles("--swarm", "fg-gone", "--limit", "2")); got != "[1201 1203]" {
		t.Errorf("events of a swarm: %s", got)
	}
	if got := fmt.Sprint(titles("--session", "Swarm lead", "--limit", "2")); got != "[1202 1204]" {
		t.Errorf("events of a lead by title: %s", got)
	}
	if got := fmt.Sprint(titles("--session", "deleted-lead", "--limit", "1")); got != "[1203]" {
		t.Errorf("events of a deleted lead: %s", got)
	}
	// More than the daemon gives in one page, and more than the pipe of runCLICapture holds.
	var all []protocol.SwarmEvent
	if out, err := runCLI(t, "--host", addr, "swarm", "events", "--limit", "5000", "-o", "json"); err != nil || json.Unmarshal([]byte(out), &all) != nil || len(all) != 1205 || all[0].Title != "0" {
		t.Errorf("%d events in all: %v", len(all), err)
	}
	if out, err := runCLI(t, "--host", addr, "swarm", "events", "--limit", "1", "-o", "table"); err != nil || !strings.Contains(out, "no host is free") {
		t.Errorf("events: %v\n%s", err, out)
	}
	cliFails(t, addr, "nobody", "swarm", "events", "--session", "nobody")
	cliFails(t, addr, "at least 1", "swarm", "events", "--limit", "0")
}
