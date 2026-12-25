//go:build !js

package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGatherSessionsTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	if slices.Contains(srv.ToolNames(""), "gather_sessions") {
		t.Fatal("gather_sessions is offered to a client that is not a session")
	}
	lead, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)
	var ids []string
	for _, title := range []string{"Alpha", "Beta"} {
		var child sessionSummary
		call(t, cs, "create_session", map[string]any{"provider": "demo", "title": title}, &child)
		ids = append(ids, child.SessionID)
	}
	if msg := callErr(t, cs, "gather_sessions", map[string]any{"sessionIds": ids[:1]}); !strings.Contains(msg, "at least two") {
		t.Fatalf("one session: %q", msg)
	}
	var res struct {
		WaitingFor []string `json:"waitingFor"`
		Guidance   string   `json:"guidance"`
	}
	call(t, cs, "gather_sessions", map[string]any{"sessionIds": ids}, &res)
	if len(res.WaitingFor) != 0 || res.Guidance == "" {
		t.Fatalf("both are idle: %+v", res)
	}
	waitSettled(t, am, lead.ID)
	tl, err := am.FetchTimeline(protocol.FetchTimelineRequest{SessionID: lead.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range tl.Rows {
		if r.Item.ToolName == "session_finished" {
			n++
			if r.Item.Detail.Description != "Alpha, Beta" {
				t.Fatalf("title %q", r.Item.Detail.Description)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d messages, want 1", n)
	}
}
