//go:build !js

package autoreview

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkCommandRules_Simple(b *testing.B) {
	cwd := b.TempDir()
	req := protocol.SessionPermissionRequest{
		ToolName: "Bash",
		Command:  "go test -v -run TestFoo ./packages/daemon/session/...",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rules := CommandRules(req, cwd)
		if len(rules) != 1 || rules[0].Command != "go test" {
			b.Fatalf("unexpected rules: %+v", rules)
		}
	}
}

func BenchmarkCommandRules_Multi(b *testing.B) {
	cwd := b.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, "sub"), 0o755); err != nil {
		b.Fatal(err)
	}
	req := protocol.SessionPermissionRequest{
		ToolName: "Bash",
		Command:  `cd sub && git commit -m "fix bug" && go test ./pkg/...`,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rules := CommandRules(req, cwd)
		if len(rules) != 2 {
			b.Fatalf("unexpected rules: %+v", rules)
		}
	}
}

func BenchmarkCommandRules_MakeTargets(b *testing.B) {
	cwd := b.TempDir()
	req := protocol.SessionPermissionRequest{
		ToolName: "Bash",
		Command:  "make -j4 --silent test build",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rules := CommandRules(req, cwd)
		if len(rules) != 2 {
			b.Fatalf("unexpected rules: %+v", rules)
		}
	}
}
