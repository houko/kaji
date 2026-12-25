//go:build !js

package secrets

import (
	"fmt"
	"strings"
	"testing"
)

func benchRedactor20() *Redactor {
	vals := make(map[string]string, 20)
	for i := range 20 {
		vals[fmt.Sprintf("SECRET_KEY_%02d", i)] = fmt.Sprintf("sk-live-proj%02d-a8f3b9c1d2e4f5067890abcdef", i)
	}
	return NewRedactor(vals)
}

func BenchmarkRedactor_StreamWrite_20Secrets_NoMatch(b *testing.B) {
	r := benchRedactor20()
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

func BenchmarkRedactor_StreamWrite_20Secrets_WithMatch(b *testing.B) {
	r := benchRedactor20()
	pieces := []string{
		"Checking configuration for service ",
		"with key sk-live-proj07-a8f3",
		"b9c1d2e4f5067890abcdef and continuing ",
		"normal output across several streamed tokens ",
		"until another token sk-live-proj15-a8f3b9c1",
		"d2e4f5067890abcdef appears at the end.",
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

func BenchmarkRedactor_Redact_20Secrets_4KB_NoMatch(b *testing.B) {
	r := benchRedactor20()
	text := strings.Repeat("2026-12-25 INFO processing request handler latency=1.2ms status=200 ok\n", 60)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = r.Redact(text)
	}
}

func BenchmarkRedactor_Redact_20Secrets_4KB_WithMatch(b *testing.B) {
	r := benchRedactor20()
	text := strings.Repeat("2026-12-25 INFO processing request handler latency=1.2ms status=200 ok\n", 30) +
		"Authorization: Bearer sk-live-proj03-a8f3b9c1d2e4f5067890abcdef\n" +
		strings.Repeat("2026-12-25 INFO finished request handler latency=0.8ms status=200 ok\n", 30)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = r.Redact(text)
	}
}

func BenchmarkRedactor_SafeCut_20Secrets(b *testing.B) {
	r := benchRedactor20()
	s := "The assistant is streaming a normal sentence with no secret prefix here."
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = r.SafeCut(s)
	}
}

func BenchmarkRedactor_CutTail_20Secrets(b *testing.B) {
	r := benchRedactor20()
	s := "normal leading output line from a build script running tests"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = r.CutTail(s)
	}
}

func BenchmarkRedactor_ValueStart_20Secrets(b *testing.B) {
	r := benchRedactor20()
	s := strings.Repeat("ordinary output line ", 20)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = r.ValueStart(s, len(s)/2)
	}
}

func TestRedactorEquivalenceEdgeCases(t *testing.T) {
	r := NewRedactor(map[string]string{
		"A":     "ABCD",
		"B":     "CDXY",
		"SHORT": "ABCE",
		"LONG":  "ABCDEF",
		"OVER":  "DEFGH",
		"DUP1":  "same-secret-val",
		"DUP2":  "same-secret-val",
	})
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"abc", "abc"},
		{"ABCD", "[REDACTED:A]"},
		{"ABCDEF", "[REDACTED:LONG]"},
		{"ABCDXY", "[REDACTED:A]XY"},
		{"xABCDEFGH!", "x[REDACTED:LONG]GH!"},
		{"xxABCEyy", "xx[REDACTED:SHORT]yy"},
		{"same-secret-val", "[REDACTED:DUP1]"},
	}
	for _, tc := range cases {
		if got := r.Redact(tc.in); got != tc.want {
			t.Errorf("Redact(%q) = %q, want %q", tc.in, got, tc.want)
		}
		// Verify byte-by-byte streaming produces exact same result as whole-string Redact.
		st := r.NewStream()
		var out strings.Builder
		for i := 0; i < len(tc.in); i++ {
			out.WriteString(st.Write(tc.in[i : i+1]))
		}
		out.WriteString(st.Flush())
		if out.String() != tc.want {
			t.Errorf("1-byte stream(%q) = %q, want %q", tc.in, out.String(), tc.want)
		}
	}
	if got := r.SafeCut("xABCDX"); got != 1 {
		t.Fatalf("SafeCut(xABCDX) = %d, want 1", got)
	}
	if got := r.ValueStart("xABCDy", 3); got != 1 {
		t.Fatalf("ValueStart(xABCDy, 3) = %d, want 1", got)
	}
	if got := r.ValueStart("xABCDy", 1); got != 1 {
		t.Fatalf("ValueStart(xABCDy, 1) = %d, want 1", got)
	}
	if got := r.CutTail("CDEFzzz"); got != 4 {
		t.Fatalf("CutTail(CDEFzzz) = %d, want 4", got)
	}
	if got := r.CutTail("zzz"); got != 0 {
		t.Fatalf("CutTail(zzz) = %d, want 0", got)
	}
}
