package theme

import (
	"testing"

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
	for _, provider := range []string{"claude", "codex", "opencode", "cursor", "kimi", "pi", "omp", "gemini", "demo"} {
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
