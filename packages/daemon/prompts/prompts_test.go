//go:build !js

package prompts

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRender(t *testing.T) {
	p := protocol.SavedPrompt{
		Name: "fix",
		Body: "Fix {{issue}} on {{branch}}.{{#if urgent}} It is urgent.{{else}} No rush.{{/if}}{{#if notes}}\nNotes: {{notes}}{{/if}} <{{tag}}>",
		Fields: []protocol.PromptField{
			{Name: "issue", Required: true},
			{Name: "urgent", Type: protocol.PromptFieldBool},
			{Name: "notes", Type: protocol.PromptFieldMultiline},
			{Name: "tag", Type: protocol.PromptFieldSelect, Options: []string{"a&b", "c"}, Default: "a&b"},
		},
	}
	vars := map[string]string{protocol.PromptVarBranch: "feat/x"}
	got, err := Render(p, map[string]string{"issue": "#42 <script>", "urgent": "true"}, vars)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Fix #42 <script> on feat/x. It is urgent. <a&b>"; got != want {
		t.Fatalf("render = %q, want %q", got, want)
	}
	got, err = Render(p, map[string]string{"issue": "#7", "notes": "line one\nline two", "tag": "c"}, vars)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Fix #7 on feat/x. No rush.\nNotes: line one\nline two <c>"; got != want {
		t.Fatalf("render = %q, want %q", got, want)
	}

	_, err = Render(p, map[string]string{"issue": "  "}, vars)
	var missing *protocol.MissingPromptFieldsError
	if !errors.As(err, &missing) || !slices.Equal(missing.Fields, []string{"issue"}) {
		t.Fatalf("missing required field: err = %v", err)
	}
	if _, err := Render(p, map[string]string{"issue": "x", "tag": "z"}, vars); err == nil {
		t.Fatal("a select value outside the options was accepted")
	}
	if _, err := Render(p, map[string]string{"issue": "x", "urgent": "maybe"}, vars); err == nil {
		t.Fatal("a bool value that is not true or false was accepted")
	}
	num := protocol.SavedPrompt{Name: "n", Body: "{{n}}", Fields: []protocol.PromptField{{Name: "n", Type: protocol.PromptFieldNumber}}}
	if _, err := Render(num, map[string]string{"n": "ten"}, nil); err == nil {
		t.Fatal("a number field took text")
	}

	long := protocol.SavedPrompt{Name: "long", Body: "{{text}}", Fields: []protocol.PromptField{{Name: "text"}}}
	if _, err := Render(long, map[string]string{"text": strings.Repeat("x", protocol.PromptBodyMaxChars)}, nil); err != nil {
		t.Fatalf("a render of exactly the cap failed: %v", err)
	}
	if _, err := Render(long, map[string]string{"text": strings.Repeat("x", protocol.PromptBodyMaxChars+1)}, nil); err == nil {
		t.Fatal("a render over the cap was accepted")
	}
	if _, err := Render(protocol.SavedPrompt{Name: "bad", Body: "{{#if x}}open"}, nil, nil); err == nil {
		t.Fatal("an unclosed block was accepted")
	}
	if got, err := Render(protocol.SavedPrompt{Name: "quiet", Body: `a{{log "secret"}}b`}, nil, nil); err != nil || got != "ab" {
		t.Fatalf("log helper: render = %q, %v; want %q", got, err, "ab")
	}
}

func TestValidate(t *testing.T) {
	ok := protocol.SavedPrompt{Name: "ship-it-2", Body: "x"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []protocol.SavedPrompt{
		{Name: "Ship", Body: "x"},
		{Name: "-ship", Body: "x"},
		{Name: strings.Repeat("a", 49), Body: "x"},
		{Name: "ship", Body: "  "},
		{Name: "ship", Body: strings.Repeat("x", protocol.PromptBodyMaxChars+1)},
		{Name: "ship", Body: "x", Fields: []protocol.PromptField{{Name: "branch"}}},
		{Name: "ship", Body: "x", Fields: []protocol.PromptField{{Name: "each"}}},
		{Name: "ship", Body: "x", Fields: []protocol.PromptField{{Name: "this"}}},
		{Name: "ship", Body: "x", Fields: []protocol.PromptField{{Name: "a-b"}}},
		{Name: "ship", Body: "x", Fields: []protocol.PromptField{{Name: "a"}, {Name: "a"}}},
		{Name: "ship", Body: "x", Fields: []protocol.PromptField{{Name: "a", Type: protocol.PromptFieldSelect}}},
		{Name: "ship", Body: "x", Fields: []protocol.PromptField{{Name: "a", Type: "date"}}},
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("%+v validated", p)
		}
	}
}

