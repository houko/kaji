//go:build !js

package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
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

type benchMetadataProvider struct {
	id    string
	snap  protocol.ProviderSnapshotEntry
	reply string
}

func (p *benchMetadataProvider) ID() string { return p.id }
func (p *benchMetadataProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return p.snap
}
func (p *benchMetadataProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (p *benchMetadataProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (p *benchMetadataProvider) RunTurn(_ context.Context, _ providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	return providers.TurnResult{LastText: p.reply}, nil
}

type benchMetadataSource struct {
	p     *benchMetadataProvider
	snaps []protocol.ProviderSnapshotEntry
}

func (s benchMetadataSource) Get(id string) (providers.Provider, bool) {
	if id == s.p.id {
		return s.p, true
	}
	return nil, false
}

func (s benchMetadataSource) Snapshots(context.Context) []protocol.ProviderSnapshotEntry {
	return s.snaps
}

func makeBenchMarkdownReply() string {
	var sb strings.Builder
	sb.WriteString("## Summary of Changes\n\n")
	for i := range 6 {
		fmt.Fprintf(&sb, "Updated `packages/daemon/metadata/service_%d.go` and verified retry behavior in [the design doc](https://example.com/docs/retry?step=%d&mode=fast).\n\n", i, i)
		sb.WriteString("```go\nfunc retry(n int) int {\n\treturn n * 2\n}\n```\n\n")
		fmt.Fprintf(&sb, "1. Run `go test ./packages/daemon/metadata` and check internal/queue/worker_%d.go.\n2. Inspect ~/notes/release_%d.md and /var/log/kaji/daemon.log for anomalies.\n\n", i, i)
	}
	sb.WriteString("---\n\n<details>raw output</details>\n\n`v0.2.159`\n")
	return sb.String()
}

func BenchmarkSplitReply(b *testing.B) {
	reply := makeBenchMarkdownReply()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		blocks := splitReply(reply)
		if len(blocks) == 0 {
			b.Fatal("empty blocks")
		}
	}
}

func BenchmarkTranslateReplyPrep(b *testing.B) {
	reply := makeBenchMarkdownReply()
	all := splitReply(reply)
	var prose []string
	for _, blk := range all {
		if blk.prose {
			prose = append(prose, blk.text)
		}
	}
	payload, err := json.Marshal(translationReply{Translations: prose})
	if err != nil {
		b.Fatal(err)
	}
	bp := &benchMetadataProvider{
		id: "small",
		snap: protocol.ProviderSnapshotEntry{
			Provider: "small",
			Status:   protocol.ProviderStatusReady,
			Enabled:  true,
			Models:   []protocol.AgentModelDefinition{{ID: "small-1", IsDefault: true, IsSelectable: true}},
		},
		reply: string(payload),
	}
	src := benchMetadataSource{p: bp, snaps: []protocol.ProviderSnapshotEntry{bp.snap}}
	cfg := protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: bp.id}}}
	svc := NewService(nil, func() ProviderSource { return src }, func() protocol.MetadataGenerationConfig { return cfg })
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := svc.TranslateReply(ctx, "/repo", reply, "zh-Hans", nil)
		if err != nil || len(got) == 0 {
			b.Fatalf("TranslateReply err=%v len=%d", err, len(got))
		}
	}
}

func BenchmarkPromptKeeps(b *testing.B) {
	noFence := "/review please inspect @packages/daemon/metadata/translate.go and @packages/daemon/usage/service.go, check https://github.com/yldm-ai/kaji/pull/617?tab=files, run `go test -race ./packages/daemon/...`, and compare with ~/docs/perf.md and /tmp/pprof.txt using $perf-audit."
	withFence := noFence + "\n\n```go\nfunc benchmarkLoop() {\n\tfor i := 0; i < 100; i++ {\n\t\tfmt.Println(i)\n\t}\n}\n```\n\nAlso check src/app/main.ts and ~~~\nSELECT * FROM usage_records;\n~~~\n"

	b.Run("no_fences", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			keeps := promptKeeps(noFence)
			if len(keeps) < 5 {
				b.Fatalf("unexpected keeps=%d", len(keeps))
			}
		}
	})
	b.Run("with_fences", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			keeps := promptKeeps(withFence)
			if len(keeps) < 7 {
				b.Fatalf("unexpected keeps=%d", len(keeps))
			}
		}
	})
}

