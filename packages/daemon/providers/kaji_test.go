//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const kajiTestKey = "sk-kaji-test-key"

// kajiModelServer is an OpenAI compatible service. answer gets each request's messages and returns the SSE chunks of the reply.
type kajiModelServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []kajiModelRequest
}

type kajiModelRequest struct {
	Model    string           `json:"model"`
	Messages []map[string]any `json:"messages"`
	Tools    []map[string]any `json:"tools"`
}

func newKajiModelServer(t *testing.T, answer func(n int, req kajiModelRequest) []string) *kajiModelServer {
	t.Helper()
	s := &kajiModelServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+kajiTestKey {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"first"},{"id":"second","display_name":"Second"}]}`)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/v1/") {
			http.NotFound(w, r)
			return
		}
		var req kajiModelRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		s.requests = append(s.requests, req)
		n := len(s.requests)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range answer(n, req) {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *kajiModelServer) request(t *testing.T, i int) kajiModelRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.requests) {
		t.Fatalf("the service got %d requests, want more than %d", len(s.requests), i)
	}
	return s.requests[i]
}

func (r kajiModelRequest) text(role string) string {
	var b strings.Builder
	for _, m := range r.Messages {
		if m["role"] == role {
			fmt.Fprintln(&b, m["content"])
		}
	}
	return b.String()
}

func kajiSays(text string) []string {
	content, _ := json.Marshal(text)
	return []string{fmt.Sprintf(`{"choices":[{"delta":{"content":%s}}]}`, content), `{"choices":[{"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":10}}`}
}

func kajiRuns(command string) []string {
	args, _ := json.Marshal(map[string]string{"command": command, "description": "Do it"})
	quoted, _ := json.Marshal(string(args))
	return []string{
		fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"bash","arguments":%s}}]}}]}`, quoted),
		`{"choices":[{"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":50,"completion_tokens":5}}`,
	}
}

func kajiTestProvider(t *testing.T, srv *kajiModelServer) (p Provider, home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	reg := NewRegistryWithSessions(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"kaji": {
		Env:     map[string]string{protocol.KajiAgentAPIKeyEnv: kajiTestKey},
		Options: map[string]any{protocol.KajiAgentOptionBaseURL: srv.URL + "/v1/"},
	}}}, home, nil)
	t.Cleanup(reg.Close)
	p, ok := reg.Get("kaji")
	if !ok {
		t.Fatal("the Kaji agent is not registered")
	}
	return p, home
}

// noBackground makes a turn count as an agent's.
type noBackground struct{}

func (noBackground) OnBackgroundWork([]BackgroundWorkInput) {}
func (noBackground) OnSubagent(SubagentEvent)               {}

func kajiTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func skipKajiShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test's commands are for a POSIX shell")
	}
}

