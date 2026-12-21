//go:build !js

package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type bearerTransport struct {
	token string
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func connectAgentMCP(ctx context.Context, endpoint, token string) (*sdkmcp.ClientSession, error) {
	transport := &sdkmcp.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: &http.Client{Transport: bearerTransport{token: token}},
		MaxRetries: -1,
	}
	return sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, transport, nil)
}

func TestAgentMCPEndpointAuthenticatesCallerToken(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.cfgMgr.SetPassword("hunter2"); err != nil {
		t.Fatal(err)
	}
	ag, err := d.agents.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	base := "http://" + d.Addr() + "/mcp/agents"

	cs, err := connectAgentMCP(ctx, base+"?callerAgentId="+ag.ID, d.agents.AgentToken(ag.ID))
	if err != nil {
		t.Fatalf("agent token rejected: %v", err)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range tools.Tools {
		if tool.Name == "create_agent" {
			found = strings.Contains(tool.Description, "subagent")
		}
	}
	if !found {
		t.Fatal("agent session should receive the caller-scoped create_agent tool")
	}
	cs.Close()

	if _, err := connectAgentMCP(ctx, base+"?callerAgentId="+ag.ID, "forged"); err == nil {
		t.Fatal("a forged agent token must be rejected")
	}
	if _, err := connectAgentMCP(ctx, base, ""); err == nil {
		t.Fatal("an external client without the daemon password must be rejected")
	}
	ext, err := connectAgentMCP(ctx, base, "hunter2")
	if err != nil {
		t.Fatalf("daemon password rejected: %v", err)
	}
	ext.Close()
}

func TestRuntimeToolsPointAtListenAddress(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:6767": "127.0.0.1:6767",
		"0.0.0.0:6767":   "127.0.0.1:6767",
		"[::]:6767":      "[::1]:6767",
		":6767":          "127.0.0.1:6767",
	}
	for in, want := range cases {
		if got := loopbackAddr(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}
