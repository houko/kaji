//go:build !js

package server

import (
	"context"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestReadAgentAcrossHosts reads an archived agent on host B from a client of host A: A forwards the read over its host link and B runs it; an outside MCP client of A may not reach B.
func TestReadAgentAcrossHosts(t *testing.T) {
	a := startTestDaemon(t, t.TempDir())
	b := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ag, err := b.agents.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo", Title: "Cache design"}})
	if err != nil {
		t.Fatal(err)
	}
	row, err := b.store.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "m1", Text: "We cache tokens in Redis."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.agents.Archive(ag.ID, true); err != nil {
		t.Fatal(err)
	}
	var prompts []string
	b.agents.SetAgentReader(func(_ context.Context, req agent.AgentReadModelRequest) (agent.AgentReadReply, error) {
		prompts = append(prompts, req.Prompt)
		return agent.AgentReadReply{Answer: "Tokens are cached in Redis.", Citations: []int64{row.Sequence}}, nil
	})

	cl := dialTestClient(t, ctx, client.Options{URL: a.WSURL()}, client.EventHandlers{})
	host, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "B", URL: b.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "link online", func() bool {
		list, _ := cl.ListHubHosts(ctx)
		for _, h := range list {
			if h.ID == host.ID {
				return h.Status == "online"
			}
		}
		return false
	})

	ref := protocol.AgentRef(b.ServerID(), ag.ID)
	res, err := cl.ReadAgent(ctx, protocol.AgentReadRequest{AgentID: ref, Question: "Where are tokens cached?"})
	if err != nil {
		t.Fatal(err)
	}
	if res.AgentID != ref || res.Title != "Cache design" || res.Answer != "Tokens are cached in Redis." || len(res.Citations) != 1 || res.Citations[0].Excerpt != "We cache tokens in Redis." {
		t.Fatalf("result = %+v", res)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "We cache tokens in Redis.") {
		t.Fatalf("host B did not run the read: %q", prompts)
	}

	// The archived agent's own host reads it directly too.
	direct := dialTestClient(t, ctx, client.Options{URL: b.WSURL()}, client.EventHandlers{})
	if res, err := direct.ReadAgent(ctx, protocol.AgentReadRequest{AgentID: ag.ID, Question: "Where are tokens cached?"}); err != nil || res.Answer != "Tokens are cached in Redis." {
		t.Fatalf("direct read = %+v, %v", res, err)
	}

	// An outside MCP client with read access stays on this host.
	mcpRes, err := cl.CreateMCPClient(ctx, protocol.CreateMCPClientRequest{Name: "Reader", Preset: protocol.MCPClientRead})
	if err != nil {
		t.Fatal(err)
	}
	cs, err := connectAgentMCP(ctx, mcpRes.URL, mcpRes.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	out, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "read_agent", Arguments: map[string]any{"agentId": ref, "question": "Where are tokens cached?"}})
	if err == nil && !out.IsError {
		t.Fatalf("an outside client read an agent on another host: %+v", out.Content)
	}
	if len(prompts) != 2 {
		t.Fatalf("host B ran %d reads, want the two allowed ones", len(prompts))
	}
}
