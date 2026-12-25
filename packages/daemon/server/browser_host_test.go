//go:build !js

package server_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const browserTestTab = "33333333-3333-4333-8333-333333333333"

func toolText(res *sdkmcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*sdkmcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func TestBrowserToolsEndToEnd(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("daemon start failed: %v", err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// A UI client that hosts one tab and answers like Kaji Desktop does.
	var hostCl *client.Client
	var mu sync.Mutex
	var seen []protocol.BrowserAutomationRequest
	hostCl = client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnBrowserAutomation: func(req protocol.BrowserAutomationRequest) {
			mu.Lock()
			seen = append(seen, req)
			mu.Unlock()
			var resp protocol.BrowserAutomationResponse
			switch req.Command.Command {
			case protocol.BrowserCmdNewTab:
				resp = protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: req.Command.Command, BrowserID: browserTestTab, WorkspaceID: "ws-1", URL: req.Command.URL})
			case protocol.BrowserCmdSnapshot:
				resp = protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{
					Command: req.Command.Command, BrowserID: req.Command.BrowserID, URL: "http://localhost:3000/", Title: "Demo",
					Format: "aria-yaml", Snapshot: `- button "Sign in" [ref=@e1]`, Stats: &protocol.BrowserSnapshotStats{NodeCount: 2, RefCount: 1},
				})
			case protocol.BrowserCmdScreenshot:
				resp = protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: req.Command.Command, BrowserID: req.Command.BrowserID, MimeType: "image/png", DataBase64: "iVBORw0KGgo=", Width: 1, Height: 1})
			default:
				resp = protocol.BrowserFailure(req.RequestID, protocol.BrowserErrStaleRef, "stale", false)
			}
			go func() { _ = hostCl.SendBrowserAutomationResponse(context.Background(), resp) }()
		},
	})
	if err := hostCl.Connect(ctx); err != nil {
		t.Fatalf("host connect failed: %v", err)
	}
	reg, err := hostCl.RegisterBrowserHost(ctx, protocol.BrowserHostRegistration{HostKind: "Kaji Desktop", Label: "Test Mac · Kaji (abcd)", InstanceID: "inst-1", SupportedCommands: protocol.BrowserAutomationCommandNames})
	if err != nil || reg.BrowserHostID == "" {
		t.Fatalf("register host: %+v %v", reg, err)
	}

	mcpURL := "http://" + strings.TrimSuffix(strings.TrimPrefix(d.WSURL(), "ws://"), "/ws") + "/mcp/sessions"
	session, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "browser-test", Version: "1"}, nil).Connect(ctx, &sdkmcp.StreamableClientTransport{Endpoint: mcpURL}, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	defer session.Close()
	call := func(name string, args map[string]any) *sdkmcp.CallToolResult {
		t.Helper()
		res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"browser_list_hosts", "browser_list_tabs", "browser_new_tab", "browser_close_tab", "browser_resize", "browser_snapshot", "browser_screenshot", "browser_logs", "browser_wait", "browser_click", "browser_fill", "browser_type", "browser_keypress", "browser_hover", "browser_select", "browser_drag", "browser_upload", "browser_scroll", "browser_navigate", "browser_back", "browser_forward", "browser_reload", "browser_evaluate"} {
		if !names[want] {
			t.Errorf("tool %s is not registered", want)
		}
	}

	// Browser tools are off until the daemon setting enables them.
	if res := call("browser_list_hosts", nil); !res.IsError || !strings.Contains(toolText(res), "disabled") {
		t.Fatalf("want disabled error, got %q", toolText(res))
	}
	cfg, err := hostCl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.BrowserTools = true
	if _, err := hostCl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	if res := call("browser_list_hosts", nil); res.IsError || !strings.Contains(toolText(res), "Test Mac · Kaji (abcd) ("+reg.BrowserHostID+")") {
		t.Fatalf("list hosts: %q", toolText(res))
	}
	res := call("browser_new_tab", map[string]any{"url": "localhost:3000"})
	if res.IsError || !strings.Contains(toolText(res), "browserId="+browserTestTab) || !strings.Contains(toolText(res), "url=http://localhost:3000") {
		t.Fatalf("new tab: %q", toolText(res))
	}
	res = call("browser_snapshot", map[string]any{"browserId": browserTestTab})
	if res.IsError || !strings.Contains(toolText(res), `button "Sign in" [ref=@e1]`) || !strings.Contains(toolText(res), "1 ref") {
		t.Fatalf("snapshot: %q", toolText(res))
	}
	res = call("browser_screenshot", map[string]any{"browserId": browserTestTab})
	if res.IsError || len(res.Content) != 2 {
		t.Fatalf("screenshot should return text and image content: %+v", res.Content)
	}
	if img, ok := res.Content[1].(*sdkmcp.ImageContent); !ok || img.MIMEType != "image/png" || len(img.Data) == 0 {
		t.Fatalf("screenshot image content: %+v", res.Content[1])
	}
	res = call("browser_click", map[string]any{"browserId": browserTestTab, "ref": "@e1"})
	if !res.IsError || !strings.Contains(toolText(res), "stale") {
		t.Fatalf("click should report the stale ref: %q", toolText(res))
	}
	res = call("browser_navigate", map[string]any{"browserId": browserTestTab, "url": "javascript:alert(1)"})
	if !res.IsError || !strings.Contains(toolText(res), "http/https") {
		t.Fatalf("non-http navigation must be refused: %q", toolText(res))
	}
	res = call("browser_upload", map[string]any{"browserId": browserTestTab, "ref": "@e1", "filePaths": []string{"/etc/hosts"}})
	if !res.IsError || !strings.Contains(toolText(res), "workspace") {
		t.Fatalf("upload without a session workspace must be refused: %q", toolText(res))
	}

	mu.Lock()
	n := len(seen)
	mu.Unlock()
	if n != 4 {
		t.Fatalf("host should have received new_tab, snapshot, screenshot and click, got %d requests", n)
	}

	// Closing the host's connection strands its tab.
	_ = hostCl.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		res = call("browser_snapshot", map[string]any{"browserId": browserTestTab})
		if strings.Contains(toolText(res), "disconnected") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("snapshot after disconnect: %q", toolText(res))
}
