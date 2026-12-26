//go:build !js

package worktree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func BenchmarkMeasureSpace(b *testing.B) {
	dir := b.TempDir()
	payload := make([]byte, 128)
	writeF := func(rel string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, payload, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 600 {
		writeF(fmt.Sprintf("node_modules/pkg%02d/lib/file%03d.js", i%20, i))
	}
	for i := range 600 {
		writeF(fmt.Sprintf("packages/app%02d/src/file%03d.ts", i%10, i))
	}
	for i := range 400 {
		writeF(fmt.Sprintf("packages/app%02d/dist/bundle%03d.js", i%10, i))
	}
	for i := range 400 {
		writeF(fmt.Sprintf("services/svc%02d/handler%03d.go", i%8, i))
	}
	ctx := context.Background()
	budget := SpaceBudget{Deadline: 20 * time.Second, MaxEntries: 1_000_000}
	b.ResetTimer()
	for b.Loop() {
		usage := MeasureSpace(ctx, dir, budget)
		if usage.Partial || usage.Error != "" || usage.TotalBytes != 2000*128 {
			b.Fatalf("unexpected usage: %+v", usage)
		}
	}
}

func BenchmarkAccumulatorAppend(b *testing.B) {
	chunk := strings.Repeat("build step output line 0123456789abcdef\n", 4) // 160 bytes
	b.ResetTimer()
	for b.Loop() {
		var acc Accumulator
		for range 5000 {
			acc.Append(chunk)
		}
		if !acc.Truncated() || len(acc.String()) == 0 {
			b.Fatal("expected truncated output")
		}
	}
}

func BenchmarkProcessCarriageReturns(b *testing.B) {
	var sb strings.Builder
	for i := range 200 {
		for pct := 0; pct <= 100; pct += 10 {
			fmt.Fprintf(&sb, "downloading artifact %d: %3d%%\r", i, pct)
		}
		fmt.Fprintf(&sb, "downloading artifact %d: done\n", i)
	}
	text := sb.String()
	b.ResetTimer()
	for b.Loop() {
		out := ProcessCarriageReturns(text)
		if len(out) == 0 {
			b.Fatal("empty output")
		}
	}
}

func TestAccumulatorMultiChunkUTF8MatchesBudget(t *testing.T) {
	var a Accumulator
	// Mix multi-byte UTF-8 runes and small chunks across the truncation boundary.
	piece := "日志条目-αβγ-🚀-0123456789\n"
	for range 4000 {
		a.Append(piece)
	}
	out := a.String()
	if !a.Truncated() {
		t.Fatal("expected truncated")
	}
	if len(out) > MaxCommandOutputBytes {
		t.Fatalf("len(out) = %d > %d", len(out), MaxCommandOutputBytes)
	}
	if !strings.HasPrefix(out, piece) || !strings.HasSuffix(out, piece) {
		t.Fatalf("head/tail mismatch")
	}
	// Verify valid UTF-8 after truncation cuts.
	for i, r := range out {
		if r == '\uFFFD' {
			t.Fatalf("corrupted UTF-8 rune at %d", i)
		}
	}
}

func referenceProcessCR(text string) string {
	lines := strings.Split(text, "\n")
	for idx, line := range lines {
		if strings.HasSuffix(line, "\r") && idx < len(lines)-1 {
			line = line[:len(line)-1]
		}
		var buf []rune
		cursor := 0
		for _, r := range line {
			if r == '\r' {
				cursor = 0
				continue
			}
			if cursor < len(buf) {
				buf[cursor] = r
			} else {
				buf = append(buf, r)
			}
			cursor++
		}
		lines[idx] = string(buf)
	}
	return strings.Join(lines, "\n")
}

func TestProcessCarriageReturnsParity(t *testing.T) {
	cases := []string{
		"",
		"plain line\nsecond line",
		"10%\r55%\r100%\ndone\r\n",
		"abcdef\r1234\rXY",
		"abc\r12345\rXY\n",
		"hello\r",
		"\r\r\rabc\r\n",
		"progress: 100% done\rshort\nnext: 日本語\r中\n",
		"emoji 🚀🚀🚀\r✅\n",
	}
	for _, tc := range cases {
		got := ProcessCarriageReturns(tc)
		want := referenceProcessCR(tc)
		if got != want {
			t.Fatalf("input=%q: got=%q want=%q", tc, got, want)
		}
	}
}

func TestAccumulatorRingEdgeCases(t *testing.T) {
	// Single giant chunk exceeding MaxCommandOutputBytes
	var a Accumulator
	giant := strings.Repeat("α", MaxCommandOutputBytes) // 2x bytes
	a.Append(giant)
	out := a.String()
	if !a.Truncated() || len(out) > MaxCommandOutputBytes {
		t.Fatalf("giant: truncated=%v len=%d", a.Truncated(), len(out))
	}
	for i, r := range out {
		if r == '\uFFFD' {
			t.Fatalf("corrupted UTF-8 at %d", i)
		}
	}

	// Small chunks followed by a huge tail chunk > tailBudget
	var b Accumulator
	b.Append("HEAD-MARKER-")
	b.Append(strings.Repeat("x", MaxCommandOutputBytes))
	b.Append(strings.Repeat("y", MaxCommandOutputBytes) + "-END-MARKER")
	outB := b.String()
	if !strings.HasPrefix(outB, "HEAD-MARKER-") || !strings.HasSuffix(outB, "-END-MARKER") || len(outB) > MaxCommandOutputBytes {
		t.Fatalf("unexpected outB len=%d", len(outB))
	}
}

func TestNormalizeServiceEnvNameAndPortRange(t *testing.T) {
	if got := NormalizeServiceEnvName("  --web-app_v2!!  "); got != "WEB_APP_V2" {
		t.Fatalf("got %q", got)
	}
	if got := NormalizeServiceEnvName("api"); got != "API" {
		t.Fatalf("got %q", got)
	}
	s, e, err := ParsePortRange(" 4000-4010 ")
	if err != nil || s != 4000 || e != 4010 {
		t.Fatalf("got (%d,%d,%v)", s, e, err)
	}
	for _, bad := range []string{"", "0-10", "10-5", "1-70000", "abc-def", "123456-200000", "100-"} {
		if _, _, err := ParsePortRange(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestProcessCarriageReturnsMixedASCIIAndUTF8Lines(t *testing.T) {
	cases := []string{
		"1234567890abcdef\r日本語\nplain ascii\n",
		"日本語1234567890\r12345678\rXY\n",
		"0123456\r78901234\r01234567890123456789\rshort\n",
		"prefix-0123456789-αβγ\rshort\n",
		"ascii-only-line-with-many-frames\rframe1\rframe2\rframe3\rfinal",
		"a\rb\rc\rd\re\rf\rg\rh\ri\rj\rk\n",
		"0123456789abcdef\r\fnext-after-ff\n",
	}
	for _, tc := range cases {
		got := ProcessCarriageReturns(tc)
		want := referenceProcessCR(tc)
		if got != want {
			t.Fatalf("input=%q: got=%q want=%q", tc, got, want)
		}
	}
}

func TestAccumulatorInPlaceSplitBoundary(t *testing.T) {
	// Fill to exactly MaxCommandOutputBytes (not truncated), then append 1 byte to trigger in-place split.
	var a Accumulator
	full := strings.Repeat("a", MaxCommandOutputBytes-10) + "0123456789"
	a.Append(full)
	if a.Truncated() || a.String() != full {
		t.Fatalf("exact max: truncated=%v len=%d", a.Truncated(), len(a.String()))
	}
	a.Append("Z")
	out := a.String()
	if !a.Truncated() || len(out) > MaxCommandOutputBytes || !strings.HasPrefix(out, "aaaa") || !strings.HasSuffix(out, "0123456789Z") {
		t.Fatalf("after +1 byte: truncated=%v len=%d suffix=%q", a.Truncated(), len(out), out[max(0, len(out)-16):])
	}
}
