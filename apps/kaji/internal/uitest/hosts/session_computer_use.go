//go:build !js

package hosts

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionHeader sends every MCP request as one session's, as the daemon's sessions do.
type sessionHeader struct{ id string }

func (h sessionHeader) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(mcp.SessionIDHeader, h.id)
	return http.DefaultTransport.RoundTrip(r)
}

func SessionComputerUseSettingsSwitch(t *testing.T) {
	ui, d, app, _ := startRemoteDesktopApp(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}, 1280, 820)
	ui.WaitFor("id:home-surface", 5*time.Second)
	ui.WaitUntil(5*time.Second, app.RemoteDesktop.Supported)

	// Settings > General: its own switch under remote control's, which shows the grants too.
	ui.Post(func() { app.OpenSetting("general.session-computer-use") })
	ui.WaitFor("id:settings-session-computer-use-switch", 5*time.Second)
	ui.WaitFor("text:Let sessions control this computer", 5*time.Second)
	ui.Press("id:settings-session-computer-use-switch")
	ui.WaitUntil(5*time.Second, func() bool { return d.Config().SessionComputerUse })
	if d.Config().RemoteDesktop {
		t.Fatal("computer use turned remote desktop on")
	}
	ui.WaitFor("text:Accessibility: mouse and keyboard", 5*time.Second)
	ui.Advance(2 * time.Second)
	ui.Settle()
	ui.Screenshot("session-computer-use-settings")
	ui.Press("id:settings-session-computer-use-switch")
	ui.WaitUntil(5*time.Second, func() bool { return !d.Config().SessionComputerUse })
	ui.WaitForGone("text:Accessibility: mouse and keyboard", 5*time.Second)
}

// SessionComputerUseShowsInTheDot has a session take a screenshot through the computer tools: the host's dot names it, and Disconnect shuts it out until computer use is turned off and on.
func SessionComputerUseShowsInTheDot(t *testing.T) {
	ui, d, app, _ := startRemoteDesktopApp(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, CanDockPanels: true}, 1280, 820)
	ui.WaitFor("id:home-surface", 5*time.Second)
	ui.WaitUntil(5*time.Second, app.RemoteDesktop.Supported)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientName: "test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SessionComputerUse = true
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Release helper"}})
	if err != nil {
		t.Fatal(err)
	}
	mcpURL := "http://" + strings.TrimSuffix(strings.TrimPrefix(d.WSURL(), "ws://"), "/ws") + "/mcp/sessions"
	session, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "session", Version: "1"}, nil).Connect(ctx, &sdkmcp.StreamableClientTransport{Endpoint: mcpURL, HTTPClient: &http.Client{Transport: sessionHeader{id: ag.ID}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	screenshot := func() *sdkmcp.CallToolResult {
		t.Helper()
		res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: "computer_screenshot"})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := screenshot(); res.IsError {
		t.Fatalf("screenshot: %+v", res.Content)
	}

	fixture.WaitState(t, ui, 5*time.Second, func() bool { return len(app.RemoteDesktop.ControlledBy()) == 1 })
	dot := remoteControlDotSurface(ui)
	if dot == nil {
		t.Fatal("no dot while a session operates the computer")
	}
	dot.Press("id:remote-control-dot-capsule")
	dot.WaitFor("text:Release helper is in control", 5*time.Second)
	dot.Screenshot("session-computer-use-dot")
	dot.Press("id:remote-control-dot-disconnect")
	fixture.WaitState(t, ui, 5*time.Second, func() bool { return len(app.RemoteDesktop.ControlledBy()) == 0 })

	if res := screenshot(); !res.IsError {
		t.Fatal("the session could still look at the screen after Disconnect")
	}
	cfg.SessionComputerUse = false
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	cfg.SessionComputerUse = true
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if res := screenshot(); res.IsError {
		t.Fatalf("after turning computer use off and on: %+v", res.Content)
	}
}