func BenchmarkImprovePromptPrep(b *testing.B) {
	draft := "/review please inspect @packages/daemon/metadata/translate.go and check https://github.com/yldm-ai/kaji/pull/617, then run `go test -race ./packages/daemon/metadata` and update src/app/main.ts"
	payload, err := json.Marshal(improvedPrompt{Prompt: draft})
	if err != nil {
		b.Fatal(err)
	}
	bp := &benchMetadataProvider{
		id: "small",
		snap: protocol.ProviderSnapshotEntry{
			Provider: "small",
			Status:   protocol.ProviderStatusReady,
			Enabled:  true,
			Models:   []protocol.AgentModelDefinition{{ID: "small-1", IsDefault: true, IsSelectable: true}},
		},
		reply: string(payload),
	}
	src := benchMetadataSource{p: bp, snaps: []protocol.ProviderSnapshotEntry{bp.snap}}
	cfg := protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: bp.id}}}
	svc := NewService(nil, func() ProviderSource { return src }, func() protocol.MetadataGenerationConfig { return cfg })
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := svc.ImprovePrompt(ctx, "/repo", draft, nil)
		if err != nil || len(got) == 0 {
			b.Fatalf("ImprovePrompt err=%v", err)
		}
	}
}

func BenchmarkCommitMessagePrompt(b *testing.B) {
	files := make([]git.DiffStat, 40)
	for i := range files {
		files[i] = git.DiffStat{
			Change:    "M",
			Path:      fmt.Sprintf("packages/daemon/module_%02d/handler.go", i),
			Additions: 15 + i,
			Deletions: 4 + i%7,
		}
	}
	diff := git.MetadataDiff{
		Files: files,
		Patch: strings.Repeat("@@ -10,6 +10,9 @@\n-oldLine()\n+newLine()\n", 1500),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := CommitMessagePrompt(diff, "Use conventional commits.", ProjectInstructions{StyleCommitMessage: "Keep under 60 chars."})
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkSessionRecapPrep(b *testing.B) {
	history := strings.Repeat("User: Check why the webhook queue stalled.\nAssistant: Found the lock contention in sender.go and added a regression test.\n", 25)
	payload, err := json.Marshal(sessionRecapReply{Recap: "I isolated the lock contention in sender.go and added a regression test. Ready to open the PR when you confirm."})
	if err != nil {
		b.Fatal(err)
	}
	bp := &benchMetadataProvider{
		id: "small",
		snap: protocol.ProviderSnapshotEntry{
			Provider: "small",
			Status:   protocol.ProviderStatusReady,
			Enabled:  true,
			Models:   []protocol.AgentModelDefinition{{ID: "small-1", IsDefault: true, IsSelectable: true}},
		},
		reply: string(payload),
	}
	src := benchMetadataSource{p: bp, snaps: []protocol.ProviderSnapshotEntry{bp.snap}}
	cfg := protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: bp.id}}}
	svc := NewService(nil, func() ProviderSource { return src }, func() protocol.MetadataGenerationConfig { return cfg })
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, got, err := svc.GenerateSessionRecap(ctx, "/repo", "", history, nil)
		if err != nil || len(got) == 0 {
			b.Fatalf("GenerateSessionRecap err=%v", err)
		}
	}
}

func BenchmarkWrittenIn(b *testing.B) {
	english := "## Summary\n\nThe sender in `packages/daemon/eventhooks/sender.go` now retries up to five times, and each wait is twice as long as the one before. Should I change the checkout in the same way, or leave it for another day?\n\n```go\nfunc retry(n int) int {\n\treturn n * 2\n}\n```\n\n1. Run `go test ./packages/daemon/eventhooks` and inspect internal/queue/worker.go.\n2. Let me know if you want me to push the branch now.\n"
	chineseMixed := "## 更新说明\n\n我更新了 `packages/daemon/metadata/translate.go`，把 `WrittenIn` 和 `proseOf` 的字符串分配消除了，并缓存了 BCP 47 语言标签。\n\n```go\nfunc retry(n int) int {\n\treturn n * 2\n}\n```\n\n1. 跑 `go test ./packages/daemon/metadata` 检查 internal/queue/worker.go。\n2. 所有测试都通过了，没有行为变化。\n"
	japaneseCode := "変更しました。\n\n```go\n// Wait doubles each time, up to the limit that the caller has set for it.\nwait *= 2\n```\n\n`go test ./sender/internal/queue` は通ります。送信処理の再試行回数を五回に変更し、単体試験の全件成功を確認しました。"

	b.Run("english_markdown", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !WrittenIn(english, "en") {
				b.Fatal("expected en")
			}
		}
	})
	b.Run("chinese_mixed", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !WrittenIn(chineseMixed, "zh-Hans") {
				b.Fatal("expected zh-Hans")
			}
		}
	})
	b.Run("japanese_code", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !WrittenIn(japaneseCode, "ja") {
				b.Fatal("expected ja")
			}
		}
	})
}

