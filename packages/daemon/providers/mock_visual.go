//go:build !js

package providers

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoVisualHTML is the chart the demo provider publishes. It styles itself with the theme variables Kaji gives visuals and loads nothing.
const demoVisualHTML = `<!doctype html>
<html><head><meta charset="utf-8"><style>
body { margin: 0; padding: 16px 18px; font: 13px -apple-system, system-ui, sans-serif; background: var(--kaji-surface); color: var(--kaji-text); }
h2 { margin: 0 0 4px; font-size: 14px; }
p { margin: 0 0 14px; color: var(--kaji-muted); }
.row { display: grid; grid-template-columns: 92px 1fr 52px; align-items: center; gap: 10px; margin: 8px 0; }
.track { height: 14px; border-radius: 7px; background: var(--kaji-border); overflow: hidden; }
.bar { height: 100%; border-radius: 7px; background: var(--kaji-accent); }
.num { text-align: right; font-variant-numeric: tabular-nums; color: var(--kaji-muted); }
</style></head><body>
<h2>Test time by package</h2>
<p>Seconds per run, before and after caching fixtures</p>
<div class="row"><span>store</span><div class="track"><div class="bar" style="width: 88%"></div></div><span class="num">8.8 s</span></div>
<div class="row"><span>agent</span><div class="track"><div class="bar" style="width: 62%"></div></div><span class="num">6.2 s</span></div>
<div class="row"><span>server</span><div class="track"><div class="bar" style="width: 47%"></div></div><span class="num">4.7 s</span></div>
<div class="row"><span>mcp</span><div class="track"><div class="bar" style="width: 21%"></div></div><span class="num">2.1 s</span></div>
<div class="row"><span>protocol</span><div class="track"><div class="bar" style="width: 9%"></div></div><span class="num">0.9 s</span></div>
</body></html>`

// runDemoVisual publishes a demo chart into the agent's chat through the daemon's render_visual tool, as a real agent would, so visual replies can be explored offline. It does nothing when the Kaji tools are not injected.
func (m *MockProvider) runDemoVisual(ctx context.Context, req TurnRequest, sink EventSink) error {
	// "kaji" is the daemon's own MCP server (session.KajiMCPServerName), which this package cannot import.
	cfg, ok := req.McpServers["kaji"]
	if !ok || cfg.URL == "" {
		return nil
	}
	args := map[string]any{"title": "Test time by package", "html": demoVisualHTML, "height": 230}
	callID := "call-" + uuid.NewString()[:8]
	sink.OnToolCallStart(callID, "mcp__kaji__render_visual", &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"title": args["title"]}})
	output, err := callDemoTool(ctx, req.Cwd, cfg, "render_visual", args)
	status := protocol.ToolCallCompleted
	if err != nil {
		status, output = protocol.ToolCallFailed, err.Error()
	}
	sink.OnToolCallUpdate(callID, status, &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Output: output})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

// callDemoTool calls one tool on an MCP server and returns its text.
func callDemoTool(ctx context.Context, cwd string, cfg protocol.McpServerConfig, name string, args map[string]any) (string, error) {
	cs, err := connectMCPServer(ctx, cwd, cfg, nil)
	if err != nil {
		return "", err
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", err
	}
	text := ""
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			text += t.Text
		}
	}
	if res.IsError {
		return "", errors.New(text)
	}
	return text, nil
}
