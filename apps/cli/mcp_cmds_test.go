//go:build !js

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/mcp/signintest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIManagesSharedMcpServers(t *testing.T) {
	d := startCLIDaemon(t)
	list := func() []protocol.SharedMcpServer {
		return cliJSON[[]protocol.SharedMcpServer](t, d.Addr(), "mcp", "ls")
	}

	runCLICapture(t, d.Addr(), "mcp", "add", "docs", "https://example.com/mcp", "--header", "Authorization: Bearer ${DOCS_TOKEN}")
	runCLICapture(t, d.Addr(), "mcp", "add", "browser", "--env", "HEADLESS=1", "--", "npx", "-y", "@playwright/mcp")
	got := list()
	if len(got) != 2 || got[0].Name != "browser" || got[1].Name != "docs" {
		t.Fatalf("servers = %+v", got)
	}
	if c := got[0].Config; c.Type != "stdio" || c.Command != "npx" || strings.Join(c.Args, " ") != "-y @playwright/mcp" || c.Env["HEADLESS"] != "1" {
		t.Errorf("command server = %+v", c)
	}
	if c := got[1].Config; c.Type != "http" || c.Headers["Authorization"] != "Bearer ${DOCS_TOKEN}" {
		t.Errorf("URL server = %+v", c)
	}
	if out, err := runCLI(t, "--host", d.WSURL(), "mcp", "ls"); err != nil || !strings.Contains(out, "npx -y @playwright/mcp") {
		t.Errorf("mcp ls = %q, %v", out, err)
	}

	runCLICapture(t, d.Addr(), "mcp", "disable", "docs")
	if got := list(); !got[1].Disabled || got[1].Config.Headers["Authorization"] == "" {
		t.Errorf("after disable: %+v", got[1])
	}
	runCLICapture(t, d.Addr(), "mcp", "enable", "docs")
	if got := list(); got[1].Disabled {
		t.Error("enable left the server off")
	}
	if err := runCLIError(d.Addr(), "mcp", "test", "docs"); err == nil || !strings.Contains(err.Error(), "DOCS_TOKEN") {
		t.Errorf("testing a server without its secret: %v", err)
	}

	remote := signintest.Start(t)
	runCLICapture(t, d.Addr(), "mcp", "add", "wiki", remote.MCPURL())
	if err := runCLIError(d.Addr(), "mcp", "test", "wiki"); err == nil || !strings.Contains(err.Error(), "kaji mcp login wiki") {
		t.Errorf("testing a server that asks for a sign-in: %v", err)
	}
	if err := runCLIError(d.Addr(), "mcp", "login", "browser"); err == nil || !strings.Contains(err.Error(), "URL") {
		t.Errorf("signing in to a command: %v", err)
	}
	runCLICapture(t, d.Addr(), "mcp", "logout", "wiki")
	runCLICapture(t, d.Addr(), "mcp", "rm", "wiki")

	file := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(file, []byte(`{"mcpServers": {"notes": {"command": "notes-mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runCLICapture(t, d.Addr(), "mcp", "import", file)
	if got := list(); len(got) != 3 || got[2].Name != "notes" {
		t.Errorf("after import: %+v", got)
	}
	runCLICapture(t, d.Addr(), "mcp", "rm", "notes")
	for want, args := range map[string][]string{
		"no daemon MCP server": {"mcp", "rm", "notes"},
		"--header is for":      {"mcp", "add", "x", "--header", "A: b", "--", "cmd"},
		"--env takes":          {"mcp", "add", "x", "--env", "SECRET", "--", "cmd"},
		"kaji":                 {"mcp", "add", "kaji", "https://example.com"},
	} {
		if err := runCLIError(d.Addr(), args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("kaji %v: %v, want %q", args, err, want)
		}
	}
}
