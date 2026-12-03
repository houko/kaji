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
		if ProviderIconSVG(provider, "") == fallback {
			t.Errorf("built-in provider %s falls back to the generic icon", provider)
		}
	}
	if ProviderIconSVG("omp", "") != ProviderIconSVG("pi", "") {
		t.Error("Oh My Pi should share Pi's mark")
	}
}

func TestProviderIconFallbacks(t *testing.T) {
	fallback := lucide.Bot()
	if got := ProviderIconSVG("my-claude-profile", "claude"); got != ProviderIconSVG("claude", "") {
		t.Error("a custom profile should take the mark of the provider it extends")
	}
	if got := ProviderIconSVG("openai", ""); got == fallback {
		t.Error("a provider named after an AI Logo entry should take that entry's mark")
	}
	if got := ProviderIconSVG("muse", ""); got != fallback {
		t.Error("a provider without a mark should fall back to the generic icon")
	}
	if got := ProviderIconSVG("", ""); got != fallback {
		t.Error("an empty provider should fall back to the generic icon")
	}
}
