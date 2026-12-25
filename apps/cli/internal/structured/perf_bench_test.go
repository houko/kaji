package structured

import (
	"strings"
	"testing"
)

func BenchmarkParseSchema(b *testing.B) {
	src := []byte(verdictSchema)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s, err := ParseSchema(src)
		if err != nil || s == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBasePrompt(b *testing.B) {
	s, err := ParseSchema([]byte(verdictSchema))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.BasePrompt("Review the pull request diff and report verdict plus issues.")
	}
}

func BenchmarkExtractJSONFenced(b *testing.B) {
	reply := strings.Repeat("Analyzing file changes and verifying invariants.\n", 80) +
		"```json\n" +
		`{"verdict":"pass","issues":["minor formatting in foo.go","add edge case test"]}` +
		"\n```\nDone.\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := ExtractJSON(reply); got == "" || got[0] != '{' {
			b.Fatalf("unexpected %q", got)
		}
	}
}

func BenchmarkExtractJSONProseWithBraces(b *testing.B) {
	// Long agent explanation containing Go/log snippets with unmatched braces before the final JSON payload.
	reply := strings.Repeat("log line with {unclosed brace and [bracket in prose\n", 200) +
		`{"verdict":"pass","issues":["checked all files"]}`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := ExtractJSON(reply); got == "" || got[0] != '{' {
			b.Fatalf("unexpected %q", got)
		}
	}
}

func TestExtractJSONEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"emptyObj", "prefix {} suffix", `{}`},
		{"emptyArr", "prefix [] suffix", `[]`},
		{"unclosedThenValid", `log {unclosed {"a": [1, 2]} tail`, `{"a": [1, 2]}`},
		{"nestedBraceInProse", `{ { "a": 1 }`, `{ "a": 1 }`},
		{"arrayWithValues", `result: [true, false, null, -3.5, "ok"] done`, `[true, false, null, -3.5, "ok"]`},
		{"plainFenceNoLang", "hi\n```\n{\"ok\":true}\n```\nbye", `{"ok":true}`},
	}
	for _, tc := range cases {
		if got := ExtractJSON(tc.in); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseSchemaCacheIsolation(t *testing.T) {
	src := []byte(verdictSchema)
	s1, err := ParseSchema(src)
	if err != nil {
		t.Fatal(err)
	}
	// Mutating caller buffer after ParseSchema must not corrupt the cached schema.
	src[0] = 'X'
	s2, err := ParseSchema([]byte(verdictSchema))
	if err != nil {
		t.Fatal(err)
	}
	if s1 != s2 {
		t.Fatal("expected cache hit for identical schema bytes")
	}
	if _, err := ParseSchema(src); err == nil {
		t.Fatal("expected mutated invalid schema to fail")
	}
}
