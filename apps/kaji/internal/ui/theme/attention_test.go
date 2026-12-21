package theme

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// TestAttentionGlyphs gives every attention kind its own shape, and a color apart from the quiet one exactly when it is not snoozed or idle.
func TestAttentionGlyphs(t *testing.T) {
	quiet := core.RGB(0x123456)
	seen := map[*core.SVG]state.AttentionKind{}
	for _, k := range state.AttentionKinds {
		glyph := AttentionGlyph(k)
		if glyph == nil {
			t.Fatalf("kind %d has no glyph", k)
		}
		if other, ok := seen[glyph()]; ok {
			t.Fatalf("kinds %d and %d share a glyph", other, k)
		}
		seen[glyph()] = k
		for _, dark := range []bool{false, true} {
			loud := AttentionColor(k, dark, quiet) != quiet
			if want := k != state.AttentionSnoozed && k != state.AttentionIdle; loud != want {
				t.Errorf("kind %d (dark %v): colored %v, want %v", k, dark, loud, want)
			}
		}
	}
}