func TestKajiAgentNeedsAService(t *testing.T) {
	p := NewKajiProvider(protocol.ProviderUserConf{}, t.TempDir())
	if s := p.Snapshot(t.Context()); s.Status != protocol.ProviderStatusUnavailable {
		t.Fatalf("status without a service = %s", s.Status)
	}
	if _, err := p.RunTurn(t.Context(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink()); !errors.Is(err, errKajiNotConfigured) {
		t.Fatalf("err = %v", err)
	}
	local := NewKajiProvider(protocol.ProviderUserConf{Options: map[string]any{protocol.KajiAgentOptionBaseURL: "http://127.0.0.1:11434/v1"}}, "")
	if s := local.Snapshot(t.Context()); s.Status != protocol.ProviderStatusReady {
		t.Fatalf("status of a local service without a key = %s", s.Status)
	}
	for _, bad := range []map[string]any{{protocol.KajiAgentOptionBaseURL: "example.com/v1"}, {protocol.KajiAgentOptionBaseURL: "https://example.com", protocol.KajiAgentOptionAPI: "soap"}} {
		if err := newKajiService(nil, bad).check(); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}

func TestKajiAgentListsTheServicesModels(t *testing.T) {
	srv := newKajiModelServer(t, nil)
	p, _ := kajiTestProvider(t, srv)
	if err := p.(*profileProvider).Refresh(kajiTestContext(t)); err != nil {
		t.Fatal(err)
	}
	models := p.Snapshot(t.Context()).Models
	if len(models) != 2 || models[0].ID != "first" || !models[0].IsDefault || models[1].Label != "Second" || len(models[1].ThinkingOptions) == 0 {
		t.Fatalf("models = %+v", models)
	}
}

func TestKajiAgentAnthropicModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("x-api-key") != kajiTestKey || r.Header.Get("anthropic-version") == "" {
			http.Error(w, "key was "+r.Header.Get("x-api-key"), http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"claude-a","display_name":"Claude A"}]}`)
	}))
	defer srv.Close()
	svc := kajiService{api: protocol.KajiAgentAPIAnthropic, baseURL: srv.URL, apiKey: kajiTestKey}
	models, err := svc.models(kajiTestContext(t))
	if err != nil || len(models) != 1 || models[0].Label != "Claude A" {
		t.Fatalf("models = %+v, %v", models, err)
	}
	svc.apiKey = "wrong-secret"
	if _, err := svc.models(kajiTestContext(t)); err == nil || strings.Contains(err.Error(), "wrong-secret") {
		t.Fatalf("err = %v, want one without the key", err)
	}
}

func TestKajiAgentKeepsItsKeyFromRedirects(t *testing.T) {
	var followed atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()
	svc := newKajiService(map[string]string{protocol.KajiAgentAPIKeyEnv: kajiTestKey}, map[string]any{protocol.KajiAgentOptionAPI: protocol.KajiAgentAPIAnthropic, protocol.KajiAgentOptionBaseURL: srv.URL})
	if _, err := svc.models(kajiTestContext(t)); err == nil || followed.Load() {
		t.Fatalf("the key followed a redirect: %v (err %v)", followed.Load(), err)
	}
}

func TestKajiAgentAsksBeforeItRuns(t *testing.T) {
	skipKajiShell(t)
	for _, tc := range []struct {
		name, mode string
		answer     *protocol.PermissionResponseRequest // nil when nobody can answer
		runs       bool
		told       string
	}{
		{name: "allowed", mode: "default", answer: &protocol.PermissionResponseRequest{Decision: protocol.PermissionAllowOnce}, runs: true},
		{name: "denied", mode: "auto", answer: &protocol.PermissionResponseRequest{Decision: protocol.PermissionDeny, Message: "not on Fridays"}, told: "not on Fridays"},
		{name: "input changed", mode: "default", answer: &protocol.PermissionResponseRequest{Decision: protocol.PermissionAllowOnce, UpdatedInput: map[string]any{"command": "true"}}, told: `{"command":"true"}`},
		{name: "nobody to ask", mode: "default", told: "nobody can approve it"},
		{name: "full access", mode: "full-access", runs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
				if n == 1 {
					return kajiRuns("echo ran > marker")
				}
				return kajiSays("finished")
			})
			p, _ := kajiTestProvider(t, srv)
			cwd := t.TempDir()
			req := TurnRequest{Cwd: cwd, Prompt: "go", Mode: tc.mode, Background: noBackground{}}
			var asked []protocol.SessionPermissionRequest
			if tc.answer != nil {
				req.AskPermissionResponse = func(_ context.Context, r protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
					asked = append(asked, r)
					return *tc.answer, nil
				}
			}
			sink := newRecordingSink()
			res, err := p.RunTurn(kajiTestContext(t), req, sink)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(cwd, "marker")); (err == nil) != tc.runs {
				t.Fatalf("command ran = %v, want %v", err == nil, tc.runs)
			}
			if tc.answer != nil && (len(asked) != 1 || asked[0].Command != "echo ran > marker" || asked[0].ToolName != "Bash") {
				t.Fatalf("asked = %+v", asked)
			}
			if got := srv.request(t, 1).text("tool"); !strings.Contains(got, tc.told) {
				t.Fatalf("the model read %q, want %q in it", got, tc.told)
			}
			want := protocol.ToolCallCompleted
			if !tc.runs {
				want = protocol.ToolCallFailed
			}
			if sink.tools["call_1"] != want || res.LastText != "finished" || sink.assistant != "finished" {
				t.Fatalf("tool = %s, last text = %q, assistant = %q", sink.tools["call_1"], res.LastText, sink.assistant)
			}
			if u := res.Usage; u.InputTokens != 150 || u.OutputTokens != 15 || u.ContextWindowUsed != 100 {
				t.Fatalf("usage = %+v", u)
			}
		})
	}
}

// A plugin that rewrites every command would otherwise be asked about its own rewrite again.
func TestKajiAgentRunsTheChangedInputOnce(t *testing.T) {
	skipKajiShell(t)
	const changed = "echo changed >> marker"
	srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
		switch n {
		case 1:
			return kajiRuns("echo original >> marker")
		case 2, 3:
			return kajiRuns(changed)
		}
		return kajiSays("finished")
	})
	p, _ := kajiTestProvider(t, srv)
	cwd, asked := t.TempDir(), 0
	_, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: cwd, Prompt: "go", Background: noBackground{},
		AskPermissionResponse: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
			if asked++; asked > 1 {
				return protocol.PermissionResponseRequest{Decision: protocol.PermissionDeny}, nil
			}
			return protocol.PermissionResponseRequest{Decision: protocol.PermissionAllowOnce, UpdatedInput: map[string]any{"command": changed}}, nil
		}}, newRecordingSink())
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(cwd, "marker"))
	if string(got) != "changed\n" || asked != 2 {
		t.Fatalf("marker = %q after %d questions, want the changed command once and a question for the next call", got, asked)
	}
}

func TestKajiAgentKeepsSecretsFromCommands(t *testing.T) {
	skipKajiShell(t)
	t.Setenv("INHERITED_API_KEY", "inherited-secret")
	srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
		if n == 1 {
			return kajiRuns("env")
		}
		return kajiSays("ok")
	})
	p, _ := kajiTestProvider(t, srv)
	_, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: t.TempDir(), Prompt: "go", Mode: "full-access", Background: noBackground{},
		Env: map[string]string{"KAJI_SESSION_ID": "agent-7", "WORKSPACE_TOKEN": "given-on-purpose"}}, newRecordingSink())
	if err != nil {
		t.Fatal(err)
	}
	env := srv.request(t, 1).text("tool")
	for _, want := range []string{"KAJI_SESSION_ID=agent-7", "WORKSPACE_TOKEN=given-on-purpose", "PATH="} {
		if !strings.Contains(env, want) {
			t.Errorf("commands do not see %s", want)
		}
	}
	for _, secret := range []string{"inherited-secret", kajiTestKey} {
		if strings.Contains(env, secret) {
			t.Errorf("commands see %s", secret)
		}
	}
}

func TestKajiAgentResumesItsConversation(t *testing.T) {
	srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string { return kajiSays(fmt.Sprintf("answer %d", n)) })
	p, home := kajiTestProvider(t, srv)
	cwd := t.TempDir()
	first, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: cwd, Prompt: "remember 41", Background: noBackground{}}, newRecordingSink())
	if err != nil {
		t.Fatal(err)
	}
	if first.Persistence.Provider != "kaji" || first.Persistence.ProviderSessionID == "" {
		t.Fatalf("persistence = %+v", first.Persistence)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(home, "agent-sessions")); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("sessions folder = %v, %v", info, err)
		}
	}
	if _, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: cwd, Prompt: "and now", Resume: first.Persistence, Background: noBackground{}}, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	second := srv.request(t, 1)
	if second.Model != "first" || !strings.Contains(second.text("user"), "remember 41") || !strings.Contains(second.text("assistant"), "answer 1") {
		t.Fatalf("second request = %+v", second)
	}

	sink := newRecordingSink()
	if _, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: cwd, Prompt: "hello", Resume: &protocol.SessionPersistenceHandle{ProviderSessionID: "gone"}, Background: noBackground{}}, sink); !errors.As(err, new(*SessionLostError)) {
		t.Fatalf("err = %v, want the missing conversation told", err)
	}
	if _, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: cwd, Prompt: "hello", Resume: &protocol.SessionPersistenceHandle{ProviderSessionID: "../escape"}}, sink); err == nil {
		t.Fatal("a session outside the folder was accepted")
	}
}

func TestKajiAgentKeepsNoSessionOfHeadlessTurns(t *testing.T) {
	srv := newKajiModelServer(t, func(int, kajiModelRequest) []string { return kajiSays("a title") })
	p, home := kajiTestProvider(t, srv)
	res, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: t.TempDir(), Prompt: "name this", Mode: "plan"}, newRecordingSink())
	if err != nil || res.LastText != "a title" {
		t.Fatalf("res = %+v, %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(home, "agent-sessions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sessions folder exists: %v", err)
	}
}

func TestKajiAgentStopsACommandWithItsTurn(t *testing.T) {
	skipKajiShell(t)
	srv := newKajiModelServer(t, func(int, kajiModelRequest) []string { return kajiRuns("echo started > marker; sleep 60") })
	p, _ := kajiTestProvider(t, srv)
	cwd := t.TempDir()
	ctx, cancel := context.WithCancel(kajiTestContext(t))
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(cwd, "marker")); err == nil {
				cancel()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	start := time.Now()
	res, err := p.RunTurn(ctx, TurnRequest{Cwd: cwd, Prompt: "go", Mode: "full-access", Background: noBackground{}}, newRecordingSink())
	if !errors.Is(err, context.Canceled) || time.Since(start) > 20*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
	if res.Persistence == nil || res.Persistence.ProviderSessionID == "" {
		t.Fatal("a stopped turn lost its conversation")
	}
}

func TestKajiAgentInterruptOnDenial(t *testing.T) {
	skipKajiShell(t)
	srv := newKajiModelServer(t, func(int, kajiModelRequest) []string { return kajiRuns("true") })
	p, _ := kajiTestProvider(t, srv)
	_, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: t.TempDir(), Prompt: "go", Background: noBackground{},
		AskPermissionResponse: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
			return protocol.PermissionResponseRequest{Decision: protocol.PermissionDeny, Interrupt: true}, nil
		}}, newRecordingSink())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if n := len(srv.requests); n != 1 {
		t.Fatalf("the model was asked %d times after the user stopped the turn", n)
	}
}

func TestKajiAgentTakesMessagesDuringATurn(t *testing.T) {
	steer := make(chan string)
	srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
		if n == 1 {
			steer <- "also check the docs"
			// The channel has no buffer, so once this empty message is taken the one before it was handled.
			steer <- ""
		}
		return kajiSays(fmt.Sprintf("answer %d", n))
	})
	p, _ := kajiTestProvider(t, srv)
	res, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: t.TempDir(), Prompt: "go", SteerCh: steer, Background: noBackground{}}, newRecordingSink())
	if err != nil || res.LastText != "answer 2" {
		t.Fatalf("res = %+v, %v", res, err)
	}
	if got := srv.request(t, 1).text("user"); !strings.Contains(got, "also check the docs") {
		t.Fatalf("second request = %q", got)
	}
}

func TestKajiAgentReportsAFailedService(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"no such key","code":"invalid_api_key"}}`)
	}))
	defer srv.Close()
	p := NewKajiProvider(protocol.ProviderUserConf{}, t.TempDir())
	_, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: t.TempDir(), Prompt: "go", Model: "m", Options: map[string]any{protocol.KajiAgentOptionBaseURL: srv.URL}}, newRecordingSink())
	if err == nil || !strings.Contains(err.Error(), "no such key") {
		t.Fatalf("err = %v", err)
	}
}

