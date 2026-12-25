//go:build !js

package autoreview

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkClassifyWrite(b *testing.B) {
	root := b.TempDir()
	sub := filepath.Join(root, "packages", "daemon", "agent")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		b.Fatal(err)
	}
	paths := make([]string, 50)
	for i := range paths {
		p := filepath.Join(sub, fmt.Sprintf("file_%d.go", i))
		if err := os.WriteFile(p, []byte("package agent\n"), 0o644); err != nil {
			b.Fatal(err)
		}
		paths[i] = p
	}
	roots := []string{root}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, p := range paths {
			v := classifyWrite(p, roots, reasonOutsideWorkspace)
			if v.Outcome != Allow {
				b.Fatalf("unexpected outcome: %+v", v)
			}
		}
	}
}
