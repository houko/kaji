//go:build !js

package prompts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aymerick/raymond"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkBuiltins(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list := Builtins()
		if len(list) == 0 {
			b.Fatal("empty builtins")
		}
	}
}

func BenchmarkLoadRepo(b *testing.B) {
	dir := b.TempDir()
	kajiYAML := `prompts:
  - name: triage
    title: Triage
    description: Triage an issue
    body: "Triage {{ticket}} in {{workspace}}"
    fields:
      - name: ticket
        required: true
`
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(kajiYAML), 0o644); err != nil {
		b.Fatal(err)
	}
	promptsDir := filepath.Join(dir, ".kaji", "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		b.Fatal(err)
	}
	for i := range 20 {
		content := fmt.Sprintf("---\ntitle: Prompt %d\ndescription: Run check %d on the current workspace\nprovider: claude\nmodeId: plan\nfields:\n  - name: target\n    default: all\n---\nPlease inspect {{target}} on branch {{branch}}.\n{{#if diff_files}}\nChanged files:\n{{diff_files}}\n{{/if}}\n", i, i)
		if err := os.WriteFile(filepath.Join(promptsDir, fmt.Sprintf("check-%02d.md", i)), []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list, err := LoadRepo(dir)
		if err != nil || len(list) != 21 {
			b.Fatalf("LoadRepo = %d, %v", len(list), err)
		}
	}
}

func BenchmarkRender_Template(b *testing.B) {
	p := protocol.SavedPrompt{
		Name: "review",
		Body: "Please review the current workspace changes on {{branch}} (base {{base}}) for bugs, edge cases, and test gaps.{{#if focus}} Focus: {{focus}}{{/if}}{{#if urgent}} Priority: HIGH.{{else}} Priority: normal.{{/if}}{{#if diff_files}}\n\nChanged files:\n{{diff_files}}{{/if}}",
		Fields: []protocol.PromptField{
			{Name: "focus", Default: "concurrency"},
			{Name: "urgent", Type: protocol.PromptFieldBool, Default: "true"},
		},
	}
	vals := map[string]string{"focus": "performance and caching", "urgent": "true"}
	vars := map[string]string{
		protocol.PromptVarBranch:    "perf/track-11",
		protocol.PromptVarBase:      "main",
		protocol.PromptVarDiffFiles: "- packages/daemon/prompts/render.go (+40 -5)\n- packages/daemon/prompts/files.go (+80 -10)",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, err := Render(p, vals, vars)
		if err != nil || len(out) == 0 {
			b.Fatalf("Render failed: %v", err)
		}
	}
}

func BenchmarkRender_Plain(b *testing.B) {
	p := protocol.SavedPrompt{
		Name: "plain",
		Body: "Run the full test suite and report any flaky or slow tests with timings.",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, err := Render(p, nil, nil)
		if err != nil || len(out) == 0 {
			b.Fatalf("Render failed: %v", err)
		}
	}
}

func BenchmarkSplitFrontMatter(b *testing.B) {
	doc := []byte("---\ntitle: Deploy\ndescription: Ship changes\nprovider: codex\nmodeId: full-access\n---\n" + strings.Repeat("Step details and instructions for the agent.\n", 100))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		front, body, ok := splitFrontMatter(doc)
		if !ok || len(front) == 0 || len(body) == 0 {
			b.Fatal("unexpected split")
		}
	}
}

func BenchmarkMerge(b *testing.B) {
	builtins := Builtins()
	daemon := make([]protocol.SavedPrompt, 20)
	for i := range daemon {
		daemon[i] = protocol.SavedPrompt{Name: fmt.Sprintf("daemon-%02d", i), Body: "body", Scope: protocol.PromptScopeDaemon}
	}
	daemon[0].Name = "review"
	repo := make([]protocol.SavedPrompt, 20)
	for i := range repo {
		repo[i] = protocol.SavedPrompt{Name: fmt.Sprintf("repo-%02d", i), Body: "body", Scope: protocol.PromptScopeRepo}
	}
	repo[0].Name = "review"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := Merge(repo, daemon, builtins)
		if len(got) == 0 {
			b.Fatal("empty merge")
		}
	}
}

