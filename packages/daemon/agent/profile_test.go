//go:build !js

package agent

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func saveProfile(t *testing.T, mgr *Manager, p protocol.AgentProfile) protocol.AgentProfile {
	t.Helper()
	saved, err := mgr.profiles.SaveProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestCreateFromProfile(t *testing.T) {
	mgr, sp, st := newOrchestrationManager(t)
	docs := protocol.McpServerConfig{Type: "http", URL: "https://docs.example.com/mcp"}
	profile := saveProfile(t, mgr, protocol.AgentProfile{
		Name: "Reviewer", Provider: "scripted", Model: "large", Mode: protocol.AgentModePlan, ThinkingOption: "high", SystemPrompt: "Review only.",
		McpServers: map[string]protocol.McpServerConfig{"docs": docs, "shared": docs}, ProviderOptions: map[string]any{"fast_mode": true},
	})
	shared := protocol.McpServerConfig{Type: "http", URL: "https://own.example.com/mcp"}
	a, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Prompt: "hi", Config: protocol.AgentConfig{
		ProfileID: "reviewer", SystemPrompt: "Focus on tests.", McpServers: map[string]protocol.McpServerConfig{"shared": shared},
		Rules: []protocol.AppliedRule{{ID: "r", Scope: "global", Body: "Write English.", Version: 1}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if a.ProfileID != profile.ID || a.ProfileName != "Reviewer" {
		t.Fatalf("snapshot names profile %q (%q)", a.ProfileID, a.ProfileName)
	}
	waitSettled(t, mgr, a.ID)
	check := func(mgr *Manager, sp *scriptedProvider) {
		t.Helper()
		reqs := sp.requestsFor(a.ID)
		if len(reqs) == 0 {
			t.Fatal("no turn ran")
		}
		r := reqs[len(reqs)-1]
		if r.SystemPrompt != "Review only.\n\nFocus on tests.\n\n<kaji-rule id=\"r\" version=\"1\">\nWrite English.\n</kaji-rule>" {
			t.Fatalf("system prompt %q", r.SystemPrompt)
		}
		if r.Model != "large" || r.Mode != protocol.AgentModePlan || r.ThinkingOption != "high" || r.Options["fast_mode"] != true {
			t.Fatalf("model %q, mode %q, thinking %q, options %v", r.Model, r.Mode, r.ThinkingOption, r.Options)
		}
		if len(r.McpServers) != 2 || r.McpServers["docs"].URL != docs.URL || r.McpServers["shared"].URL != shared.URL {
			t.Fatalf("mcp servers %+v", r.McpServers)
		}
	}
	check(mgr, sp)

	// Editing the profile leaves the agent as it was created, also after a restart.
	profile.SystemPrompt, profile.McpServers, profile.Name = "Rewrite everything.", nil, "Rewriter"
	saveProfile(t, mgr, profile)
	if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: a.ID, Text: "again"}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, a.ID)
	check(mgr, sp)
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	sp = newScriptedProvider()
	reg.Register(sp)
	restarted, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.SendMessage(protocol.SendAgentMessageRequest{AgentID: a.ID, Text: "once more"}); err != nil {
		t.Fatal(err)
	}
	if snap := waitSettled(t, restarted, a.ID); snap.ProfileName != "Reviewer" {
		t.Fatalf("restarted snapshot names profile %q", snap.ProfileName)
	}
	check(restarted, sp)
}

func TestCreateFromProfileKeepsWhatTheRequestSets(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	mgr.getRegistry().Register(&launchRecordingProvider{})
	profile := saveProfile(t, mgr, protocol.AgentProfile{Name: "Fast", Provider: "scripted", Model: "large", Mode: protocol.AgentModeFullAccess, ThinkingOption: "high", ProviderOptions: map[string]any{"fast_mode": true}})
	create := func(cfg protocol.AgentConfig) protocol.AgentSnapshot {
		t.Helper()
		cfg.ProfileID = profile.ID
		a, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := create(protocol.AgentConfig{Model: "small", Mode: protocol.AgentModePlan, ThinkingOption: "low"}); a.Provider != "scripted" || a.Model != "small" || a.Mode != protocol.AgentModePlan || a.ThinkingOption != "low" || a.ProviderOptions["fast_mode"] != true {
		t.Fatalf("overridden agent %+v", a)
	}
	// Options the composer left out were turned off there.
	if a := create(protocol.AgentConfig{Provider: "scripted"}); a.Model != "large" || a.ProviderOptions != nil {
		t.Fatalf("agent on the profile's provider: model %q, options %v", a.Model, a.ProviderOptions)
	}
	if a := create(protocol.AgentConfig{Provider: "recorder"}); a.Provider != "recorder" || a.Model != "" || a.ThinkingOption != "" || a.Mode != protocol.AgentModeFullAccess {
		t.Fatalf("agent on another provider %+v", a)
	}
}

func TestCreateFromUnknownProfile(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	saveProfile(t, mgr, protocol.AgentProfile{Name: "Reviewer", Provider: "scripted"})
	_, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{ProfileID: "Revewer"}})
	if err == nil || !strings.Contains(err.Error(), `"Revewer"`) || !strings.Contains(err.Error(), "Architect") || !strings.Contains(err.Error(), "Reviewer") {
		t.Fatalf("an unknown profile must name the available ones: %v", err)
	}
	if list := mgr.List("", true); len(list) != 0 {
		t.Fatalf("an agent was created anyway: %+v", list)
	}
}

func TestProfileModeStaysUnderTheCaller(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	full := saveProfile(t, mgr, protocol.AgentProfile{Name: "Full", Provider: "scripted", Mode: protocol.AgentModeFullAccess})
	plan := saveProfile(t, mgr, protocol.AgentProfile{Name: "Plan", Provider: "scripted", Mode: protocol.AgentModePlan})
	for _, c := range []struct{ caller, profile, want string }{
		{protocol.AgentModePlan, full.ID, protocol.AgentModePlan},
		{protocol.AgentModeDefault, full.ID, protocol.AgentModeDefault},
		{protocol.AgentModeAuto, full.ID, protocol.AgentModeAuto},
		{protocol.AgentModeFullAccess, full.ID, protocol.AgentModeFullAccess},
		{protocol.AgentModeDefault, plan.ID, protocol.AgentModePlan},
		{protocol.AgentModeFullAccess, plan.ID, protocol.AgentModePlan},
	} {
		parent, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "scripted", Mode: c.caller}})
		if err != nil {
			t.Fatal(err)
		}
		child, err := mgr.Create(protocol.CreateAgentRequest{CallerAgentID: parent.ID, Config: protocol.AgentConfig{ProfileID: c.profile}})
		if err != nil {
			t.Fatal(err)
		}
		if child.Mode != c.want {
			t.Errorf("a %s caller got a child in %s from profile %s, want %s", c.caller, child.Mode, c.profile, c.want)
		}
	}
}
