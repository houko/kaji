//go:build !js

package metadata

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestExtractJSON(t *testing.T) {
	cases := map[string]string{
		"```json\n{\"message\":\"Fix bug\"}\n```":                `{"message":"Fix bug"}`,
		"Sure! Here it is: {\"a\":\"}{\"} trailing words":        `{"a":"}{"}`,
		"noise {not json} then {\"title\":\"x\",\"body\":\"y\"}": `{"title":"x","body":"y"}`,
		"  plain text  ": "plain text",
	}
	for in, want := range cases {
		if got := ExtractJSON(in); got != want {
			t.Errorf("ExtractJSON(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGenerateRetriesWithValidationErrors(t *testing.T) {
	var prompts []string
	replies := []string{"not json at all", `{"message":""}`, `{"message":"Add metadata generation"}`}
	caller := func(_ context.Context, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		r := replies[0]
		replies = replies[1:]
		return r, nil
	}
	out, err := Generate(context.Background(), caller, "Describe it.", commitMessageSchema, validateCommitMessage, 2)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if out.Message != "Add metadata generation" {
		t.Fatalf("message = %q", out.Message)
	}
	if len(prompts) != 3 {
		t.Fatalf("expected 3 prompts, got %d", len(prompts))
	}
	if !strings.Contains(prompts[0], "You must respond with JSON only") || !strings.Contains(prompts[0], `"maxLength": 72`) {
		t.Fatalf("base prompt lacks schema: %s", prompts[0])
	}
	if !strings.Contains(prompts[1], "Invalid JSON") || !strings.Contains(prompts[2], "message: must contain at least 1") {
		t.Fatalf("retry prompts lack validation errors:\n%s\n---\n%s", prompts[1], prompts[2])
	}
}

func TestGenerateGivesUpAfterMaxRetries(t *testing.T) {
	calls := 0
	caller := func(context.Context, string) (string, error) { calls++; return `{"message":""}`, nil }
	_, err := Generate(context.Background(), caller, "x", commitMessageSchema, validateCommitMessage, 2)
	var re *ResponseError
	if !errors.As(err, &re) || calls != 3 || !IsGenerationFailure(err) {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func snapshot(id string, status protocol.ProviderStatus, models ...protocol.AgentModelDefinition) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: id, Status: status, Enabled: true, Models: models}
}

func TestResolveCandidatesAutomatic(t *testing.T) {
	low := []protocol.AgentSelectOption{{ID: "low"}, {ID: "medium"}}
	snaps := []protocol.ProviderSnapshotEntry{
		snapshot("claude", protocol.ProviderStatusUnavailable, protocol.AgentModelDefinition{ID: "claude-haiku-4-5", Label: "Claude Haiku 4.5"}),
		snapshot("opencode", protocol.ProviderStatusReady, protocol.AgentModelDefinition{ID: "anthropic/claude-haiku", Label: "Haiku"}),
		snapshot("codex", protocol.ProviderStatusReady,
			protocol.AgentModelDefinition{ID: "gpt-6.3-astra", IsDefault: true, ThinkingOptions: low, DefaultThinkingOptionID: "medium"},
			protocol.AgentModelDefinition{ID: "gpt-6-luna", ThinkingOptions: low, DefaultThinkingOptionID: "medium"},
		),
		snapshot("demo", protocol.ProviderStatusReady, protocol.AgentModelDefinition{ID: "haiku-demo"}),
	}
	got := ResolveCandidates(snaps, protocol.MetadataGenerationConfig{}, &Candidate{Provider: "codex"})
	want := []Candidate{
		{Provider: "opencode", Model: "anthropic/claude-haiku"},
		{Provider: "codex", Model: "gpt-6-luna", ThinkingOptionID: "low"},
		{Provider: "codex", Model: "gpt-6.3-astra", ThinkingOptionID: "medium"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidate %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	if c := ResolveCandidates(snaps, protocol.MetadataGenerationConfig{}, &Candidate{Provider: "demo"}); len(c) != 2 {
		t.Fatalf("demo selection must be ignored, got %+v", c)
	}
	dup := ResolveCandidates(snaps, protocol.MetadataGenerationConfig{}, &Candidate{Provider: "opencode", Model: "anthropic/claude-haiku"})
	if len(dup) != 2 {
		t.Fatalf("duplicates must be removed, got %+v", dup)
	}
}

func TestResolveCandidatesManual(t *testing.T) {
	snaps := []protocol.ProviderSnapshotEntry{
		snapshot("claude", protocol.ProviderStatusReady,
			protocol.AgentModelDefinition{ID: "claude-sonnet-4-6", IsDefault: true, DefaultThinkingOptionID: "medium", ThinkingOptions: []protocol.AgentSelectOption{{ID: "low"}, {ID: "medium"}}},
			protocol.AgentModelDefinition{ID: "claude-haiku-4-5"},
		),
	}
	cfg := protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{
		{Provider: "claude", ThinkingOptionID: "low"},
		{Provider: "missing", Model: "x"},
	}}
	got := ResolveCandidates(snaps, cfg, &Candidate{Provider: "claude", Model: "claude-haiku-4-5"})
	want := []Candidate{{Provider: "claude", Model: "claude-sonnet-4-6", ThinkingOptionID: "low"}, {Provider: "missing", Model: "x"}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("manual mode must use only the configured list, got %+v", got)
	}
}

func TestResolveCandidatesManualOnlyEnv(t *testing.T) {
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	snaps := []protocol.ProviderSnapshotEntry{
		snapshot("claude", protocol.ProviderStatusReady, protocol.AgentModelDefinition{ID: "claude-haiku-4-5", IsDefault: true}),
	}
	if got := ResolveCandidates(snaps, protocol.MetadataGenerationConfig{}, &Candidate{Provider: "claude"}); len(got) != 0 {
		t.Fatalf("Automatic mode picked %+v with KAJI_METADATA_GENERATION=manual", got)
	}
	cfg := protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "claude"}}}
	if got := ResolveCandidates(snaps, cfg, nil); len(got) != 1 || got[0].Provider != "claude" {
		t.Fatalf("a Manual list must still resolve with KAJI_METADATA_GENERATION=manual, got %+v", got)
	}
}

func TestBuildMetadataPromptOverrides(t *testing.T) {
	opts := PromptOptions{
		Contract:         "CONTRACT",
		Styles:           []StyleSection{{Key: StyleCommitMessage, Default: "DEFAULT STYLE"}},
		HostInstructions: "Write in Japanese.",
		After:            "AFTER",
	}
	plain := BuildMetadataPrompt(opts)
	if !strings.Contains(plain, "DEFAULT STYLE") || !strings.Contains(plain, "Additional instructions:\nWrite in Japanese.") {
		t.Fatalf("plain prompt: %s", plain)
	}
	opts.Project = ProjectInstructions{StyleCommitMessage: "Follow Conventional Commits."}
	over := BuildMetadataPrompt(opts)
	if strings.Contains(over, "DEFAULT STYLE") || !strings.Contains(over, "Follow Conventional Commits.") || !strings.Contains(over, "Additional host instructions") {
		t.Fatalf("override prompt: %s", over)
	}
	if !strings.HasPrefix(over, "CONTRACT") || !strings.HasSuffix(over, "AFTER") {
		t.Fatalf("contract/after order: %s", over)
	}
}

func TestPullRequestPromptFollowsTemplate(t *testing.T) {
	diff := git.MetadataDiff{Files: []git.DiffStat{{Change: "M", Path: "fuel.go", Additions: 2}}, Patch: "+gauge"}
	if plain := PullRequestPrompt(diff, "", nil, " \n"); strings.Contains(plain, "<pull-request-template>") {
		t.Fatalf("a blank template adds nothing: %s", plain)
	}
	got := PullRequestPrompt(diff, "Write in Japanese.", nil, "## Summary\n\n## Testing\n- [ ] unit\n")
	tmpl := strings.Index(got, "<pull-request-template>\n## Summary\n\n## Testing\n- [ ] unit\n</pull-request-template>")
	host, patch := strings.Index(got, "Write in Japanese."), strings.Index(got, "+gauge")
	if tmpl < 0 || host < 0 || patch < 0 || !(host < tmpl && tmpl < patch) {
		t.Fatalf("template block missing or out of order: %s", got)
	}
}

func TestReadProjectInstructions(t *testing.T) {
	dir := t.TempDir()
	if got := ReadProjectInstructions(dir); len(got) != 0 {
		t.Fatalf("expected none, got %v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte("metadataGeneration:\n  branchName:\n    instructions: Use <type>/<desc>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadProjectInstructions(dir); got[StyleBranchName] != "Use <type>/<desc>" {
		t.Fatalf("kaji.yaml: %v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "paseo.json"), []byte(`{"metadataGeneration":{"title":{"instructions":"Few words"},"pullRequest":{"instructions":"Add Testing"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ReadProjectInstructions(dir)
	if got[StyleTitle] != "Few words" || got[StylePullRequest] != "Add Testing" || got[StyleBranchName] != "" {
		t.Fatalf("paseo.json takes precedence: %v", got)
	}
}

// scriptedProvider replies with canned text per call and records the requests.
type scriptedProvider struct {
	id     string
	status protocol.ProviderStatus
	mu     sync.Mutex
	reqs   []providers.TurnRequest
	reply  func(req providers.TurnRequest) (string, error)
}

func (p *scriptedProvider) ID() string { return p.id }
func (p *scriptedProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: p.id, Status: p.status, Enabled: true, Models: []protocol.AgentModelDefinition{{ID: p.id + "-model", IsDefault: true, IsSelectable: true}}}
}
func (p *scriptedProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (p *scriptedProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (p *scriptedProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	text, err := p.reply(req)
	if err != nil {
		return providers.TurnResult{}, err
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{}, nil
}

type fakeSource map[string]*scriptedProvider

func (f fakeSource) Get(id string) (providers.Provider, bool) {
	p, ok := f[id]
	if !ok {
		return nil, false
	}
	return p, true
}

func (f fakeSource) Snapshots(ctx context.Context) []protocol.ProviderSnapshotEntry {
	var out []protocol.ProviderSnapshotEntry
	for _, p := range f {
		out = append(out, p.Snapshot(ctx))
	}
	return out
}

func TestVerifyProvider(t *testing.T) {
	p := &scriptedProvider{id: "selected", status: protocol.ProviderStatusReady}
	src := fakeSource{"selected": p}
	req := protocol.ProviderVerifyRequest{Provider: p.id, Model: "missing"}
	if result := VerifyProvider(context.Background(), src, req); result.Reason != protocol.VerifyModel || len(p.reqs) != 0 {
		t.Fatalf("unexpected model accepted: %+v", result)
	}
	req.Model = "selected-model"
	for _, tc := range []struct {
		reply  string
		err    error
		reason string
	}{
		{"KAJI_OK\n", nil, ""},
		{"", nil, protocol.VerifyUnexpected},
		{"Sign in first", nil, protocol.VerifyUnexpected},
		{"", errors.New("private CLI output"), protocol.VerifyFailed},
	} {
		p.reqs = nil
		p.reply = func(r providers.TurnRequest) (string, error) {
			decision, err := r.AskPermission(context.Background(), protocol.SessionPermissionRequest{})
			if err != nil || decision != protocol.PermissionDeny || r.Mode != "plan" || r.Model != req.Model || r.Resume != nil {
				t.Fatal("incorrect check configuration")
			}
			if files, err := os.ReadDir(r.Cwd); err != nil || len(files) != 0 {
				t.Fatal("expected an empty working directory")
			}
			return tc.reply, tc.err
		}
		got := VerifyProvider(context.Background(), src, req)
		if got.Reason != tc.reason || got.Connected != (tc.reason == "") || len(p.reqs) != 1 {
			t.Fatalf("reply %q: %+v, calls %d", tc.reply, got, len(p.reqs))
		}
		if _, err := os.Stat(p.reqs[0].Cwd); !os.IsNotExist(err) {
			t.Fatal("check directory left behind")
		}
	}
}

func TestGenerateWithFallback(t *testing.T) {
	broken := &scriptedProvider{id: "broken", status: protocol.ProviderStatusReady, reply: func(providers.TurnRequest) (string, error) {
		return "", errors.New("model overloaded")
	}}
	offline := &scriptedProvider{id: "offline", status: protocol.ProviderStatusUnavailable}
	good := &scriptedProvider{id: "good", status: protocol.ProviderStatusReady, reply: func(providers.TurnRequest) (string, error) {
		return "```json\n{\"message\":\"Add fallback test\"}\n```", nil
	}}
	src := fakeSource{"broken": broken, "offline": offline, "good": good}
	cands := []Candidate{{Provider: "offline"}, {Provider: "broken"}, {Provider: "good", Model: "good-model", ThinkingOptionID: "low"}}
	out, err := GenerateWithFallback(context.Background(), src, "/repo", "prompt", commitMessageSchema, validateCommitMessage, cands, time.Minute)
	if err != nil {
		t.Fatalf("GenerateWithFallback: %v", err)
	}
	if out.Message != "Add fallback test" {
		t.Fatalf("message = %q", out.Message)
	}
	req := good.reqs[0]
	if req.Mode != "plan" || req.Model != "good-model" || req.ThinkingOption != "low" || req.Cwd != "/repo" || req.AskPermission == nil {
		t.Fatalf("unexpected turn request: %+v", req)
	}
	if d, _ := req.AskPermission(context.Background(), protocol.SessionPermissionRequest{}); d != protocol.PermissionDeny {
		t.Fatalf("permission must be denied, got %q", d)
	}

	_, err = GenerateWithFallback(context.Background(), src, "/repo", "prompt", commitMessageSchema, validateCommitMessage, cands[:2], time.Minute)
	var fe *FallbackError
	if !errors.As(err, &fe) || len(fe.Attempts) != 2 || fe.Attempts[0].Available || !fe.Attempts[1].Available {
		t.Fatalf("expected fallback error with two attempts, got %v", err)
	}
	if !strings.Contains(err.Error(), "offline: unavailable") || !strings.Contains(err.Error(), "model overloaded") {
		t.Fatalf("error summary: %v", err)
	}

	if _, err := GenerateWithFallback(context.Background(), src, "/repo", "prompt", commitMessageSchema, validateCommitMessage, nil, time.Minute); !IsGenerationFailure(err) {
		t.Fatalf("empty candidate list must be a generation failure, got %v", err)
	}
}

func TestGenerateWithFallbackSharedDeadline(t *testing.T) {
	slow := &scriptedProvider{id: "slow", status: protocol.ProviderStatusReady}
	slow.reply = func(providers.TurnRequest) (string, error) {
		time.Sleep(150 * time.Millisecond)
		return "{}", nil
	}
	src := fakeSource{"slow": slow, "next": &scriptedProvider{id: "next", status: protocol.ProviderStatusReady, reply: func(providers.TurnRequest) (string, error) {
		return `{"message":"never reached"}`, nil
	}}}
	_, err := GenerateWithFallback(context.Background(), src, "/repo", "p", commitMessageSchema, validateCommitMessage, []Candidate{{Provider: "slow"}, {Provider: "next"}}, 100*time.Millisecond)
	var fe *FallbackError
	if !errors.As(err, &fe) || len(fe.Attempts) != 2 || !fe.Attempts[1].Skipped {
		t.Fatalf("expected the second candidate to be skipped after the deadline, got %v", err)
	}
}

func TestFirstPromptSeedAndWorkspacePrompt(t *testing.T) {
	if FirstPromptSeed("   ") != "" {
		t.Fatal("blank prompt must yield no seed")
	}
	p := WorkspaceNamePrompt(FirstPromptSeed("Fix login on Safari"), "", ProjectInstructions{StyleBranchName: "Use fix/<desc>"})
	if !strings.HasSuffix(p, "<user-prompt>\nFix login on Safari\n</user-prompt>") || !strings.Contains(p, "Branch style:\nUse fix/<desc>") || !strings.Contains(p, "Title style:\nAn actionable task label") {
		t.Fatalf("workspace prompt: %s", p)
	}
}