func TestBuiltinsParse(t *testing.T) {
	var names []string
	for _, p := range Builtins() {
		names = append(names, p.Name)
		if p.Scope != protocol.PromptScopeBuiltin || p.Title == "" || p.Description == "" {
			t.Errorf("builtin %s: %+v", p.Name, p)
		}
		values := map[string]string{}
		for _, f := range p.Fields {
			if f.Required {
				values[f.Name] = "x"
			}
		}
		if _, err := Render(p, values, map[string]string{protocol.PromptVarBranch: "b", protocol.PromptVarBase: "main"}); err != nil {
			t.Errorf("builtin %s does not render: %v", p.Name, err)
		}
	}
	if want := []string{"restack", "review", "ship-branch", "ship-trunk", "swarm"}; !slices.Equal(names, want) {
		t.Fatalf("builtins = %v, want %v", names, want)
	}
	var review protocol.SavedPrompt
	for _, p := range Builtins() {
		if p.Name == "review" {
			review = p
		}
	}
	got, err := Render(review, map[string]string{"focus": "auth"}, map[string]string{protocol.PromptVarDiffFiles: "- a.go (+1 -0)"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "Please review the current workspace changes for bugs, edge cases, and test gaps. Focus: auth\n\nChanged files:\n- a.go (+1 -0)"; got != want {
		t.Fatalf("review = %q, want %q", got, want)
	}
	got, _ = Render(review, nil, nil)
	if want := "Please review the current workspace changes for bugs, edge cases, and test gaps."; got != want {
		t.Fatalf("bare review = %q, want %q", got, want)
	}
}

func TestMergeResolution(t *testing.T) {
	builtin := []protocol.SavedPrompt{{Name: "review", Body: "b", Scope: protocol.PromptScopeBuiltin}, {Name: "ship", Body: "b", Scope: protocol.PromptScopeBuiltin}}
	daemon := []protocol.SavedPrompt{{Name: "review", Body: "d", Scope: protocol.PromptScopeDaemon}, {Name: "mine", Body: "d", Scope: protocol.PromptScopeDaemon}}
	repo := []protocol.SavedPrompt{{Name: "review", Body: "r", Scope: protocol.PromptScopeRepo}, {Name: "ship", Body: "r", Scope: protocol.PromptScopeRepo}}
	got := Merge(repo, daemon, builtin)
	summary := map[string]string{}
	for _, p := range got {
		var shadows []string
		for _, s := range p.Shadows {
			shadows = append(shadows, string(s))
		}
		summary[p.Name] = p.Body + ":" + strings.Join(shadows, ",")
	}
	want := map[string]string{"mine": "d:", "review": "r:builtin,daemon", "ship": "r:builtin"}
	if len(summary) != len(want) {
		t.Fatalf("merge = %v", summary)
	}
	for k, v := range want {
		if summary[k] != v {
			t.Fatalf("merge = %v, want %v", summary, want)
		}
	}
	if got[0].Name != "mine" || got[2].Name != "ship" {
		t.Fatalf("merge is not sorted: %v", got)
	}
}

func TestLoadRepo(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("paseo.json", `{"prompts":[{"name":"from-paseo","body":"ignored while kaji.yaml lists prompts"}]}`)
	write("kaji.yaml", `
worktree:
  setup: npm ci
prompts:
  - name: triage
    title: Triage
    body: "Triage {{ticket}}"
    fields:
      - name: ticket
        required: true
  - name: deploy
    body: "listed deploy"
  - name: Bad Name
    body: x
`)
	write(".kaji/prompts/deploy.md", "---\ntitle: Deploy\ndescription: Ship it\nprovider: codex\nmodeId: full-access\nfields:\n  - name: env\n    type: select\n    options: [staging, prod]\n    default: staging\n---\nDeploy to {{env}}.\n")
	write(".kaji/prompts/plain.md", "Just a body.\n")
	write(".kaji/prompts/broken.md", "---\nfields: [\n---\nbody\n")
	write(".kaji/prompts/notes.txt", "not a prompt")

	got, err := LoadRepo(dir)
	if err == nil || !strings.Contains(err.Error(), "Bad Name") || !strings.Contains(err.Error(), "broken.md") {
		t.Fatalf("errors = %v", err)
	}
	var names []string
	byName := map[string]protocol.SavedPrompt{}
	for _, p := range got {
		names = append(names, p.Name)
		byName[p.Name] = p
		if p.Scope != protocol.PromptScopeRepo {
			t.Errorf("%s scope %q", p.Name, p.Scope)
		}
	}
	if want := []string{"deploy", "plain", "triage"}; !slices.Equal(names, want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
	deploy := byName["deploy"]
	if deploy.Source != ".kaji/prompts/deploy.md" || deploy.Title != "Deploy" || deploy.Provider != "codex" || deploy.ModeID != "full-access" || len(deploy.Fields) != 1 || deploy.Fields[0].Default != "staging" || deploy.Body != "Deploy to {{env}}." {
		t.Fatalf("deploy = %+v", deploy)
	}
	if byName["triage"].Source != "kaji.yaml" || !byName["triage"].Fields[0].Required {
		t.Fatalf("triage = %+v", byName["triage"])
	}
	if byName["plain"].Body != "Just a body." {
		t.Fatalf("plain = %+v", byName["plain"])
	}

	paseo := t.TempDir()
	if err := os.WriteFile(filepath.Join(paseo, "paseo.json"), []byte(`{"prompts":[{"name":"from-paseo","body":"hello"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = LoadRepo(paseo)
	if err != nil || len(got) != 1 || got[0].Name != "from-paseo" || got[0].Source != "paseo.json" {
		t.Fatalf("paseo fallback = %+v, %v", got, err)
	}
}

func TestLoadRepoSkipsSymlinkedDir(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "leak.md"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".kaji"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, ".kaji", "prompts")); err != nil {
		t.Skip(err)
	}
	got, err := LoadRepo(dir)
	if err != nil || len(got) != 0 {
		t.Fatalf("symlinked prompts dir read: %v, %v", got, err)
	}
}

func gitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func newTestLibrary(t *testing.T) (*Library, *store.Store, *session.Manager) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mock := providers.NewMockProvider()
	mock.StepDelay = 0
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(mock)
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return NewLibrary(st, git.NewService(), am, func() protocol.DaemonConfig { return protocol.DaemonConfig{DefaultProvider: mock.ID()} }), st, am
}

func TestLibraryVariablesAndShadowing(t *testing.T) {
	lib, st, _ := newTestLibrary(t)
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-qm", "init")
	gitCmd(t, repo, "checkout", "-qb", "feat/prompts")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "commit", "-qam", "add A")
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", Title: "Prompts", Cwd: repo, Kind: protocol.WorkspaceKindDirectory, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := lib.Save(protocol.SavedPrompt{Name: "vars", Body: "{{branch}}|{{base}}|{{merge_base}}|{{workspace}}|{{cwd}}|{{selection}}\n{{diff_files}}"}); err != nil {
		t.Fatal(err)
	}
	out, err := lib.Render(context.Background(), protocol.PromptRenderRequest{Name: "vars", WorkspaceID: ws.ID, Selection: "picked"})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(out.Text, "\n", 2)
	head := strings.Split(parts[0], "|")
	if len(head) != 6 || head[0] != "feat/prompts" || head[1] != "main" || len(head[2]) != 40 || head[3] != "Prompts" || head[4] != repo || head[5] != "picked" {
		t.Fatalf("variables = %q", parts[0])
	}
	if len(parts) != 2 || parts[1] != "- a.go (+2 -0)\n- new.txt (+0 -0)" {
		t.Fatalf("diff_files = %q", out.Text)
	}

	// A daemon copy shadows the built-in prompt; deleting it resets the built-in; a repository prompt wins over both.
	saved, err := lib.Save(protocol.SavedPrompt{Name: "review", Body: "My review"})
	if err != nil || !saved.ShadowsBuiltin() {
		t.Fatalf("save = %+v, %v", saved, err)
	}
	if p, _ := lib.Resolve(&ws, "review"); p.Body != "My review" || p.Scope != protocol.PromptScopeDaemon || !p.ShadowsBuiltin() {
		t.Fatalf("resolved daemon copy = %+v", p)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".kaji", "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kaji", "prompts", "review.md"), []byte("Repo review"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p, _ := lib.Resolve(&ws, "review"); p.Body != "Repo review" || !slices.Equal(p.Shadows, []protocol.PromptScope{protocol.PromptScopeBuiltin, protocol.PromptScopeDaemon}) {
		t.Fatalf("resolved repo prompt = %+v", p)
	}
	if p, _ := lib.Resolve(nil, "review"); p.Body != "My review" {
		t.Fatalf("outside the workspace = %+v", p)
	}
	if err := lib.Delete("review"); err != nil {
		t.Fatal(err)
	}
	if p, _ := lib.Resolve(nil, "review"); p.Scope != protocol.PromptScopeBuiltin || len(p.Shadows) != 0 {
		t.Fatalf("after reset = %+v", p)
	}
	if err := lib.Delete("review"); err == nil {
		t.Fatal("deleting a built-in prompt with no copy succeeded")
	}
}

func TestLibraryRunNewSessionAndExisting(t *testing.T) {
	lib, st, am := newTestLibrary(t)
	repo := t.TempDir()
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-run", Title: "Run", Cwd: repo, Kind: protocol.WorkspaceKindDirectory, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Save(protocol.SavedPrompt{Name: "greet", Title: "Greeter", Body: "Say hi to {{who}}", Fields: []protocol.PromptField{{Name: "who", Required: true}}}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := lib.Run(ctx, protocol.PromptRunRequest{Name: "greet", WorkspaceID: ws.ID, NewSession: true}, RunOptions{}); err == nil {
		t.Fatal("a run without a required field succeeded")
	}
	res, err := lib.Run(ctx, protocol.PromptRunRequest{Name: "greet", WorkspaceID: ws.ID, NewSession: true, Fields: map[string]string{"who": "Ada"}}, RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.Text != "Say hi to Ada" || res.Session.Title != "Greeter" || res.Session.WorkspaceID != ws.ID || res.Session.Provider == "" {
		t.Fatalf("new session run = %+v", res)
	}
	res2, err := lib.Run(ctx, protocol.PromptRunRequest{Name: "greet", SessionID: res.Session.ID, Fields: map[string]string{"who": "Bob"}}, RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Created || res2.Session.ID != res.Session.ID || res2.Text != "Say hi to Bob" {
		t.Fatalf("existing session run = %+v", res2)
	}
	if _, err := lib.Run(ctx, protocol.PromptRunRequest{Name: "greet"}, RunOptions{}); err == nil {
		t.Fatal("a run without a target succeeded")
	}
	if _, ok := am.Get(res.Session.ID); !ok {
		t.Fatal("session missing")
	}
}

func TestLibraryRunNewSessionFromProfile(t *testing.T) {
	lib, st, _ := newTestLibrary(t)
	profile, err := st.SaveProfile(protocol.SessionProfile{ID: "prof-1", Name: "Reviewer", Provider: "demo", SystemPrompt: "Review only."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-run", Title: "Run", Cwd: t.TempDir(), Kind: protocol.WorkspaceKindDirectory, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		prompt protocol.SavedPrompt
		want   string
	}{
		{protocol.SavedPrompt{Name: "greet", Body: "Say hi"}, "Reviewer"},
		{protocol.SavedPrompt{Name: "own", Body: "Say hi", PromptRunSettings: protocol.PromptRunSettings{Provider: "demo"}}, ""},
	} {
		if _, err := lib.Save(c.prompt); err != nil {
			t.Fatal(err)
		}
		res, err := lib.Run(context.Background(), protocol.PromptRunRequest{Name: c.prompt.Name, WorkspaceID: "ws-run", NewSession: true, ProfileID: profile.ID, Defaults: protocol.PromptRunSettings{Provider: "demo"}}, RunOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Session.ProfileName != c.want {
			t.Fatalf("prompt %s started a session from profile %q, want %q", c.prompt.Name, res.Session.ProfileName, c.want)
		}
	}
}

func TestNewSessionSettings(t *testing.T) {
	lib := &Library{config: func() protocol.DaemonConfig {
		return protocol.DaemonConfig{DefaultProvider: "claude", DefaultModel: "opus"}
	}}
	if got := lib.newSessionSettings(protocol.PromptRunSettings{Provider: "codex"}, protocol.PromptRunSettings{Provider: "claude", Model: "x", ModeID: "plan"}); got != (protocol.PromptRunSettings{Provider: "codex"}) {
		t.Fatalf("prompt provider = %+v", got)
	}
	if got := lib.newSessionSettings(protocol.PromptRunSettings{ModeID: "plan"}, protocol.PromptRunSettings{Provider: "codex", Model: "m", ModeID: "default"}); got != (protocol.PromptRunSettings{Provider: "codex", Model: "m", ModeID: "plan"}) {
		t.Fatalf("caller defaults = %+v", got)
	}
	if got := lib.newSessionSettings(protocol.PromptRunSettings{}, protocol.PromptRunSettings{}); got != (protocol.PromptRunSettings{Provider: "claude", Model: "opus"}) {
		t.Fatalf("daemon defaults = %+v", got)
	}
}

func TestFormatFileRoundTrip(t *testing.T) {
	p := protocol.SavedPrompt{Name: "deploy", Title: "Deploy", Description: "Ship it", Body: "Deploy to {{env}}.", Fields: []protocol.PromptField{{Name: "env", Type: protocol.PromptFieldSelect, Options: []string{"staging", "prod"}, Required: true}}, PromptRunSettings: protocol.PromptRunSettings{Provider: "codex", ModeID: "plan"}}
	b, err := FormatFile(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseFile("deploy", b)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != p.Title || got.Description != p.Description || got.Body != p.Body || got.Provider != "codex" || got.ModeID != "plan" || len(got.Fields) != 1 || !got.Fields[0].Required || got.Fields[0].Options[1] != "prod" {
		t.Fatalf("round trip = %+v\n%s", got, b)
	}
	plain, _ := FormatFile(protocol.SavedPrompt{Name: "plain", Body: "Just text"})
	if string(plain) != "Just text\n" {
		t.Fatalf("plain = %q", plain)
	}
}
