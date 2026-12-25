package diffrank

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchDiffFiles(n int) []protocol.CheckoutDiffRankFile {
	files := make([]protocol.CheckoutDiffRankFile, n)
	for i := 0; i < n; i++ {
		pkg := fmt.Sprintf("packages/service%d/sub%d", i%15, i%5)
		switch i % 10 {
		case 0:
			files[i] = protocol.CheckoutDiffRankFile{Path: fmt.Sprintf("cmd/app%d/main.go", i), Additions: (i*7)%200 + 1, Deletions: i % 40}
		case 1, 2, 3:
			files[i] = protocol.CheckoutDiffRankFile{Path: fmt.Sprintf("%s/handler_%d.go", pkg, i/10), Additions: (i*13)%300 + 5, Deletions: (i * 3) % 80}
		case 4, 5:
			files[i] = protocol.CheckoutDiffRankFile{Path: fmt.Sprintf("%s/handler_%d_test.go", pkg, i/10), Additions: (i*11)%250 + 5, Deletions: (i * 5) % 60}
		case 6:
			files[i] = protocol.CheckoutDiffRankFile{Path: fmt.Sprintf("proto/v1/schema_%d.proto", i), Additions: (i*17)%100 + 1, Deletions: i % 20}
		case 7:
			files[i] = protocol.CheckoutDiffRankFile{Path: fmt.Sprintf("docs/guide/page_%d.md", i), Additions: (i*19)%150 + 1, Deletions: i % 30}
		case 8:
			files[i] = protocol.CheckoutDiffRankFile{Path: fmt.Sprintf("web/components/__tests__/widget_%d.test.tsx", i), Additions: (i*23)%120 + 1}
		case 9:
			files[i] = protocol.CheckoutDiffRankFile{Path: fmt.Sprintf("gen/api/service_%d.pb.go", i), Additions: 500 + i, Generated: true}
		}
	}
	return files
}

func BenchmarkHeuristic_500Files(b *testing.B) {
	files := makeBenchDiffFiles(500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Heuristic(files)
	}
}

func BenchmarkHeuristic_2000Files(b *testing.B) {
	files := makeBenchDiffFiles(2000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Heuristic(files)
	}
}

func BenchmarkIsTestPath(b *testing.B) {
	paths := []string{
		"packages/daemon/agent/manager_test.go",
		"web/components/__tests__/Button.test.tsx",
		"packages/protocol/timeline_bound.go",
		"docs/architecture/overview.md",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = IsTestPath(paths[i&3])
	}
}
