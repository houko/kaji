//go:build !js

package secrets

import (
	"fmt"
	"strings"
	"testing"
)

func benchRedactor20Diverse() *Redactor {
	prefixes := []string{
		"ghp_", "xoxb-", "AKIA", "glpat-", "npm_", "AIza", "ya29.", "eyJhb", "sk_live_", "rk_live_",
		"whsec_", "SG.ab", "hf_XY", "dop_v1", "lin_api", "figd_", "sbp_12", "pk_test", "Bearer9", "tkn_98",
	}
	vals := make(map[string]string, len(prefixes))
	for i, p := range prefixes {
		vals[fmt.Sprintf("DIVERSE_%02d", i)] = fmt.Sprintf("%s%02d-a8f3b9c1d2e4f5067890abcdef", p, i)
	}
	return NewRedactor(vals)
}

func BenchmarkRedactor_StreamWrite_20DiverseSecrets_NoMatch(b *testing.B) {
	r := benchRedactor20Diverse()
	pieces := make([]string, 200)
	for i := range pieces {
		pieces[i] = fmt.Sprintf("token_%04d text ", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		st := r.NewStream()
		for _, p := range pieces {
			_ = st.Write(p)
		}
		_ = st.Flush()
	}
}

func BenchmarkRedactor_Redact_20DiverseSecrets_4KB_NoMatch(b *testing.B) {
	r := benchRedactor20Diverse()
	text := strings.Repeat("2026-12-25 INFO processing request handler latency=1.2ms status=200 ok\n", 60)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = r.Redact(text)
	}
}

func TestRedactorWuManberAndPairFilterParity(t *testing.T) {
	r := benchRedactor20Diverse()
	samples := []string{
		"",
		"normal log line without any secrets",
		"prefix ghp_00-a8f3b9c1d2e4f5067890abcdef suffix",
		"two secrets xoxb-01-a8f3b9c1d2e4f5067890abcdef and tkn_9819-a8f3b9c1d2e4f5067890abcdef!",
		"near miss ghp_00-a8f3b9c1d2e4f5067890abcdeX and partial AKIA02",
		strings.Repeat("2026-12-25 INFO ok ", 40) + "Bearer918-a8f3b9c1d2e4f5067890abcdef" + strings.Repeat(" tail", 20),
	}
	for _, s := range samples {
		want := r.redactSimple(s)
		if got := r.Redact(s); got != want {
			t.Fatalf("Redact(%q) = %q, want %q", s, got, want)
		}
		// 1-byte streaming must match whole-string Redact identically.
		st := r.NewStream()
		var b strings.Builder
		for i := 0; i < len(s); i++ {
			b.WriteString(st.Write(s[i : i+1]))
		}
		b.WriteString(st.Flush())
		if b.String() != want {
			t.Fatalf("1-byte stream(%q) = %q, want %q", s, b.String(), want)
		}
		// Chunked streaming (7-byte pieces) must match too.
		st7 := r.NewStream()
		var b7 strings.Builder
		for i := 0; i < len(s); i += 7 {
			b7.WriteString(st7.Write(s[i:min(i+7, len(s))]))
		}
		b7.WriteString(st7.Flush())
		if b7.String() != want {
			t.Fatalf("7-byte stream(%q) = %q, want %q", s, b7.String(), want)
		}
	}
}
