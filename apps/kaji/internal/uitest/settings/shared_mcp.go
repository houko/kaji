//go:build !js

package settings

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SharedMcpServers adds an MCP server in Settings whose header names a secret, sees the test that follows saving list its tools and a session get it, adds a command that does not exist, and turns the first server off.
func SharedMcpServers(t *testing.T) {
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "docs", Version: "1"}, nil)
	for _, name := range []string{"search_docs", "read_page"} {
		sdkmcp.AddTool(srv, &sdkmcp.Tool{Name: name, Description: name}, func(context.Context, *sdkmcp.CallToolRequest, struct{}) (*sdkmcp.CallToolResult, any, error) {
			return &sdkmcp.CallToolResult{}, nil, nil
		})
	}
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return srv }, nil)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer docs-demo-7f3a9c" {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)

	app, d := fixture.StartTestApp(t, 1280, 900)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := cl.SetSecret(ctx, protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "DOCS_TOKEN", Value: "docs-demo-7f3a9c"}); err != nil {
		t.Fatal(err)
	}

	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "mcp")
	app.WaitFor("id:settings-mcp-empty", 5*time.Second)
	app.Press("id:settings-mcp-add")
	app.Type("id:settings-mcp-name", "docs")
	app.Type("id:settings-mcp-target", hs.URL)
	app.WaitFor("text:Headers, one per line", 3*time.Second)
	app.Type("id:settings-mcp-values", "Authorization Bearer")
	app.Press("id:settings-mcp-save")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:settings-mcp-problem").Text == "Each line needs a name and a value" })
	app.Clear("id:settings-mcp-values")
	app.Type("id:settings-mcp-values", "Authorization: Bearer ${DOCS_TOKEN}")
	app.Settle()
	app.Screenshot("shared-mcp/form")
	app.Press("id:settings-mcp-save")
	app.WaitFor("id:settings-mcp-row-docs >> text:Works, 2 tools", 15*time.Second)

	app.Press("id:settings-mcp-add")
	app.Type("id:settings-mcp-name", "notes")
	app.Type("id:settings-mcp-target", "notes-mcp --stdio")
	app.Press("id:settings-mcp-save")
	app.WaitFor("id:settings-mcp-row-notes >> text:/not found/", 15*time.Second)
	app.Settle()
	app.Screenshot("shared-mcp/list")

	// A session of any workspace gets the server without naming it.
	dir, err := os.MkdirTemp("/tmp", "shared-mcp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Docs", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil || ws.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	servers := func() (docs bool) {
		b, err := cl.SessionBrief(ctx, ws.Session.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range b.McpServers {
			docs = docs || s == "docs"
		}
		return docs
	}
	if !servers() {
		t.Fatal("the session does not get the shared server")
	}
	app.Press("id:settings-mcp-on-docs")
	app.WaitUntil(5*time.Second, func() bool { return !servers() })
}
