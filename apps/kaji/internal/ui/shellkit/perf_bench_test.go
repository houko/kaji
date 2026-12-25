package shellkit

import (
	"testing"
	"time"
)

func BenchmarkShortDuration(b *testing.B) {
	ds := []time.Duration{
		15 * time.Second,
		42 * time.Minute,
		18 * time.Hour,
		96 * time.Hour,
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, d := range ds {
			sink = ShortDuration(d)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkTildePath(b *testing.B) {
	paths := []string{
		"/Users/e-hu/Workspace/yldm/kaji/apps/kaji/internal/ui/shellkit/shellkit.go",
		"/tmp/kaji-daemon.log",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, p := range paths {
			sink = TildePath(p)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}