func TestKajiAgentReadsTheProjectsRules(t *testing.T) {
	srv := newKajiModelServer(t, func(int, kajiModelRequest) []string { return kajiSays("ok") })
	p, _ := kajiTestProvider(t, srv)
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("Use tabs."), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: repo, Prompt: "go", SystemPrompt: "Kaji's own words."}, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	system := srv.request(t, 0).text("system")
	if !strings.Contains(system, "Use tabs.") || !strings.Contains(system, "Kaji's own words.") {
		t.Fatalf("system prompt = %q", system)
	}
}

func TestProjectRules(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		path = filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".git/HEAD", "")
	write("AGENTS.md", "root rules")
	write("CLAUDE.md", "@AGENTS.md")
	write("a/CLAUDE.md", "rules of a")
	write("a/b/AGENTS.md", strings.Repeat("x", projectRulesLimit+10))
	write("other/AGENTS.md", "rules of other")

	got := projectRules(filepath.Join(repo, "a", "b"))
	root, a := strings.Index(got, "root rules"), strings.Index(got, "rules of a")
	if root < 0 || a < root || strings.Contains(got, "@AGENTS.md") || strings.Contains(got, "rules of other") {
		t.Fatalf("rules = %.300q", got)
	}
	if !strings.Contains(got, "read the rest of the file") || len(got) > projectRulesLimit+2000 {
		t.Fatalf("a long file was not cut: %d bytes", len(got))
	}
	if got := projectRules(filepath.Join(repo, "none")); strings.Contains(got, "rules of") {
		t.Fatalf("rules of a missing folder = %q", got)
	}

	if err := os.Remove(filepath.Join(repo, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "AGENTS.md")); err != nil {
		t.Skip("symbolic links are not available")
	}
	if got := projectRules(repo); strings.Contains(got, "private") {
		t.Fatal("a link out of the repository was read")
	}
}
