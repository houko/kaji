package shortcuts

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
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
