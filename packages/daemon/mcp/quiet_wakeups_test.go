//go:build !js

package mcp

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAgentToolsDoNotReportTheCallersOwnActions drives the tools an agent ends or awaits another agent with; a second agent that follows the same children still hears about them.
func TestAgentToolsDoNotReportTheCallersOwnActions(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	create := func(title string) protocol.AgentSnapshot {
		ag, err := am.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo", Title: title}})
		if err != nil {
			t.Fatal(err)
		}
		return ag
	}
	lead, watcher := create("Lead"), create("Watcher")
	// The lead stays in the turn that calls the tools, so a notice would wait in its queue.
	if _, err := am.SendMessage(protocol.SendAgentMessageRequest{AgentID: lead.ID, Text: "hang forever"}); err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)
	child := func(title, prompt string) string {
		var created agentSummary
		call(t, cs, "create_agent", map[string]any{"provider": "demo", "title": title}, &created)
		am.SubscribeFinish(watcher.ID, created.AgentID)
		if prompt != "" {
			call(t, cs, "send_agent_prompt", map[string]any{"agentId": created.AgentID, "prompt": prompt}, nil)
		}
		return created.AgentID
	}
	call(t, cs, "stop_agent", map[string]any{"agent_id": child("One", "hang forever")}, nil)
	call(t, cs, "cancel_agent", map[string]any{"agentId": child("Two", "hang forever")}, nil)
	call(t, cs, "archive_agent", map[string]any{"agentId": child("Three", "")}, nil)
	call(t, cs, "kill_agent", map[string]any{"agentId": child("Four", "")}, nil)
	call(t, cs, "wait_for_agent", map[string]any{"agent_id": child("Five", "say hello"), "timeout_ms": 10000}, nil)

	deadline := time.Now().Add(10 * time.Second)
	for len(am.FinishSubscriptions(watcher.ID)) > 0 || len(am.FinishSubscriptions(lead.ID)) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("still followed: %+v and %+v", am.FinishSubscriptions(watcher.ID), am.FinishSubscriptions(lead.ID))
		}
		time.Sleep(10 * time.Millisecond)
	}
	waitSettled(t, am, watcher.ID)
	if snap, _ := am.Get(lead.ID); len(snap.QueuedMessages) != 0 {
		t.Fatalf("the lead was told about its own actions: %+v", snap.QueuedMessages)
	}
	tl, err := am.FetchTimeline(protocol.FetchTimelineRequest{AgentID: watcher.ID, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	told := map[string]int{}
	for _, r := range tl.Rows {
		told[r.Item.ToolName]++
	}
	if told["agent_errored"] != 2 || told["agent_closed"] != 2 || told["agent_finished"] != 1 {
		t.Fatalf("the watcher heard %v", told)
	}
	if err := am.Abort(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, am, lead.ID)
}
