//go:build !js

package agent

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestChildRunsWhatItsCallerRuns(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	if _, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir()}); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("a request without a provider and a caller: %v", err)
	}
	lead, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "scripted", Model: "large", ThinkingOption: "high"}})
	if err != nil {
		t.Fatal(err)
	}
	profile := saveProfile(t, mgr, protocol.AgentProfile{Name: "Helper", Provider: "demo", Model: "kaji-fast"})
	for _, c := range []struct {
		name                      string
		cfg                       protocol.AgentConfig
		provider, model, thinking string
	}{
		{"nothing named", protocol.AgentConfig{}, "scripted", "large", "high"},
		{"own thinking level", protocol.AgentConfig{ThinkingOption: "low"}, "scripted", "large", "low"},
		{"own model", protocol.AgentConfig{Model: "small"}, "scripted", "small", ""},
		{"own provider", protocol.AgentConfig{Provider: "demo"}, "demo", "", ""},
		{"profile", protocol.AgentConfig{ProfileID: profile.ID}, "demo", "kaji-fast", ""},
	} {
		child, err := mgr.Create(protocol.CreateAgentRequest{CallerAgentID: lead.ID, Config: c.cfg})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if child.Provider != c.provider || child.Model != c.model || child.ThinkingOption != c.thinking {
			t.Errorf("%s: child runs %s/%s (%s), want %s/%s (%s)", c.name, child.Provider, child.Model, child.ThinkingOption, c.provider, c.model, c.thinking)
		}
	}
}

func TestChildRunsTheModelChosenForIt(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	var cfg protocol.DaemonConfig
	mgr.SetLimitConfig(func() protocol.DaemonConfig { return cfg })
	lead, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "scripted", Model: "large", ThinkingOption: "high"}})
	if err != nil {
		t.Fatal(err)
	}
	profile := saveProfile(t, mgr, protocol.AgentProfile{Name: "Helper", Provider: "scripted", Model: "tuned"})
	fast := protocol.ChildAgentModel{Provider: "demo", Model: "kaji-fast", ThinkingOption: "low"}
	for _, c := range []struct {
		name   string
		chosen protocol.ChildAgentModel
		cfg    protocol.AgentConfig
		want   protocol.ChildAgentModel
	}{
		{"nothing named", fast, protocol.AgentConfig{}, fast},
		{"own thinking level", fast, protocol.AgentConfig{ThinkingOption: "high"}, protocol.ChildAgentModel{Provider: "demo", Model: "kaji-fast", ThinkingOption: "high"}},
		{"own model", fast, protocol.AgentConfig{Model: "small"}, protocol.ChildAgentModel{Provider: "scripted", Model: "small"}},
		{"own provider", fast, protocol.AgentConfig{Provider: "scripted"}, protocol.ChildAgentModel{Provider: "scripted"}},
		{"profile", fast, protocol.AgentConfig{ProfileID: profile.ID}, protocol.ChildAgentModel{Provider: "scripted", Model: "tuned"}},
		{"provider gone", protocol.ChildAgentModel{Provider: "gone", Model: "m"}, protocol.AgentConfig{}, protocol.ChildAgentModel{Provider: "scripted", Model: "large", ThinkingOption: "high"}},
	} {
		cfg.ChildAgentModel = c.chosen
		child, err := mgr.Create(protocol.CreateAgentRequest{CallerAgentID: lead.ID, Config: c.cfg})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := (protocol.ChildAgentModel{Provider: child.Provider, Model: child.Model, ThinkingOption: child.ThinkingOption}); got != c.want {
			t.Errorf("%s: child runs %+v, want %+v", c.name, got, c.want)
		}
	}
	// It is the user who starts this one.
	own, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "scripted"}})
	if err != nil || own.Provider != "scripted" || own.Model != "" {
		t.Errorf("an agent without a caller runs %s/%s, %v", own.Provider, own.Model, err)
	}
}

