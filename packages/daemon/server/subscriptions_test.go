//go:build !js

package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type eventCounter struct {
	mu       sync.Mutex
	streams  map[string]int
	projects int
}

func (c *eventCounter) handlers() client.EventHandlers {
	return client.EventHandlers{
		OnStreamEvent: func(ev protocol.AgentStreamEvent) {
			c.mu.Lock()
			c.streams[ev.AgentID]++
			c.mu.Unlock()
		},
		OnProjectUpdate: func(protocol.Project) {
			c.mu.Lock()
			c.projects++
			c.mu.Unlock()
		},
	}
}

func (c *eventCounter) counts(agentID string) (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streams[agentID], c.projects
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestOwnedSubscriptionsScopeDelivery(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ownedEvents := &eventCounter{streams: map[string]int{}}
	owned := client.New(client.Options{URL: d.WSURL()}, ownedEvents.handlers())
	if err := owned.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer owned.Close()
	legacyEvents := &eventCounter{streams: map[string]int{}}
	legacy := client.New(client.Options{URL: d.WSURL(), BroadcastDelivery: true}, legacyEvents.handlers())
	if err := legacy.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()

	info := owned.ServerInfo()
	if !info.Features.SelectiveAgentTimeline || !info.Features.TimelineFreshnessCheck || !info.Features.WholeTurnTimeline {
		t.Fatalf("timeline sync features not advertised: %+v", info.Features)
	}

	// Connecting creates no timeline demand.
	res, err := owned.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:           t.TempDir(),
		Title:         "Subs",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo"},
		InitialPrompt: "Summarize",
	})
	if err != nil || res.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	agentID := res.Agent.ID
	if _, err := owned.WaitForFinish(ctx, agentID, 10000); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "legacy stream events", func() bool { n, _ := legacyEvents.counts(agentID); return n > 0 })
	if n, _ := ownedEvents.counts(agentID); n != 0 {
		t.Fatalf("unsubscribed owned socket received %d agent_stream events", n)
	}

	// A subscription with a head cursor answers current and carries the agent row.
	tail, err := owned.FetchTimeline(ctx, protocol.FetchTimelineRequest{AgentID: agentID, Direction: protocol.TimelineDirectionTail, WholeTurns: true})
	if err != nil {
		t.Fatal(err)
	}
	sub, resp, err := owned.SubscribeTimelines(ctx, []string{agentID}, map[string]protocol.TimelineCursor{agentID: *tail.EndCursor})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Timelines[agentID] != protocol.TimelineCurrent || resp.Agents[agentID].ID != agentID || sub.ID() == "" {
		t.Fatalf("freshness answer: %+v", resp)
	}

	if _, err := owned.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: agentID, Text: "Again"}); err != nil {
		t.Fatal(err)
	}
	if _, err := owned.WaitForFinish(ctx, agentID, 10000); err != nil {
		t.Fatal(err)
	}
	subscribed, _ := ownedEvents.counts(agentID)
	if subscribed == 0 {
		t.Fatal("subscribed owned socket received no agent_stream events")
	}

	// Releasing ends delivery.
	if err := sub.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := owned.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: agentID, Text: "Once more"}); err != nil {
		t.Fatal(err)
	}
	if _, err := owned.WaitForFinish(ctx, agentID, 10000); err != nil {
		t.Fatal(err)
	}
	if n, _ := ownedEvents.counts(agentID); n != subscribed {
		t.Fatalf("released subscription still delivered %d events", n-subscribed)
	}

	// Opt-in session events reach an owned socket only after it subscribes.
	if _, err := owned.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir(), Name: "one"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "legacy project event", func() bool { _, p := legacyEvents.counts(""); return p > 0 })
	if _, p := ownedEvents.counts(""); p != 0 {
		t.Fatalf("owned socket received %d project events without subscribing", p)
	}
	evSub, err := owned.SubscribeSessionEvents(ctx, []string{protocol.MsgProjectUpdateEvent})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owned.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir(), Name: "two"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "subscribed project event", func() bool { _, p := ownedEvents.counts(""); return p > 0 })
	if err := evSub.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := owned.SubscribeSessionEvents(ctx, []string{"not_an_event"}); err == nil {
		t.Fatal("unknown event kinds must be refused")
	}
}
