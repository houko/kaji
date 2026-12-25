package phone

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func BenchmarkInitialASCII(b *testing.B) {
	names := []string{
		"Refactor command center fuzzy search performance",
		"  build-pipeline-worker-01",
		"kaji-daemon",
		"Fix authentication timeout on mobile client",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, name := range names {
			sink = Initial(name)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkInitialCJK(b *testing.B) {
	names := []string{
		"张伟",
		"小明正在调试性能瓶颈",
		"タロウ",
		"홍길동",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, name := range names {
			sink = Initial(name)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkUnbroken(b *testing.B) {
	cmds := []string{
		"go test -p=2 -count=1 -race ./apps/kaji/internal/ui/phone/...",
		"git commit -m 'fix perf' --no-verify",
		"ls -la /Users/dev/workspace/project/src/main.go",
		"echo hello world",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, c := range cmds {
			sink = unbroken(c)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkEditsFiles(b *testing.B) {
	tools := []string{"Bash", "Read", "EditFile", "WriteFile", "ApplyPatch", "FileChange", "Search"}
	b.ReportAllocs()
	b.ResetTimer()
	var count int
	for range b.N {
		for _, tool := range tools {
			if editsFiles(tool) {
				count++
			}
		}
	}
	if count == 0 {
		b.Fatal("unexpected zero")
	}
}

func BenchmarkPressedStyle(b *testing.B) {
	b.ReportAllocs()
	var sink core.Style
	for range b.N {
		fn := Pressed(nil)
		sink = fn()
	}
	if sink.Active == nil {
		b.Fatal("unexpected nil")
	}
}