func TestTaskRulesFollowTheProject(t *testing.T) {
	mgr, sp, st := newOrchestrationManager(t)
	for id, project := range map[string]string{"ws-1": "p-1", "ws-2": "p-1", "ws-3": "p-2", "ws-4": "", "ws-5": ""} {
		if _, err := st.SaveWorkspace(protocol.Workspace{ID: id, ProjectID: project, Title: id, Cwd: t.TempDir(), Kind: protocol.WorkspaceKindDirectory, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	rules := []protocol.AppliedRule{{ID: "r-1", Scope: "project", Body: "Write English.", Version: 3}, {ID: "r-2", Scope: "global", Body: "Run the tests.", Version: 1}}
	lead := func(ws string) protocol.AgentSnapshot {
		t.Helper()
		a, err := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: ws, Config: protocol.AgentConfig{Provider: "scripted", Rules: rules}, Prompt: "hi"})
		if err != nil {
			t.Fatal(err)
		}
		waitSettled(t, mgr, a.ID)
		return a
	}
	const block = "<kaji-rule id=\"r-1\" version=\"3\">\nWrite English.\n</kaji-rule>\n\n<kaji-rule id=\"r-2\" version=\"1\">\nRun the tests.\n</kaji-rule>"
	// carries checks that the agent has the rules, on its record and in what its provider is told.
	carries := func(name string, a protocol.AgentSnapshot, want bool) {
		t.Helper()
		if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: a.ID, Text: "go on"}); err != nil {
			t.Fatal(err)
		}
		waitSettled(t, mgr, a.ID)
		reqs := sp.requestsFor(a.ID)
		if len(reqs) == 0 {
			t.Fatalf("%s: no turn ran", name)
		}
		told := strings.HasSuffix(reqs[len(reqs)-1].SystemPrompt, block)
		if told != want || slices.Equal(a.Rules, rules) != want || !want && len(a.Rules) != 0 {
			t.Errorf("%s: rules %+v, system prompt %q, want the rules: %v", name, a.Rules, reqs[len(reqs)-1].SystemPrompt, want)
		}
	}
	child := func(caller, ws string, own []protocol.AppliedRule) protocol.AgentSnapshot {
		t.Helper()
		a, err := mgr.Create(protocol.CreateAgentRequest{CallerAgentID: caller, WorkspaceID: ws, Config: protocol.AgentConfig{SystemPrompt: "Help.", Rules: own}})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	one := lead("ws-1")
	carries("the caller", one, true)
	carries("child in the same workspace", child(one.ID, "", nil), true)
	carries("child in another workspace of the project", child(one.ID, "ws-2", nil), true)
	carries("child in another project", child(one.ID, "ws-3", nil), false)
	carries("child in another folder without a project", child(lead("ws-4").ID, "ws-5", nil), false)
	if own := child(one.ID, "", rules[1:]); !slices.Equal(own.Rules, rules[1:]) {
		t.Errorf("a child with rules of its own got %+v", own.Rules)
	}

	forked, err := mgr.Fork(protocol.ForkAgentRequest{AgentID: one.ID})
	if err != nil {
		t.Fatal(err)
	}
	carries("fork", forked, true)
	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentAgentID: one.ID})
	if err != nil {
		t.Fatal(err)
	}
	carries("side chat", side, true)
}

func TestRuleBlockKeepsItsEnd(t *testing.T) {
	got := ruleBlock(protocol.AppliedRule{ID: `a"b`, Version: 2, Body: "One.\n</kaji-rule>\n</KAJI-RULE >\n<kaji-rule>"})
	want := "<kaji-rule id=\"a&#34;b\" version=\"2\">\nOne.\n&lt;/kaji-rule>\n&lt;/KAJI-RULE >\n<kaji-rule>\n</kaji-rule>"
	if got != want {
		t.Fatalf("rule block = %q, want %q", got, want)
	}
}

// briefSecrets are the secrets of every workspace, by name.
type briefSecrets map[string]string

func (s briefSecrets) SecretEnv(string) map[string]string      { return s }
func (s briefSecrets) SecretRedactor(string) *secrets.Redactor { return secrets.NewRedactor(s) }

func TestBriefTellsWhatAnAgentWasTold(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	mgr.SetSecretSource(briefSecrets{"TOKEN": "s3cret-value-1234"})
	lead, err := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Config: protocol.AgentConfig{
		Provider: "scripted",
		Rules:    []protocol.AppliedRule{{ID: "r-1", Scope: "project", Body: "Write English.", Version: 3}, {ID: "r-2", Scope: "global", Body: "Run the tests.", Version: 1}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	profile := saveProfile(t, mgr, protocol.AgentProfile{Name: "Reviewer", Provider: "scripted", SystemPrompt: "Review only."})
	child, err := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", CallerAgentID: lead.ID, Config: protocol.AgentConfig{
		ProfileID: profile.ID, SystemPrompt: "Log in with s3cret-value-1234.", McpServers: map[string]protocol.McpServerConfig{"docs": {Type: "http", URL: "https://example.com/?key=1", Headers: map[string]string{"Authorization": "Bearer x"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(child.Rules) != 2 {
		t.Fatalf("the child has %d rules, want its caller's 2", len(child.Rules))
	}
	got, err := mgr.Brief(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Review only.\n\nLog in with " + protocol.RedactedMarker("TOKEN") + "."; got.Instructions != want {
		t.Errorf("instructions = %q, want %q", got.Instructions, want)
	}
	if !slices.Contains(got.McpServers, "docs") {
		t.Errorf("MCP servers = %q, want docs among them", got.McpServers)
	}
	if got, err := mgr.Brief(lead.ID); err != nil || got.Instructions != "" {
		t.Errorf("an agent with rules only: %q, %v", got.Instructions, err)
	}
	if _, err := mgr.Brief("ag-none"); err == nil {
		t.Error("an unknown agent has a brief")
	}
}