func BenchmarkProseOf(b *testing.B) {
	whole := "Updated `packages/daemon/metadata/service_0.go` and verified retry behavior in [the design doc](https://example.com/docs/retry?step=0&mode=fast) and internal/queue/worker_0.go plus ~/notes/release_0.md and /var/log/kaji/daemon.log."
	keep := []string{
		"packages/daemon/metadata/service_0.go",
		"https://example.com/docs/retry?step=0&mode=fast",
		"internal/queue/worker_0.go",
		"~/notes/release_0.md",
		"/var/log/kaji/daemon.log",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := proseOf(whole, keep)
		if len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkLanguageOf(b *testing.B) {
	english := strings.Repeat("The sender now retries up to five times, and each wait is twice as long as the one before. ", 20)
	chineseMixed := strings.Repeat("我更新了 README，把 sender 的 retry 改成 exponential backoff，测试全部通过。", 15)
	b.Run("english", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := languageOf(english); got != "en" {
				b.Fatalf("got %q", got)
			}
		}
	})
	b.Run("chinese_mixed", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := languageOf(chineseMixed); got != "zh" {
				b.Fatalf("got %q", got)
			}
		}
	})
}

func BenchmarkFollowTitlePrompt(b *testing.B) {
	history := strings.Repeat("User: Check why the webhook queue stalled.\nAssistant: Found the lock contention in sender.go and added a regression test.\n", 25)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := FollowTitlePrompt("Fix webhook queue lock contention", history, "Keep it concise.", ProjectInstructions{StyleTitle: "Sentence case."})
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

func TestScanReplyPathsParity(t *testing.T) {
	samples := []string{
		"",
		"no slashes here",
		"and/or 50/50 a/b",
		"~/notes/todo.md ./sender ../parent/file.go /var/log/a.log",
		"a~b/c a/~b a/~b/c a/b~c a/b~c/d a/b~",
		"a/b. a/b.c a/b./c a/b.c/d~e a/b/c.",
		"Look at internal/queue/worker.go and https://example.com/retry?a=1&b=2!",
		"中文/tmp/build.log和src/app.ts结束",
		"/// /a /a/ a/ ~/~ ~/a~b/c~d",
	}
	for _, s := range samples {
		want := replyPath.FindAllString(s, -1)
		var got []string
		scanReplyPaths(s, func(p string) { got = append(got, p) })
		if len(got) != len(want) {
			t.Fatalf("scanReplyPaths(%q) = %q, want %q", s, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("scanReplyPaths(%q)[%d] = %q, want %q", s, i, got[i], want[i])
			}
		}
	}
}

func TestTranslationSchemaParity(t *testing.T) {
	for _, n := range []int{1, 3, 32, 50} {
		got := translationSchema(n).marshaled
		raw := map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"translations"},
			"properties": map[string]any{
				"translations": map[string]any{
					"type":     "array",
					"minItems": n,
					"maxItems": n,
					"items":    map[string]any{"type": "string", "minLength": 1},
				},
			},
		}
		wantBytes, err := json.MarshalIndent(raw, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if got != string(wantBytes) {
			t.Fatalf("translationSchema(%d) mismatch:\ngot:\n%s\nwant:\n%s", n, got, string(wantBytes))
		}
	}
}

func TestHasProseAndCollapseSpacesParity(t *testing.T) {
	refHasProse := func(whole string, keep []string) bool {
		for _, k := range keep {
			whole = strings.ReplaceAll(whole, k, "")
		}
		for _, r := range whole {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r >= 0x80 && strings.ContainsAny(string(r), "中文") {
				return true
			}
		}
		return false
	}
	proseCases := []struct {
		whole string
		keep  []string
	}{
		{"`v1.4.2`", []string{"v1.4.2"}},
		{"See `sender.go`.", []string{"sender.go"}},
		{"a/b.go + c/d.go", []string{"a/b.go", "c/d.go"}},
		{"中文 `code`", []string{"code"}},
		{"ab", []string{"", "ab"}},
		{"axby", []string{"x", "y", "ab"}},
		{"12345 --- !!!", nil},
		{strings.Repeat("x", 600) + " word", []string{strings.Repeat("x", 600)}},
	}
	for _, tc := range proseCases {
		got := hasProse(tc.whole, tc.keep)
		want := refHasProse(tc.whole, tc.keep)
		if got != want {
			t.Fatalf("hasProse(%q, %q) = %v, want %v", tc.whole, tc.keep, got, want)
		}
	}

	for _, s := range []string{"", "already clean.", "  leading", "trailing ", "two  spaces", "line1\nline2\tline3", "中文  测试"} {
		want := strings.Join(strings.Fields(s), " ")
		if got := collapseSpaces(s); got != want {
			t.Fatalf("collapseSpaces(%q) = %q, want %q", s, got, want)
		}
	}
}

