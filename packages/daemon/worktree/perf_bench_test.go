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
