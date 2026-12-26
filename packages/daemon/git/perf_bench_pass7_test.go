//go:build !js

package git

import (
	"fmt"
	"strings"
	"testing"
)

func buildRawNumstatPatchSample(n int) (rawNumstatPatch, rawNumstat, numstatTotals string) {
	var raw, num, patch, totals strings.Builder
	oldOID := "1111111111111111111111111111111111111111"
	newOID := "2222222222222222222222222222222222222222"
	for i := range n {
		p := fmt.Sprintf("packages/daemon/mod%d/file_%d.go", i%10, i)
		fmt.Fprintf(&raw, ":100644 100644 %s %s M\x00%s\x00", oldOID, newOID, p)
		fmt.Fprintf(&num, "%d\t%d\t%s\x00", 10+i%50, 3+i%20, p)
		fmt.Fprintf(&totals, "%d\t%d\t%s\n", 10+i%50, 3+i%20, p)
		fmt.Fprintf(&patch, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,2 +1,3 @@\n package mod\n+var x = %d\n", p, p, p, p, i)
	}
	return raw.String() + num.String() + "\x00" + patch.String(), raw.String() + num.String(), totals.String()
}

func BenchmarkParseRawNumstatAndPatchZ_100Files(b *testing.B) {
	sample, _, _ := buildRawNumstatPatchSample(100)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		files, stats, patches := parseRawNumstatAndPatchZ(sample, false)
		if len(files) != 100 || len(stats) != 100 || len(patches) != 100 {
			b.Fatalf("files=%d stats=%d patches=%d", len(files), len(stats), len(patches))
		}
	}
}

func BenchmarkParseRawAndNumstatZ_200Files(b *testing.B) {
	_, sample, _ := buildRawNumstatPatchSample(200)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		files, stats := parseRawAndNumstatZ(sample, false)
		if len(files) != 200 || len(stats) != 200 {
			b.Fatalf("files=%d stats=%d", len(files), len(stats))
		}
	}
}

func BenchmarkParseNumstatTotals_200Files(b *testing.B) {
	_, _, totals := buildRawNumstatPatchSample(200)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		add, del := parseNumstatTotals(totals)
		if add == 0 || del == 0 {
			b.Fatalf("add=%d del=%d", add, del)
		}
	}
}

func BenchmarkGeneratedByPath_1000(b *testing.B) {
	paths := []string{
		"packages/daemon/session/manager.go",
		"packages/protocol/timeline_bound.go",
		"apps/web/src/components/Sidebar.tsx",
		"packages/daemon/git/diff.go",
		"vendor/github.com/pkg/errors/errors.go",
		"api/schema.pb.go",
		"pnpm-lock.yaml",
		"dist/bundle.min.js",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var gen int
		for i := range 1000 {
			if generatedByPath(paths[i%len(paths)]) != "" {
				gen++
			}
		}
		if gen == 0 {
			b.Fatal("expected generated")
		}
	}
}

func BenchmarkParseCheckAttrZ_500Files(b *testing.B) {
	var sb strings.Builder
	for i := range 500 {
		p := fmt.Sprintf("packages/daemon/mod%d/file_%d.go", i%10, i)
		val := "unspecified"
		if i%50 == 0 {
			val = "true"
		}
		sb.WriteString(p)
		sb.WriteByte(0)
		sb.WriteString("linguist-generated")
		sb.WriteByte(0)
		sb.WriteString(val)
		sb.WriteByte(0)
		sb.WriteString(p)
		sb.WriteByte(0)
		sb.WriteString("linguist-vendored")
		sb.WriteByte(0)
		sb.WriteString("unspecified")
		sb.WriteByte(0)
	}
	out := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		res := parseCheckAttrZ(out)
		if len(res) != 10 {
			b.Fatalf("got %d", len(res))
		}
	}
}

func BenchmarkBlobID_4KB(b *testing.B) {
	data := []byte(strings.Repeat("package main\nfunc main() { println(\"hello\") }\n", 90))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if id := blobID(data); len(id) != 40 {
			b.Fatalf("bad id %q", id)
		}
	}
}

func BenchmarkParseDecoration(b *testing.B) {
	inputs := []string{
		"",
		"",
		"",
		"HEAD -> refs/heads/main, refs/remotes/origin/main, tag: refs/tags/v0.2.0",
		"refs/remotes/origin/perf/pass7",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		_, _ = parseDecoration(inputs[i%len(inputs)])
	}
}

func BenchmarkAtRiskHelpers_500(b *testing.B) {
	paths := []string{
		"packages/daemon/session/local.env",
		"apps/web/node_modules/react/index.js",
		"packages/daemon/.kaji/uploads/img.png",
		"target/debug/build/out.o",
		"tmp/scratch/data.bin",
	}
	b.Run("isRegenerablePath", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			for i := range 500 {
				_ = isRegenerablePath(paths[i%len(paths)])
			}
		}
	})
	b.Run("inUploads", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			for i := range 500 {
				_ = inUploads(paths[i%len(paths)])
			}
		}
	})
	atRiskPaths := make([]string, 200)
	for i := range atRiskPaths {
		if i%20 == 0 {
			atRiskPaths[i] = fmt.Sprintf("apps/svc%d/.env.local", i)
		} else {
			atRiskPaths[i] = fmt.Sprintf("packages/mod%d/sub/file_%d.tmp", i%10, i)
		}
	}
	b.Run("summarizeAtRisk", func(b *testing.B) {
		buf := make([]string, len(atRiskPaths))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			copy(buf, atRiskPaths)
			res := summarizeAtRisk(buf, true)
			if res.Total != 200 {
				b.Fatalf("total=%d", res.Total)
			}
		}
	})
}
