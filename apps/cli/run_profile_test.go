//go:build !js

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/agentcmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIRunWithProfile(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_AGENT_ID", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	if _, err := cl.SaveProfile(t.Context(), protocol.AgentProfile{Name: "Planner", Provider: "demo", Model: "kaji-fast", Mode: protocol.AgentModePlan}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		return runCLI(t, append([]string{"--host", d.WSURL(), "-o", "json", "run", "--cwd", t.TempDir(), "--wait-timeout", "30s"}, args...)...)
	}
	started := func(args ...string) protocol.AgentSnapshot {
		t.Helper()
		out, err := run(args...)
		var res agentcmd.RunResult
		if err != nil || json.Unmarshal([]byte(out), &res) != nil || res.AgentID == "" {
			t.Fatalf("run: %v %s", err, out)
		}
		ag, err := cl.GetAgent(t.Context(), res.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		return ag
	}
	// The flags' own defaults do not override the profile; a flag that is given does.
	if ag := started("--profile", "planner", "hello"); ag.ProfileName != "Planner" || ag.Provider != "demo" || ag.Model != "kaji-fast" || ag.Mode != protocol.AgentModePlan {
		t.Fatalf("agent from the profile = %+v", ag)
	}
	if ag := started("--profile", "planner", "--mode", "default", "hello"); ag.ProfileName != "Planner" || ag.Mode != protocol.AgentModeDefault {
		t.Fatalf("agent with its own mode = %+v", ag)
	}
	if _, err := run("--profile", "plannr", "hello"); err == nil || !strings.Contains(err.Error(), "Planner") {
		t.Fatalf("an unknown profile must name the available ones: %v", err)
	}
}

func TestCLIRunInsideAnAgentTakesItsProvider(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	lead, err := cl.CreateAgent(t.Context(), protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", ThinkingOption: "high"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_AGENT_ID", lead.ID)
	t.Setenv("KAJI_HOST", d.WSURL())
	out, err := runCLI(t, "-o", "json", "run", "--wait-timeout", "30s", "hello")
	var res agentcmd.RunResult
	if err != nil || json.Unmarshal([]byte(out), &res) != nil {
		t.Fatalf("run: %v %s", err, out)
	}
	child, err := cl.GetAgent(t.Context(), res.AgentID)
	if err != nil || child.ParentAgentID != lead.ID || child.Model != "kaji-fast" || child.ThinkingOption != "high" {
		t.Fatalf("subagent = %+v, %v", child, err)
	}
}
