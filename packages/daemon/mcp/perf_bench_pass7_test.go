//go:build !js

package mcp

import (
	"context"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkDeferredToolCall(b *testing.B) {
	cfg := protocol.DaemonConfig{
		Providers: map[string]protocol.ProviderUserConf{
			"demo": {KajiTools: &protocol.KajiToolsPolicy{Mode: protocol.KajiToolsModeDeferred}},
		},
	}
	srv := newBenchServer(b, cfg)
	a, err := srv.sessions.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-bench",
		Cwd:         b.TempDir(),
		Prompt:      "hi",
		Config:      protocol.SessionConfig{Provider: "demo", Title: "Bench"},
	})
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := srv.SessionServer(a.ID).Connect(ctx, st, nil); err != nil {
		b.Fatal(err)
	}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "bench", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer cs.Close()

	calls := []*sdkmcp.CallToolParams{
		{Name: "tool_call", Arguments: map[string]any{"name": "list_schedules", "arguments": map[string]any{}}},
		{Name: "tool_call", Arguments: map[string]any{"name": "list_terminals", "arguments": map[string]any{"workspaceId": "ws-bench"}}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := cs.CallTool(ctx, calls[i%len(calls)])
		if err != nil || res.IsError {
			b.Fatalf("tool_call failed: err=%v res=%+v", err, res)
		}
	}
}
