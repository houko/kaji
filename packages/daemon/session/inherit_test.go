//go:build !js

package session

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
	if _, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir()}); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("a request without a provider and a caller: %v", err)
	}
	lead, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Model: "large", ThinkingOption: "high"}})
	if err != nil {
		t.Fatal(err)
	}
	profile := saveProfile(t, mgr, protocol.SessionProfile{Name: "Helper", Provider: "demo", Model: "kaji-fast"})
	for _, c := range []struct {
		name                      string
		cfg                       protocol.SessionConfig
		provider, model, thinking string
	}{
		{"nothing named", protocol.SessionConfig{}, "scripted", "large", "high"},
		{"own thinking level", protocol.SessionConfig{ThinkingOption: "low"}, "scripted", "large", "low"},
		{"own model", protocol.SessionConfig{Model: "small"}, "scripted", "small", ""},
		{"own provider", protocol.SessionConfig{Provider: "demo"}, "demo", "", ""},
		{"profile", protocol.SessionConfig{ProfileID: profile.ID}, "demo", "kaji-fast", ""},
	} {
		child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: lead.ID, Config: c.cfg})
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
	lead, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Model: "large", ThinkingOption: "high"}})
	if err != nil {
		t.Fatal(err)
	}
	profile := saveProfile(t, mgr, protocol.SessionProfile{Name: "Helper", Provider: "scripted", Model: "tuned"})
	fast := protocol.ChildSessionModel{Provider: "demo", Model: "kaji-fast", ThinkingOption: "low"}
	for _, c := range []struct {
		name   string
		chosen protocol.ChildSessionModel
		cfg    protocol.SessionConfig
		want   protocol.ChildSessionModel
	}{
		{"nothing named", fast, protocol.SessionConfig{}, fast},
		{"own thinking level", fast, protocol.SessionConfig{ThinkingOption: "high"}, protocol.ChildSessionModel{Provider: "demo", Model: "kaji-fast", ThinkingOption: "high"}},
		{"own model", fast, protocol.SessionConfig{Model: "small"}, protocol.ChildSessionModel{Provider: "scripted", Model: "small"}},
		{"own provider", fast, protocol.SessionConfig{Provider: "scripted"}, protocol.ChildSessionModel{Provider: "scripted"}},
		{"profile", fast, protocol.SessionConfig{ProfileID: profile.ID}, protocol.ChildSessionModel{Provider: "scripted", Model: "tuned"}},
		{"provider gone", protocol.ChildSessionModel{Provider: "gone", Model: "m"}, protocol.SessionConfig{}, protocol.ChildSessionModel{Provider: "scripted", Model: "large", ThinkingOption: "high"}},
	} {
		cfg.ChildSessionModel = c.chosen
		child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: lead.ID, Config: c.cfg})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := (protocol.ChildSessionModel{Provider: child.Provider, Model: child.Model, ThinkingOption: child.ThinkingOption}); got != c.want {
			t.Errorf("%s: child runs %+v, want %+v", c.name, got, c.want)
		}
	}
	// It is the user who starts this one.
	own, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil || own.Provider != "scripted" || own.Model != "" {
		t.Errorf("a session without a caller runs %s/%s, %v", own.Provider, own.Model, err)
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
	lead := func(ws string) protocol.SessionSnapshot {
		t.Helper()
		a, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: ws, Config: protocol.SessionConfig{Provider: "scripted", Rules: rules}, Prompt: "hi"})
		if err != nil {
			t.Fatal(err)
		}
		waitSettled(t, mgr, a.ID)
		return a
	}
	const block = "<kaji-rule id=\"r-1\" version=\"3\">\nWrite English.\n</kaji-rule>\n\n<kaji-rule id=\"r-2\" version=\"1\">\nRun the tests.\n</kaji-rule>"
	// carries checks that the session has the rules, on its record and in what its provider is told.
	carries := func(name string, a protocol.SessionSnapshot, want bool) {
		t.Helper()
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: a.ID, Text: "go on"}); err != nil {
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
	child := func(caller, ws string, own []protocol.AppliedRule) protocol.SessionSnapshot {
		t.Helper()
		a, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: caller, WorkspaceID: ws, Config: protocol.SessionConfig{SystemPrompt: "Help.", Rules: own}})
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

	forked, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: one.ID})
	if err != nil {
		t.Fatal(err)
	}
	carries("fork", forked, true)
	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: one.ID})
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

func TestBriefTellsWhatAnSessionWasTold(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	mgr.SetSecretSource(briefSecrets{"TOKEN": "s3cret-value-1234"})
	lead, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Config: protocol.SessionConfig{
		Provider: "scripted",
		Rules:    []protocol.AppliedRule{{ID: "r-1", Scope: "project", Body: "Write English.", Version: 3}, {ID: "r-2", Scope: "global", Body: "Run the tests.", Version: 1}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	profile := saveProfile(t, mgr, protocol.SessionProfile{Name: "Reviewer", Provider: "scripted", SystemPrompt: "Review only."})
	child, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws", CallerSessionID: lead.ID, Config: protocol.SessionConfig{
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
		t.Errorf("a session with rules only: %q, %v", got.Instructions, err)
	}
	if _, err := mgr.Brief("se-none"); err == nil {
		t.Error("an unknown session has a brief")
	}
}
