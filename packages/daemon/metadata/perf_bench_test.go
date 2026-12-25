//go:build !js

package metadata

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkReadProjectInstructions_YAML(b *testing.B) {
	dir := b.TempDir()
	yamlDoc := `worktree:
  setup: npm ci
metadataGeneration:
  title:
    instructions: Keep titles concise and imperative.
  branchName:
    instructions: Use feat/<slug> or fix/<slug>.
  commitMessage:
    instructions: Follow Conventional Commits.
  pullRequest:
    instructions: Include Summary and Testing sections.
`
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(yamlDoc), 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ins := ReadProjectInstructions(dir)
		if len(ins) != 4 {
			b.Fatalf("expected 4 instructions, got %d", len(ins))
		}
	}
}

func BenchmarkReadProjectInstructions_Missing(b *testing.B) {
	dir := b.TempDir()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if ins := ReadProjectInstructions(dir); len(ins) != 0 {
			b.Fatalf("expected empty, got %v", ins)
		}
	}
}

func BenchmarkResolveCandidates(b *testing.B) {
	opts := []protocol.AgentSelectOption{{ID: "low"}, {ID: "medium"}, {ID: "high"}}
	snaps := make([]protocol.ProviderSnapshotEntry, 0, 8)
	for p := range 8 {
		models := make([]protocol.AgentModelDefinition, 0, 20)
		for m := range 20 {
			id := fmt.Sprintf("provider-%d/model-%d-v1", p, m)
			label := fmt.Sprintf("Provider %d Model %d", p, m)
			if p == 5 && m == 15 {
				id = "claude-haiku-4-5"
				label = "Claude Haiku 4.5"
			}
			if p == 6 && m == 10 {
				id = "gpt-6-luna"
				label = "GPT-6 Luna"
			}
			models = append(models, protocol.AgentModelDefinition{
				ID:                      id,
				Label:                   label,
				IsDefault:               m == 0,
				ThinkingOptions:         opts,
				DefaultThinkingOptionID: "medium",
			})
		}
		snaps = append(snaps, protocol.ProviderSnapshotEntry{
			Provider: fmt.Sprintf("prov-%d", p),
			Status:   protocol.ProviderStatusReady,
			Enabled:  true,
			Models:   models,
		})
	}
	cur := &Candidate{Provider: "prov-0", Model: "provider-0/model-0-v1"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c := ResolveCandidates(snaps, protocol.MetadataGenerationConfig{}, cur)
		if len(c) < 3 {
			b.Fatalf("got %d candidates", len(c))
		}
	}
}

func BenchmarkBuildPrompt(b *testing.B) {
	prompt := "Write a concise git commit message for the changes below.\n\nFiles changed:\nM\tmain.go\t(+10 -2)"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := BuildPrompt(prompt, pullRequestSchema)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkExtractJSON_Plain(b *testing.B) {
	text := `{"title":"Optimize daemon hot paths","body":"## Summary\n- Cache config and prompts\n- Optimize process enumeration"}`
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := ExtractJSON(text)
		if len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkExtractJSON_Fenced(b *testing.B) {
	text := "Here is the JSON response:\n```json\n{\"title\":\"Optimize daemon hot paths\",\"body\":\"Details here\"}\n```\nHope this helps!"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := ExtractJSON(text)
		if !strings.HasPrefix(got, "{") {
			b.Fatalf("unexpected: %q", got)
		}
	}
}

func BenchmarkExtractJSON_Noisy(b *testing.B) {
	text := strings.Repeat("Some analysis mentioning {foo} and {bar: baz} before answering. ", 30) + `{"message":"Fix race in monitor"}`
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := ExtractJSON(text)
		if got != `{"message":"Fix race in monitor"}` {
			b.Fatalf("unexpected: %q", got)
		}
	}
}

func BenchmarkSessionTitlePrompt(b *testing.B) {
	reply := strings.Repeat("Investigated the hot paths in packages/daemon and found several bottlenecks. ", 200)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := SessionTitlePrompt("Optimize daemon performance", reply, "Keep it concise.", nil)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func TestReadProjectInstructionsCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	if ins := ReadProjectInstructions(dir); len(ins) != 0 {
		t.Fatalf("empty dir = %v", ins)
	}
	kajiPath := filepath.Join(dir, "kaji.yaml")
	if err := os.WriteFile(kajiPath, []byte("metadataGeneration:\n  title:\n    instructions: V1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ins := ReadProjectInstructions(dir)
	if ins[StyleTitle] != "V1" {
		t.Fatalf("after create = %v", ins)
	}
	ins[StyleTitle] = "mutated"
	if ins2 := ReadProjectInstructions(dir); ins2[StyleTitle] != "V1" {
		t.Fatalf("caller mutation leaked into cache: %v", ins2)
	}
	if err := os.WriteFile(kajiPath, []byte("metadataGeneration:\n  title:\n    instructions: V2 updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ins3 := ReadProjectInstructions(dir); ins3[StyleTitle] != "V2 updated" {
		t.Fatalf("after edit = %v", ins3)
	}
}

func TestSessionTitlePromptParity(t *testing.T) {
	// Verify SessionTitlePrompt produces exact same output as BuildMetadataPrompt + sessionTitleSeed.
	cases := []struct {
		prompt, reply, host string
		proj                ProjectInstructions
	}{
		{"Fix bug", "Found root cause in scheduler.", "Keep it short.", nil},
		{"", "Only reply text", "", ProjectInstructions{StyleTitle: "Custom style"}},
		{"Only prompt", "", "", nil},
		{"", "", "", nil},
		{"Long ASCII", strings.Repeat("abcdefghij", 300), "Host note", nil},
		{"Long UTF8", strings.Repeat("性能", 1500), "", nil},
	}
	for i, tc := range cases {
		got := SessionTitlePrompt(tc.prompt, tc.reply, tc.host, tc.proj)
		want := BuildMetadataPrompt(PromptOptions{
			Contract:         sessionTitleContract,
			Styles:           sessionTitleStyles,
			HostInstructions: tc.host,
			Project:          tc.proj,
			After:            "Return JSON only with a single field 'title'.",
			Trailing:         sessionTitleSeed(tc.prompt, tc.reply),
		})
		if got != want {
			t.Fatalf("case %d mismatch:\ngot:\n%s\nwant:\n%s", i, got, want)
		}
	}
}

func TestIsValidJSONStringParity(t *testing.T) {
	samples := []string{
		`{}`,
		`[]`,
		`{"a":1,"b":"hello\n\"world\"","c":[true,false,null,-3.14e+2]}`,
		`{"unicode":"\u0041\u4e2d"}`,
		`{bad}`,
		`{"trailing":1,}`,
		`{"leadzero":01}`,
		`{"unterminated":"abc`,
		`{"ctrl":"a` + "\x01" + `b"}`,
		`{"extra":1} junk`,
		`""`,
		`123`,
	}
	for _, s := range samples {
		got := isValidJSONString(s)
		want := json.Valid([]byte(s))
		if got != want {
			t.Fatalf("isValidJSONString(%q) = %v, want %v", s, got, want)
		}
	}
}
