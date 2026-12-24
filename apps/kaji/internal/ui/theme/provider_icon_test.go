package theme

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	ailogo "github.com/yldm-tech/ai-logo/nsgo"
)

func TestProviderMarksResolve(t *testing.T) {
	for provider, m := range providerMarks {
		if _, err := ailogo.Parse(m.id, m.variant); err != nil {
			t.Errorf("%s: mark %s %s: %v", provider, m.id, m.variant, err)
		}
	}
	fallback := lucide.Bot()
	for _, provider := range []string{"claude", "codex", "opencode", "cursor", "kimi", "pi", "omp", "gemini", "nsgo-bot", "kaji", "demo"} {
		if ProviderIconSVG(provider, "", false) == fallback {
			t.Errorf("built-in provider %s falls back to the generic icon", provider)
		}
	}
	if ProviderIconSVG("omp", "", false) != ProviderIconSVG("pi", "", false) {
		t.Error("Oh My Pi should share Pi's mark")
	}
}

func TestProviderIconFallbacks(t *testing.T) {
	fallback := lucide.Bot()
	if got := ProviderIconSVG("my-claude-profile", "claude", false); got != ProviderIconSVG("claude", "", false) {
		t.Error("a custom profile should take the mark of the provider it extends")
	}
	if got := ProviderIconSVG("openai", "", false); got == fallback {
		t.Error("a provider named after an AI Logo entry should take that entry's mark")
	}
	if got := ProviderIconSVG("muse", "", false); got != fallback {
		t.Error("a provider without a mark should fall back to the generic icon")
	}
	if got := ProviderIconSVG("", "", false); got != fallback {
		t.Error("an empty provider should fall back to the generic icon")
	}
}

func TestDemoProviderWearsKajiMark(t *testing.T) {
	if KajiMarkSVG(false) == KajiMarkSVG(true) {
		t.Fatal("Kaji's mark should have distinct light and dark variants")
	}
	for _, dark := range []bool{false, true} {
		if got := ProviderIconSVG("demo", "", dark); got != KajiMarkSVG(dark) {
			t.Errorf("dark=%v: the demo agent should wear Kaji's mark for that appearance", dark)
		}
		if got := ProviderIconSVG("my-demo", "demo", dark); got != KajiMarkSVG(dark) {
			t.Errorf("dark=%v: a profile extending the demo agent should wear Kaji's mark", dark)
		}
	}
	if w, h := KajiMarkMonoSVG().Size(); w <= 0 || h <= 0 {
		t.Error("Kaji's monochrome mark should parse with a size")
	}
}

// A white mark reads on every provider's tile, and the brands that have a color differ from each other.
func TestProviderFill(t *testing.T) {
	seen := map[core.Color]string{}
	for id := range providerMarks {
		fill := ProviderFill(id, "")
		r, g, b, a := fill.Components()
		if a != 1 {
			t.Errorf("%s: the tile lets the page through: %v", id, fill)
		}
		linear := func(v float64) float64 {
			if v <= .04045 {
				return v / 12.92
			}
			return math.Pow((v+.055)/1.055, 2.4)
		}
		if got := 1.05 / (.2126*linear(r) + .7152*linear(g) + .0722*linear(b) + .05); got < 3 {
			t.Errorf("%s: white has a contrast of %.2f with the tile", id, got)
		}
		if other := seen[fill]; other != "" && fill != ProviderNeutral {
			t.Errorf("%s and %s have one color", id, other)
		}
		seen[fill] = id
	}
	for id := range providerFills {
		if _, ok := providerMarks[id]; !ok {
			t.Errorf("%s has a color and no mark", id)
		}
	}
	if ProviderFill("my-claude", "claude") != ProviderFill("claude", "") {
		t.Error("a provider built on Claude should have its color")
	}
}
