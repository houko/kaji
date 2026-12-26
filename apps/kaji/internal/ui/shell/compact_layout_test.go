package shell

import (
	"testing"

	_ "github.com/nsgo-dev/nsgo" // Link the on-device test host.
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestCompactLayout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		device  core.Idiom
		width   core.Points
		compact bool
	}{
		{"phone in landscape", core.IdiomPhone, 844, true},
		{"tablet with wide window", core.IdiomTablet, 1024, true},
		{"desktop before layout", core.IdiomDesktop, 0, false},
		{"narrow desktop", core.IdiomDesktop, theme.CompactBreakpoint - 1, true},
		{"desktop at threshold", core.IdiomDesktop, theme.CompactBreakpoint, false},
		{"wide desktop", core.IdiomDesktop, 1440, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := compactLayout(tc.device, tc.width); got != tc.compact {
				t.Fatalf("compactLayout(%v, %v) = %v, want %v", tc.device, tc.width, got, tc.compact)
			}
		})
	}
}
