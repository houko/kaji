//go:build !js

package prompts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
