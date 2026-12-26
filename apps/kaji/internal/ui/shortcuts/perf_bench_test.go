package shortcuts

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func BenchmarkTerminalKeysMacOS(b *testing.B) {
	b.ReportAllocs()
	var sink map[string]bool
	for range b.N {
		sink = terminalKeys(core.OSMacOS, true)
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkTerminalKeysLinux(b *testing.B) {
	b.ReportAllocs()
	var sink map[string]bool
	for range b.N {
		sink = terminalKeys(core.OSLinux, false)
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkScopeActionScan(b *testing.B) {
	scopes := []state.ShortcutScope{state.ScopeComposer, state.ScopeList, state.ScopeReview, state.ScopeDispatch}
	byScope := actionsByScope()
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for range b.N {
		for _, sc := range scopes {
			for _, a := range byScope[sc] {
				sink += len(a.ID)
			}
		}
	}
	if sink == 0 {
		b.Fatal("unexpected zero")
	}
}