func TestScanPromptReferencesParity(t *testing.T) {
	samples := []string{
		"",
		"plain words without references",
		"make the sender retry and/or give up, 50/50 w/o a limit",
		"fix @internal/queue/worker.go, see (https://example.com/a?b=1&c=2). then `go test ./...`",
		"看一下/tmp/build.log和src/app.ts，用$review检查~/notes/todo.md。",
		"/goal ship it",
		"foo-http://example.com/a foo-https://example.com/a?x=1&y=2#frag",
		"foo.bar/baz foo-/bar foo-./bar foo-../bar foo-.../bar foo~/bar",
		"foo@bar/baz foo@bar/baz.go @a@b/c.d @/a.b $skill-1 $ @",
		"http:// https:// http:///a.b http/a.b a/b.c-d a/b..c a/b.c/d.e a/b.c/d a/.hidden a/b.",
		"`unclosed backtick\n`next line` `` `a` `a\nb`",
		"prefix`code`suffix @user:tag#123 ~/a/b ./a/b ../a/b /a/b",
	}
	for _, s := range samples {
		want := promptReference.FindAllString(s, -1)
		var got []string
		scanPromptReferences(s, func(m string) { got = append(got, m) })
		if len(got) != len(want) {
			t.Fatalf("scanPromptReferences(%q) = %q, want %q", s, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("scanPromptReferences(%q)[%d] = %q, want %q", s, i, got[i], want[i])
			}
		}
	}
}

func TestCountScriptUnicodeParity(t *testing.T) {
	var buf [4]byte
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		n := utf8.EncodeRune(buf[:], r)
		s := string(buf[:n])
		gotHan, gotKana, gotWords, gotInWord := countScript(s, 0, 0, 0, false)
		wantLatin := unicode.Is(unicode.Latin, r)
		wantHan, wantKana, wantWords := 0, 0, 0
		switch {
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			wantKana = 1
		case unicode.Is(unicode.Han, r):
			wantHan = 1
		case wantLatin:
			wantWords = 1
		}
		if gotHan != wantHan || gotKana != wantKana || gotWords != wantWords || gotInWord != wantLatin {
			t.Fatalf("rune U+%04X: got (%d,%d,%d,%v), want (%d,%d,%d,%v)",
				r, gotHan, gotKana, gotWords, gotInWord, wantHan, wantKana, wantWords, wantLatin)
		}
	}
}

func TestProseOfAndFollowTitlePromptParity(t *testing.T) {
	refProseOf := func(whole string, keep []string) string {
		for _, k := range keep {
			whole = strings.ReplaceAll(whole, k, " ")
		}
		return whole
	}
	for _, tc := range []struct {
		whole string
		keep  []string
	}{
		{"plain text", nil},
		{"see `a.go` and `b.go`", []string{"a.go"}},
		{"see `a.go` and `b.go` and `a.go`", []string{"a.go", "b.go"}},
		{"aaaa", []string{"aa", "a"}},
		{"abc", []string{"", "b"}},
		{"no match here", []string{"foo", "bar"}},
		{strings.Repeat("word /tmp/a.log ", 60), []string{"/tmp/a.log", "missing"}},
	} {
		if got, want := proseOf(tc.whole, tc.keep), refProseOf(tc.whole, tc.keep); got != want {
			t.Fatalf("proseOf(%q, %q) = %q, want %q", tc.whole, tc.keep, got, want)
		}
	}

	got := FollowTitlePrompt("Fix bug", "  User: hi\nAssistant: ok  ", "Host note", ProjectInstructions{StyleTitle: "Custom"})
	want := BuildMetadataPrompt(PromptOptions{
		Contract:         followTitleContract,
		Styles:           sessionTitleStyles,
		HostInstructions: "Host note",
		Project:          ProjectInstructions{StyleTitle: "Custom"},
		After:            "Return JSON only with a single field 'title'.",
		Trailing:         "<present-title>\nFix bug\n</present-title>\n\n<conversation>\nUser: hi\nAssistant: ok\n</conversation>",
	})
	if got != want {
		t.Fatalf("FollowTitlePrompt mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
