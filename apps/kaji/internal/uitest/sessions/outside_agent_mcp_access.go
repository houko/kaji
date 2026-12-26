//go:build !js

package sessions

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

// OutsideAgentMCPAccess connects an outside agent from the command center, copies its setup command, then finds and revokes the sign-in in Settings > Access.
func OutsideAgentMCPAccess(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 860)
	app.WaitFor("id:home-surface", 3*time.Second)

	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "mcp")
	app.Key("enter")
	app.WaitFor("id:mcp-client-dialog", 3*time.Second)
	app.WaitFor("id:mcp-client-preset-supervised", 3*time.Second)
	app.Type("id:mcp-client-name", "Claude Code on laptop")
	app.Press("id:mcp-client-preset-full")
	app.Press("id:mcp-client-days-90")
	app.Settle()
	app.Screenshot("outside-agent-mcp-access/after-connect-form")

	app.Press("id:mcp-client-create")
	app.WaitFor("id:mcp-client-result", 5*time.Second)
	app.WaitFor("id:mcp-client-command-claude", 3*time.Second)
	app.WaitFor("id:mcp-client-command-codex", 3*time.Second)
	app.WaitFor("id:mcp-client-command-generic", 3*time.Second)
	if app.Exists("id:mcp-client-insecure") {
		t.Fatal("a loopback endpoint must not show the plain http warning")
	}
	endpoint := "http://" + d.Addr() + "/mcp/sessions"
	// The setup lines quote the endpoint the way the shell needs it, so a plain loopback URL stays a bare word.
	shellEndpoint, err := syntax.Quote(endpoint, syntax.LangPOSIX)
	if err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(3*time.Second, func() bool { return slices.Contains(app.Texts(), endpoint) })
	app.Settle()
	app.Screenshot("outside-agent-mcp-access/after-connect-commands")

	app.Press("id:mcp-client-copy-claude")
	app.WaitUntil(3*time.Second, func() bool {
		return strings.HasPrefix(app.Clipboard, "claude mcp add --transport http kaji "+shellEndpoint+" --header 'Authorization: Bearer kji_mcp_")
	})
	app.Press("id:mcp-client-copy-codex")
	app.WaitUntil(3*time.Second, func() bool {
		return strings.Contains(app.Clipboard, "codex mcp add kaji --url "+shellEndpoint+" --bearer-token-env-var KAJI_MCP_TOKEN")
	})

	// The daemon holds the new principal with the chosen grant and lifetime.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	list, err := cl.ListPrincipals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.IndexFunc(list, func(p protocol.AccessPrincipal) bool { return p.Kind == protocol.PrincipalKindMCPClient })
	if idx < 0 {
		t.Fatalf("no MCP client principal: %+v", list)
	}
	p := list[idx]
	if p.Name != "Claude Code on laptop" || protocol.MCPClientPresetFor(p.Permissions) != protocol.MCPClientFull || p.ExpiresAt == nil || p.ExpiresAt.Sub(time.Now()) < 89*24*time.Hour {
		t.Fatalf("unexpected principal: %+v", p)
	}

	app.Press("id:mcp-client-done")
	app.WaitForGone("id:mcp-client-dialog", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "access")
	app.WaitFor("id:access-mcp-clients", 3*time.Second)
	app.WaitFor("id:access-mcp-client-"+p.ID, 3*time.Second)
	app.ScrollIntoView("id:access-mcp-client-" + p.ID)
	app.Settle()
	app.Screenshot("outside-agent-mcp-access/after-settings-access")

	app.Press("id:access-revoke-" + p.ID)
	app.WaitFor("id:access-revoke-ask-go", 3*time.Second)
	app.Press("id:access-revoke-ask-go")
	app.WaitForGone("id:access-mcp-client-"+p.ID, 5*time.Second)
	app.WaitFor("id:access-mcp-connect", 3*time.Second)
}