func BenchmarkDiffFileList(b *testing.B) {
	files := make([]git.DiffStat, 250)
	for i := range files {
		files[i] = git.DiffStat{
			Path:      fmt.Sprintf("packages/daemon/module_%02d/handler_%03d.go", i%10, i),
			Additions: i*3 + 1,
			Deletions: i % 17,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := DiffFileList(files)
		if len(out) == 0 {
			b.Fatal("empty diff list")
		}
	}
}

func TestFastTemplateParityWithRaymond(t *testing.T) {
	cases := []struct {
		name     string
		prompt   protocol.SavedPrompt
		values   map[string]string
		vars     map[string]string
		wantFast bool
	}{
		{
			name: "if-else-bool-and-strings",
			prompt: protocol.SavedPrompt{
				Name: "fix",
				Body: "Fix {{issue}} on {{branch}}.{{#if urgent}} Urgent!{{else}} Normal.{{/if}}{{#unless quiet}} Loud {{urgent}}{{/unless}} <{{tag}}>",
				Fields: []protocol.PromptField{
					{Name: "issue", Required: true},
					{Name: "urgent", Type: protocol.PromptFieldBool},
					{Name: "quiet", Type: protocol.PromptFieldBool, Default: "false"},
					{Name: "tag", Default: "a&b"},
				},
			},
			values:   map[string]string{"issue": "#42 <script>", "urgent": "true"},
			vars:     map[string]string{"branch": "feat/x"},
			wantFast: true,
		},
		{
			name: "chained-else-if-and-comments-and-whitespace-strip",
			prompt: protocol.SavedPrompt{
				Name: "chain",
				Body: "{{! comment }}\n{{#if a}}\nA={{a}}\n{{else if b}}\nB={{b}}\n{{else}}\nNONE\n{{/if}}\n{{~#if c~}}C={{{c}}}{{~/if~}}",
				Fields: []protocol.PromptField{
					{Name: "a"},
					{Name: "b"},
					{Name: "c"},
				},
			},
			values:   map[string]string{"b": "beta", "c": "gamma"},
			wantFast: true,
		},
		{
			name: "field-overrides-var",
			prompt: protocol.SavedPrompt{
				Name:   "override",
				Body:   "{{x}}|{{missing}}|{{flag}}",
				Fields: []protocol.PromptField{{Name: "x", Default: "from-field"}, {Name: "flag", Type: protocol.PromptFieldBool, Default: "false"}},
			},
			vars:     map[string]string{"x": "from-var"},
			wantFast: true,
		},
		{
			name: "fallback-log-helper",
			prompt: protocol.SavedPrompt{
				Name: "quiet",
				Body: `a{{log "secret"}}b`,
			},
			wantFast: false,
		},
		{
			name: "fallback-with-block",
			prompt: protocol.SavedPrompt{
				Name:   "with",
				Body:   `{{#with x}}yes{{/with}}`,
				Fields: []protocol.PromptField{{Name: "x", Default: "ok"}},
			},
			wantFast: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := cachedTemplate(tc.prompt.Body)
			if err != nil {
				t.Fatalf("cachedTemplate: %v", err)
			}
			if (ct.fast != nil) != tc.wantFast {
				t.Fatalf("fast compiled = %v, want %v", ct.fast != nil, tc.wantFast)
			}
			got, err := Render(tc.prompt, tc.values, tc.vars)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			// Compare directly against raymond.Exec.
			ctx := make(map[string]any, len(tc.vars)+len(tc.prompt.Fields))
			for k, v := range tc.vars {
				ctx[k] = raymond.SafeString(v)
			}
			for _, f := range tc.prompt.Fields {
				v, ok := tc.values[f.Name]
				if !ok {
					v = f.Default
				}
				v = strings.TrimSpace(v)
				if f.EffectiveType() == protocol.PromptFieldBool {
					ctx[f.Name] = v == "true"
				} else {
					ctx[f.Name] = raymond.SafeString(v)
				}
			}
			wantRaw, err := ct.tpl.Exec(ctx)
			if err != nil {
				t.Fatalf("raymond Exec: %v", err)
			}
			want := strings.TrimSpace(wantRaw)
			if got != want {
				t.Fatalf("Render = %q, want %q", got, want)
			}
		})
	}
}

func TestLoadRepoCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	promptsDir := filepath.Join(dir, ".kaji", "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pPath := filepath.Join(promptsDir, "alpha.md")
	if err := os.WriteFile(pPath, []byte("---\ntitle: Alpha V1\n---\nBody V1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadRepo(dir)
	if err != nil || len(got) != 1 || got[0].Title != "Alpha V1" || got[0].Body != "Body V1" {
		t.Fatalf("initial LoadRepo = %+v, %v", got, err)
	}
	// Mutating returned slice must not corrupt cache.
	got[0].Title = "Mutated"
	got2, _ := LoadRepo(dir)
	if got2[0].Title != "Alpha V1" {
		t.Fatalf("cache corrupted by caller mutation: %+v", got2[0])
	}
	// Editing file in place must invalidate cache.
	if err := os.WriteFile(pPath, []byte("---\ntitle: Alpha V2 updated\n---\nBody V2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got3, err := LoadRepo(dir)
	if err != nil || len(got3) != 1 || got3[0].Title != "Alpha V2 updated" || got3[0].Body != "Body V2" {
		t.Fatalf("after in-place edit = %+v, %v", got3, err)
	}
	// Adding a second file must invalidate cache.
	if err := os.WriteFile(filepath.Join(promptsDir, "beta.md"), []byte("Beta body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got4, err := LoadRepo(dir)
	if err != nil || len(got4) != 2 {
		t.Fatalf("after add = %+v, %v", got4, err)
	}
}

func TestMergeSortedFastPathParity(t *testing.T) {
	builtins := Builtins()
	daemon := []protocol.SavedPrompt{
		{Name: "alpha", Body: "d-alpha", Scope: protocol.PromptScopeDaemon},
		{Name: "review", Body: "d-review", Scope: protocol.PromptScopeDaemon},
		{Name: "zebra", Body: "d-zebra", Scope: protocol.PromptScopeDaemon},
	}
	repo := []protocol.SavedPrompt{
		{Name: "beta", Body: "r-beta", Scope: protocol.PromptScopeRepo},
		{Name: "review", Body: "r-review", Scope: protocol.PromptScopeRepo},
		{Name: "zebra", Body: "r-zebra", Scope: protocol.PromptScopeRepo},
	}
	got := Merge(repo, daemon, builtins)
	// Force slow path by reversing one input and compare results.
	revDaemon := []protocol.SavedPrompt{daemon[2], daemon[1], daemon[0]}
	want := Merge(repo, revDaemon, builtins)
	if len(got) != len(want) {
		t.Fatalf("len got=%d want=%d", len(got), len(want))
	}
	for i := range want {
		if got[i].Name != want[i].Name || got[i].Body != want[i].Body || got[i].Scope != want[i].Scope || len(got[i].Shadows) != len(want[i].Shadows) {
			t.Fatalf("idx %d mismatch:\ngot =%+v\nwant=%+v", i, got[i], want[i])
		}
		for j := range want[i].Shadows {
			if got[i].Shadows[j] != want[i].Shadows[j] {
				t.Fatalf("idx %d shadow[%d] got=%v want=%v", i, j, got[i].Shadows[j], want[i].Shadows[j])
			}
		}
	}
}
