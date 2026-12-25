//go:build !js && !ios && !android

package localdaemon

import (
	"os"
	"testing"
)

func BenchmarkBundledCLI(b *testing.B) {
	b.Setenv("KAJI_CLI_PATH", "")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BundledCLI()
	}
}

func BenchmarkSameExecutable(b *testing.B) {
	exe, err := os.Executable()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !sameExecutable(exe, exe) {
			b.Fatal("expected same executable")
		}
	}
}
